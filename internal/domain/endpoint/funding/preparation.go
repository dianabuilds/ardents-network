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
	release, err := flow.beginPresentation(ctx)
	if err != nil {
		return err
	}
	defer release()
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
	if err := flow.fundMissing(ctx, preparation, source, stockDemand{tokens: challenges}, end); err != nil {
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

// A lost grant reply can consume a second paid Control. Replenish both
// possible presentations when only a pair remains, or one when a previous
// first-attempt success left a third token. Fold the replacements into the
// pending Control batch, paying for its issuer presentation exactly once.
func paidControlRefill(need *[3]uint32, auth, issuer [32]byte, held int) [][32]byte {
	replacements := [][32]byte{auth}
	if held == 2 {
		replacements = append(replacements, auth)
	}
	if need[0] == 0 {
		replacements = append(replacements, issuer)
	}
	need[0] += uint32(len(replacements))
	return replacements
}

func (flow *Flow) fundMissing(ctx context.Context, preparation *stock.Preparation, source routeStockIssuer, demand stockDemand, end time.Time) error {
	caller := ctx
	if request, ok := ctx.(interface{ OriginalRequest() context.Context }); ok {
		caller = request.OriginalRequest()
	}
	flow.mu.Lock()
	last := flow.lastIssuance
	flow.mu.Unlock()
	issue := func(end time.Time, class uint8, receivers [][32]byte, keepControl bool, retry ...stock.IssuanceIntent) error {
		retainAttempt := func(attempt stock.Attempt) {
			flow.mu.Lock()
			flow.lastIssuance = sourceIssuance{attempt: attempt, caller: caller, keepIssuerControl: keepControl}
			flow.mu.Unlock()
		}
		prepare := IssuerPreparation(ctx, flow.authority, flow.holder, flow.leg, class, receivers, preparation, retainAttempt, retry...)
		return source.Issue(ctx, end, func(binding prefix.IssuerBinding) (prefix.IssuerBatch, error) {
			batch, err := prepare(binding)
			if keepControl {
				batch.Present = func(caller context.Context, hello ardp.Hello) ([]byte, error) {
					return flow.presentRequested(caller, hello, nil, nil, true)
				}
			}
			return batch, err
		})
	}
	if original := flow.holder.Status(last.attempt).Retry; original != nil {
		// The turn belongs to this originating request. Retry its exact
		// exchange first, without provisioning fresh issuer Control.
		if source == nil {
			return errors.New("original Source stock unavailable before admission")
		}
		if original.Deadline.After(end) {
			return errors.New("original issuance retry exceeds current bounds")
		}
		if err := issue(original.Deadline, 0, nil, last.keepIssuerControl || demand.keepIssuerControl, *original); err != nil {
			return err
		}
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
	var replacements [][32]byte
	if flow.plan.Permission != nil {
		view, err := flow.authority.CurrentContext(ctx)
		if err != nil {
			return err
		}
		// Fund the exact class deficit and replace the issuer Control
		// spent on a Control exchange.
		var need [3]uint32
		need[class-1] = uint32(len(missing))
		if class == admission.ControlClass {
			need[0]++ // Replace the issuer Control consumed issuing this batch.
		} else {
			controls, err := flow.missingIssuerControls(ctx, preparation, class)
			if err != nil {
				return err
			}
			if len(controls) > 0 {
				need[0] = uint32(len(controls) + 1)
			}
		}
		current, err := preparation.CanIssue(need)
		if err != nil {
			return err
		}
		if !current {
			paid, ok := source.(permissionRoute)
			if !ok {
				return errors.New("original Source has no authorization channel")
			}
			auth := view.AuthorizationNodeID()
			controls, err := flow.challenges(ctx, &view, uint8(admission.ControlClass), [][32]byte{auth, auth, auth, flow.issuer})
			if err != nil {
				return err
			}
			absent, err := preparation.Missing(controls)
			if err != nil {
				return err
			}
			// A paid attempt requires a replay pair and an issuer Control.
			cold := len(absent) > 1 || len(absent) == 1 && absent[0].ReceiverNodeID == flow.issuer
			if class == admission.ControlClass {
				need[admission.ForwardClass-1] = demand.forwardAfterControl
			}
			if cold {
				paid = nil
				need[0] += 4 // Two authorization Controls and two issuer Controls.
			} else {
				replacements = paidControlRefill(&need, auth, flow.issuer, 3-len(absent))
			}
			if err := flow.obtain(ctx, preparation, need, cold, paid); err != nil {
				return err
			}
			if cold {
				if err := flow.bootstrap(ctx, preparation, end, [][32]byte{auth, auth, flow.issuer, flow.issuer}, true); err != nil {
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
	window := missing[0].WindowStart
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
			if err := flow.bootstrap(ctx, preparation, end, issuer[:len(firstControl)], true); err != nil {
				return err
			}
		}
	}
	receivers := make([][32]byte, 0, len(missing)+1)
	for _, challenge := range missing {
		receivers = append(receivers, challenge.ReceiverNodeID)
	}
	if class == admission.ControlClass {
		// Replace the issuer Control consumed by this same admitted exchange.
		receivers = append(receivers, flow.issuer)
		receivers = append(receivers, replacements...)
	} else {
		issuerMissing, err := flow.missingIssuerControls(ctx, preparation, class)
		if err != nil {
			return err
		}
		if len(issuerMissing) != 0 {
			for range len(issuerMissing) + 1 {
				replacements = append(replacements, flow.issuer)
			}
		}
		if len(replacements) > 0 {
			if err := issue(end, uint8(admission.ControlClass), replacements, demand.keepIssuerControl); err != nil {
				return err
			}
		}
	}
	return issue(end, uint8(class), receivers, demand.keepIssuerControl)
}

func (flow *Flow) missingIssuerControls(ctx context.Context, preparation *stock.Preparation, class admission.Class) ([]token.ClosedTokenContext, error) {
	controlsNeeded := [][32]byte{flow.issuer, flow.issuer}
	// A Publisher registration retains enough Control for an incoming
	// JOIN. A Reader retains an issuer Control for its next Source even
	// if shutting down interrupts a live refill after its presentation.
	if class == admission.RegistrationClass || flow.reader {
		controlsNeeded = append(controlsNeeded, flow.issuer)
	}
	issuerChallenges, err := flow.challenges(ctx, nil, uint8(admission.ControlClass), controlsNeeded)
	if err != nil {
		return nil, err
	}
	return preparation.Missing(issuerChallenges)
}

// PrepareJoin funds the accepted Rendezvous and the exact parents that need
// a refill through the original Source. Each later HELLO presents separately.
func (flow *Flow) PrepareJoin(ctx context.Context, source *prefix.SourceHandle, rendezvous network.RetainedDuty, refillLeg *selection.Leg) (result error) {
	if source == nil {
		return errors.New("JOIN preparation original Source absent")
	}
	if err := errors.Join(ctx.Err(), source.Check()); err != nil {
		return err
	}
	release, err := flow.beginPresentation(ctx)
	if err != nil {
		return err
	}
	defer release()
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
	if refillLeg != nil {
		if err := refillLeg.Check(view, view.ObservedAt()); err != nil {
			return err
		}
		receivers = append(receivers, refillLeg.Entry.NodeID, refillLeg.Interior.NodeID)
	}
	challenges, err := flow.challenges(ctx, &view, uint8(admission.ForwardClass), receivers)
	if err != nil {
		return err
	}
	end := minRouteDeadline(flow.plan.Deadline, time.Now().Add(admission.ControlClass.Lifetime()).UTC().Truncate(time.Second))
	if err := flow.fundMissing(ctx, preparation, source, stockDemand{tokens: challenges}, end); err != nil {
		return err
	}
	view, err = flow.authority.CurrentContext(ctx)
	if err != nil {
		return err
	}
	if refillLeg != nil {
		if err := refillLeg.Check(view, time.Now()); err != nil {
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
	release, err := flow.beginPresentation(ctx)
	if err != nil {
		return err
	}
	defer release()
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
	if err := flow.fundMissing(ctx, preparation, source, stockDemand{}, end); err != nil {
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
	if err := flow.fundMissing(ctx, preparation, source, demand, end); err != nil {
		return err
	}
	// Reobserve after Control issuance. The new Permission may cover
	// both classes, but each batch spends its own paid issuer Control.
	forward, err = flow.challenges(ctx, nil, uint8(admission.ForwardClass), forwardReceivers)
	if err != nil {
		return err
	}
	if err := flow.fundMissing(ctx, preparation, source, stockDemand{tokens: forward}, end); err != nil {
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
