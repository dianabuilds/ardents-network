package funding

import (
	"context"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// Both the initial physical Source and an acquired generation implement this
// existing issuance operation. Connection preparation supplies its exact handle;
// it cannot resolve a replacement Source while funding the selected recipients.
type routeStockIssuer interface {
	Issue(context.Context, time.Time, func(prefix.IssuerBinding) (prefix.IssuerBatch, error)) error
}

// PrepareInitialOpening funds the retained Publication legs in one batch
// before any of their role channels open. The initial Source is still owned by Publisher construction;
// live Publication replacement must acquire its own retained Source instead.
func (flow *Flow) PrepareInitialOpening(ctx context.Context, legs ...selection.Leg) (result error) {
	flow.mu.Lock()
	source, transferred := flow.source, flow.currentSource != nil
	flow.mu.Unlock()
	if source == nil || transferred {
		return errors.New("initial Source preparation owner unavailable")
	}
	if err := source.Current(); err != nil {
		return err
	}
	turn, err := flow.beginPresentation(ctx)
	if err != nil {
		return err
	}
	defer turn.release()
	preparation, err := flow.holder.Prepare(ctx)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, preparation.Close()) }()
	view, err := flow.authority.CurrentContext(ctx)
	if err != nil {
		return err
	}
	nodes := make([][32]byte, 0, 2*len(legs))
	for _, leg := range legs {
		if err := leg.Check(view, time.Now()); err != nil {
			return err
		}
		nodes = append(nodes, leg.Entry.NodeID, leg.Interior.NodeID)
	}
	challenges, err := flow.challenges(ctx, &view, uint8(admission.ForwardClass), nodes)
	if err != nil {
		return err
	}
	end := minRouteDeadline(flow.plan.Deadline, time.Now().Add(admission.ControlClass.Lifetime()).UTC().Truncate(time.Second))
	if err := turn.fundMissing(preparation, source, stockDemand{tokens: challenges}, end); err != nil {
		return err
	}
	view, err = flow.authority.CurrentContext(ctx)
	if err != nil {
		return err
	}
	for _, leg := range legs {
		if err := leg.Check(view, time.Now()); err != nil {
			return err
		}
	}
	return errors.Join(source.Current(), ctx.Err())
}

type stockDemand struct {
	tokens            []token.ClosedTokenContext
	keepIssuerControl bool
	// PrepareRoute already knows its Forward deficit when funding Control.
	forwardAfterControl uint32
}

func (turn *presentationTurn) fundMissing(preparation *stock.Preparation, source routeStockIssuer, demand stockDemand, end time.Time) error {
	flow, ctx := turn.flow, turn.ctx
	issue := func(end time.Time, class uint8, receivers [][32]byte, keepControl bool, retry ...stock.IssuanceIntent) error {
		var started stock.Attempt
		retainAttempt := func(attempt stock.Attempt) { started = attempt }
		prepare := IssuerPreparation(ctx, flow.authority, flow.holder, flow.leg, class, receivers, preparation, retainAttempt, retry...)
		err := source.Issue(ctx, end, func(binding prefix.IssuerBinding) (prefix.IssuerBatch, error) {
			batch, err := prepare(binding)
			if keepControl {
				batch.Present = func(caller context.Context, hello ardp.Hello) ([]byte, error) {
					return flow.presentRequested(caller, hello, nil, nil, true)
				}
			}
			return batch, err
		})
		// Route has joined. If opening failed before Begin, the previous
		// attempt still owns its retry. A successful deposit retains no caller.
		if started != (stock.Attempt{}) {
			var pending sourceIssuance
			if err != nil && flow.holder.Status().Pending {
				pending = sourceIssuance{attempt: started, caller: turn.caller, keepIssuerControl: keepControl}
			}
			flow.mu.Lock()
			flow.pendingIssuance = pending
			flow.mu.Unlock()
		}
		return err
	}
	if original := turn.retry; original != nil {
		// The turn belongs to this originating request. Retry its exact
		// exchange first, without provisioning fresh issuer Control.
		if source == nil {
			return errors.New("original Source stock unavailable before admission")
		}
		if original.Deadline.After(end) {
			return errors.New("original issuance retry exceeds current bounds")
		}
		if err := issue(original.Deadline, 0, nil, turn.keepIssuerControl || demand.keepIssuerControl, *original); err != nil {
			return err
		}
		turn.retry = nil
	}
	if len(demand.tokens) == 0 {
		return nil
	}
	missing, err := preparation.Missing(demand.tokens)
	if err != nil || len(missing) == 0 {
		return err
	}
	if source == nil {
		return errors.New("original Source stock unavailable before admission")
	}
	class := admission.Class(demand.tokens[0].Class)
	window := missing[0].WindowStart
	// Pin the requested cohort for the whole preparation. A later
	// exchange can change availability, never the original recipients.
	targets, deficit := demand.tokens, missing
	if class != admission.ControlClass {
		targets, err = flow.issuerControls(ctx, class)
		if err != nil {
			return err
		}
		if targets[0].WindowStart != window {
			return errors.New("original refill window changed")
		}
		deficit, err = preparation.Missing(targets)
		if err != nil {
			return err
		}
	}
	var replacements [][32]byte
	exchanged := false
	if flow.plan.Permission != nil {
		var need [3]uint32
		if class != admission.ControlClass {
			need[class-1] = uint32(len(missing))
		}
		need[0] = controlCost(len(deficit))
		current, err := preparation.CanIssue(need)
		if err != nil {
			return err
		}
		if !current {
			paid, ok := source.(permissionRoute)
			if !ok {
				return errors.New("original Source has no authorization channel")
			}
			view, err := flow.authority.CurrentContext(ctx)
			if err != nil {
				return err
			}
			auth := view.AuthorizationNodeID()
			controls, err := flow.challenges(ctx, &view, uint8(admission.ControlClass), [][32]byte{auth, auth, auth, flow.issuer})
			if err != nil {
				return err
			}
			if controls[0].WindowStart != window {
				return errors.New("original refill window changed")
			}
			absent, err := preparation.Missing(controls)
			if err != nil {
				return err
			}
			if class == admission.ControlClass {
				need[admission.ForwardClass-1] = demand.forwardAfterControl
			}
			grant := planRenewal(need, auth, flow.issuer, absent, deficit)
			cold := len(grant.bootstrap) != 0
			if cold {
				paid = nil
			}
			if err := flow.obtain(ctx, preparation, grant.maxima, cold, paid); err != nil {
				return err
			}
			exchanged = true
			replacements = grant.replacements
			if cold {
				if err := flow.bootstrap(ctx, preparation, end, grant.bootstrap, true); err != nil {
					return err
				}
			} else if _, err := preparation.Missing(controls); err != nil {
				// Recheck the original cohort after the paid exchange.
				return err
			}
		}
	}
	// A retained Source crossing a window needs fresh issuer Control before
	// ordinary issuance. A protected Reader refill needs one to present and
	// one to retain. The new Permission funds one restricted Bootstrap batch.
	if !flow.openingHour.IsZero() && window.After(flow.openingHour) && flow.holder.Status().BootstrapRemaining == 2 {
		issuer := [][32]byte{flow.issuer}
		if demand.keepIssuerControl {
			issuer = append(issuer, flow.issuer)
		}
		challenges, err := flow.challenges(ctx, nil, uint8(admission.ControlClass), issuer)
		if err != nil {
			return err
		}
		if challenges[0].WindowStart != window {
			return errors.New("original refill window changed")
		}
		firstControl, err := preparation.Missing(challenges)
		if err != nil {
			return err
		}
		if len(firstControl) != 0 {
			exchanged = true
			if err := flow.bootstrap(ctx, preparation, end, issuer[:len(firstControl)], true); err != nil {
				return err
			}
		}
	}
	// The grant and Bootstrap may have changed Stock. Price and issue
	// only the outstanding Control batch, preserving recipient order.
	if exchanged {
		deficit, err = preparation.Missing(targets)
		if err != nil {
			return err
		}
	}
	controls := controlBatch(deficit, flow.issuer)
	if class == admission.ControlClass {
		controls = append(controls, replacements...)
	} else {
		controls = append(replacements, controls...)
	}
	if len(controls) != 0 {
		if err := issue(end, uint8(admission.ControlClass), controls, demand.keepIssuerControl); err != nil {
			return err
		}
	}
	if class == admission.ControlClass {
		return nil
	}
	receivers := make([][32]byte, len(missing))
	for i, challenge := range missing {
		receivers[i] = challenge.ReceiverNodeID
	}
	return issue(end, uint8(class), receivers, demand.keepIssuerControl)
}

func (flow *Flow) issuerControls(ctx context.Context, class admission.Class) ([]token.ClosedTokenContext, error) {
	controlsNeeded := [][32]byte{flow.issuer, flow.issuer}
	// A Publisher registration retains enough Control for an incoming
	// JOIN. A Reader retains an issuer Control for its next Source even
	// if shutting down interrupts a live refill after its presentation.
	if class == admission.RegistrationClass || flow.reader {
		controlsNeeded = append(controlsNeeded, flow.issuer)
	}
	return flow.challenges(ctx, nil, uint8(admission.ControlClass), controlsNeeded)
}

// PrepareJoin funds the accepted Rendezvous and the exact parents that need
// a refill through the original Source. Each later HELLO presents separately.
func (flow *Flow) PrepareJoin(ctx context.Context, source *prefix.SourceHandle, rendezvous network.RetainedDuty, leg selection.Leg, demand prefix.ParentRefill) (result error) {
	if source == nil {
		return errors.New("JOIN preparation original Source absent")
	}
	if err := errors.Join(ctx.Err(), source.Check()); err != nil {
		return err
	}
	turn, err := flow.beginPresentation(ctx)
	if err != nil {
		return err
	}
	defer turn.release()
	preparation, err := flow.holder.Prepare(ctx)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, preparation.Close()) }()
	view, err := flow.authority.CurrentContext(ctx)
	if err != nil {
		return err
	}
	if err := view.MatchDuty(rendezvous, time.Now()); err != nil {
		return err
	}
	receivers := [][32]byte{rendezvous.NodeID}
	if demand.Entry || demand.Interior {
		if err := leg.Check(view, view.ObservedAt()); err != nil {
			return err
		}
		if demand.Entry {
			receivers = append(receivers, leg.Entry.NodeID)
		}
		if demand.Interior {
			receivers = append(receivers, leg.Interior.NodeID)
		}
	}
	challenges, err := flow.challenges(ctx, &view, uint8(admission.ForwardClass), receivers)
	if err != nil {
		return err
	}
	end := minRouteDeadline(flow.plan.Deadline, time.Now().Add(admission.ControlClass.Lifetime()).UTC().Truncate(time.Second))
	if err := turn.fundMissing(preparation, source, stockDemand{tokens: challenges}, end); err != nil {
		return err
	}
	view, err = flow.authority.CurrentContext(ctx)
	if err != nil {
		return err
	}
	if demand.Entry || demand.Interior {
		if err := leg.Check(view, time.Now()); err != nil {
			return err
		}
	}
	return errors.Join(view.MatchDuty(rendezvous, time.Now()), ctx.Err(), source.Check())
}

// PrepareRoute obtains only missing Stock before Connection starts its capsule
// deadline. No HELLO nonce is generated and no recipient token is presented here.
// Each actual HELLO later performs its own durable Take and authority checks.
func (flow *Flow) PrepareRoute(ctx context.Context, source *prefix.SourceHandle, introduction, rendezvous network.RetainedDuty) (result error) {
	if source == nil {
		return errors.New("original Connection preparation Source absent")
	}
	if err := source.Check(); err != nil {
		return err
	}
	turn, err := flow.beginPresentation(ctx)
	if err != nil {
		return err
	}
	defer turn.release()
	preparation, err := flow.holder.Prepare(ctx)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, preparation.Close()) }()
	view, err := flow.authority.CurrentContext(ctx)
	if err != nil {
		return err
	}
	for _, original := range []network.RetainedDuty{introduction, rendezvous} {
		current, err := view.RetainDuty(original.NodeID, view.ObservedAt())
		if err != nil || current != original {
			return errors.Join(errors.New("original Connection preparation recipient changed"), err)
		}
	}
	end := minRouteDeadline(flow.plan.Deadline, time.Now().Add(admission.ControlClass.Lifetime()).UTC().Truncate(time.Second))
	if err := flow.leg.Check(view, time.Now()); err != nil {
		return err
	}
	// The holder outlives this Reader Job, but its Source does not. Retain one
	// genuine unpresented Source pair in Stock before retiring the only live
	// issuing path. A later caller still needs fresh local authority and its own
	// admitted channels; it cannot repeat the consumed cold bootstrap allowance.
	forwardReceivers := [][32]byte{rendezvous.NodeID, flow.leg.Entry.NodeID, flow.leg.Interior.NodeID}
	forward, err := flow.challenges(ctx, &view, uint8(admission.ForwardClass), forwardReceivers)
	if err != nil {
		return err
	}
	if err := turn.fundMissing(preparation, source, stockDemand{}, end); err != nil {
		return err
	}
	missingForward, err := preparation.Missing(forward)
	if err != nil {
		return err
	}
	controls := [][32]byte{introduction.NodeID, flow.issuer}
	if flow.reader {
		resolution, err := flow.leg.ResolutionDuty(view, flow.plan.Exclusions)
		if err != nil {
			return err
		}
		// A replacement Source needs a fresh Descriptor lookup before its
		// next Route preparation. Retain one paid Control at that duty.
		controls = append(controls, flow.issuer, resolution.NodeID)
	}
	if len(missingForward) != 0 {
		controls = append(controls, flow.issuer)
	}
	// Control funds the selected Introduction and the next Forward issuance,
	// retaining issuer Control afterward. A live Reader top-up can present one
	// while preserving the other for the next Source. Each right is drawn from
	// the original signed allocation in the existing class-specific exchanges.
	control, err := flow.challenges(ctx, nil, uint8(admission.ControlClass), controls)
	if err != nil {
		return err
	}
	demand := stockDemand{tokens: control, forwardAfterControl: uint32(len(missingForward))}
	if err := turn.fundMissing(preparation, source, demand, end); err != nil {
		return err
	}
	// Reobserve after Control issuance. The new Permission may cover
	// both classes, but each batch spends its own paid issuer Control.
	forward, err = flow.challenges(ctx, nil, uint8(admission.ForwardClass), forwardReceivers)
	if err != nil {
		return err
	}
	if err := turn.fundMissing(preparation, source, stockDemand{tokens: forward}, end); err != nil {
		return err
	}
	view, err = flow.authority.CurrentContext(ctx)
	if err != nil {
		return err
	}
	if err := errors.Join(view.MatchDuty(introduction, time.Now()), view.MatchDuty(rendezvous, time.Now())); err != nil {
		return err
	}
	return errors.Join(flow.leg.Check(view, time.Now()), ctx.Err(), source.Check())
}
