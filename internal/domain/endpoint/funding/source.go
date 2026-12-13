package funding

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/bootstrap"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// ErrSourceBootstrapUnavailable is the refusal when the original Source
// needs cold stock but its finite Bootstrap allowance cannot fund an opening.
var ErrSourceBootstrapUnavailable = errors.New("original cold Source bootstrap allowance unavailable")

// Flow obtains stock only for this original operation's requested
// channels. Source, selection, authority and provider budget remain real owners.
type Flow struct {
	payment       *paymentSource
	authority     Authority
	holder        *stock.Owner
	plan          Plan
	leg           selection.Leg
	budget        *hosting.Budget
	openingHour   time.Time
	reader        bool
	issuer        [32]byte
	mu            sync.Mutex
	presenting    chan struct{}
	source        *prefix.Prefix
	currentSource func(context.Context) (*prefix.SourceHandle, error)
	initial       *stock.Preparation
	lastIssuance  sourceIssuance
	retain        func(error)
}

type sourceIssuance struct {
	attempt           stock.Attempt
	caller            context.Context
	keepIssuerControl bool
}

// A supplied observation is local to the current preparation effect.
func (flow *Flow) challenges(view *network.RuntimeView, class uint8, receivers [][32]byte) ([]token.ClosedTokenContext, error) {
	if view == nil {
		current, err := flow.authority.Current()
		if err != nil {
			return nil, err
		}
		view = &current
	}
	if view.ProfileBinding().Digest != flow.leg.Profile.Digest {
		return nil, errors.New("original Source issuing profile changed")
	}
	result := make([]token.ClosedTokenContext, 0, len(receivers))
	for _, id := range receivers {
		member, err := view.Member(id, view.ObservedAt())
		if err != nil {
			return nil, err
		}
		result = append(result, token.ClosedTokenContext{NetworkID: view.ProfileBinding().Network,
			ProfileDigest: view.ProfileBinding().Digest, IssuerNodeID: view.IssuerNodeID(),
			ReceiverNodeID: id, ReceiverDutyGeneration: member.DutyGeneration, Class: class,
			WindowStart: admission.IssuingCohort(view.ProfileBinding().NotBefore, view.ObservedAt(), view.AuthorizationNodeID() != [32]byte{}), ShortCohort: view.AuthorizationNodeID() != [32]byte{}})
	}
	return result, nil
}

// bootstrap owns only the finite issuer exchange and joins its restricted
// prefix before handing Stock back to the original caller. A new Source may
// request its Forward pair first. A retained Source needs only first Control.
func (flow *Flow) bootstrap(ctx context.Context, preparation *stock.Preparation, limit time.Time, controlReceivers [][32]byte, renewed bool) (result error) {
	if len(controlReceivers) < 1 || len(controlReceivers) > admission.MaximumBatchTokens {
		return errors.New("initial issuer Control stock count invalid")
	}
	var forwardReceivers [][32]byte
	if !renewed {
		requested, err := flow.challenges(nil, uint8(admission.ForwardClass), [][32]byte{flow.leg.Entry.NodeID, flow.leg.Interior.NodeID})
		if err != nil {
			return err
		}
		missing, err := preparation.Missing(requested)
		if err != nil || len(missing) == 0 {
			return err
		}
		for _, challenge := range missing {
			forwardReceivers = append(forwardReceivers, challenge.ReceiverNodeID)
		}
	}
	if flow.holder.Status().BootstrapRemaining != 2 {
		return ErrSourceBootstrapUnavailable
	}
	end := minRouteDeadline(limit, flow.leg.NotAfter, time.Now().Add(bootstrap.Lifetime).UTC().Truncate(time.Second))
	if bound, ok := ctx.Deadline(); ok {
		end = minRouteDeadline(end, bound.UTC().Truncate(time.Second))
	}
	reservation, err := flow.plan.ReserveTraffic(ctx, flow.budget, end)
	if err != nil {
		return err
	}
	release := sync.OnceValue(reservation.ReleaseJoined)
	physical, err := prefix.OpenBootstrap(ctx, prefix.BootstrapConfig{Leg: flow.leg, Current: flow.authority.Current,
		Deadline: end, Release: release})
	if err != nil {
		cleanup := prefix.OpeningRetirement(err)
		if cleanup == nil {
			cleanup = release()
			err = errors.Join(err, cleanup)
		}
		if cleanup != nil {
			flow.retain(cleanup)
		}
		return err
	}
	var binding stock.ExchangeBinding
	defer func() {
		result = errors.Join(result, physical.Close())
		cleanup, joined := physical.CleanupResult()
		if !joined {
			cleanup = errors.Join(cleanup, errors.New("original issuer bootstrap did not join"))
		} else if binding != (stock.ExchangeBinding{}) {
			result = errors.Join(result, preparation.DiscardJoinedBootstrapBatch(binding))
		}
		flow.retain(cleanup)
	}()
	issue := func(class admission.Class, receivers [][32]byte) error {
		prepare := IssuerPreparation(ctx, flow.authority, flow.holder, flow.leg, uint8(class), receivers, preparation, nil)
		return physical.Issue(ctx, end, func(original prefix.IssuerBinding) (prefix.IssuerBatch, error) {
			binding = stock.ExchangeBinding{ID: original.ID, ProfileDigest: original.ProfileDigest}
			return prepare(original)
		})
	}
	if len(forwardReceivers) != 0 {
		if err := issue(admission.ForwardClass, forwardReceivers); err != nil {
			return err
		}
	}
	return issue(admission.ControlClass, controlReceivers)
}

// Present uses the exact live generation for Reader parent refills, leaving
// one Forward for its successor. A normal opening presents without a floor.
func (flow *Flow) Present(ctx context.Context, hello ardp.Hello, refilling *prefix.Prefix) ([]byte, error) {
	recipients := [][32]byte{hello.RecipientNodeID}
	if refilling != nil {
		recipients = append(recipients, hello.RecipientNodeID)
	}
	return flow.presentRequested(ctx, hello, recipients, refilling, false, false)
}

// OpeningPresentation funds the exact two retained forwarding recipients when
// their parent operation first presents for Entry. Initial and refill paths
// each present independently at both HELLO bindings. Terminal roles retain
// on-demand issuance, and only missing Stock is issued.
func (flow *Flow) OpeningPresentation(leg selection.Leg) role.Presentation {
	return func(ctx context.Context, hello ardp.Hello) ([]byte, error) {
		if hello.Purpose != ardp.PurposeForwarding || hello.RecipientNodeID != leg.Entry.NodeID {
			return flow.Present(ctx, hello, nil)
		}
		interior := role.Authority{Current: flow.authority.Current, Duty: leg.Interior, Profile: leg.Profile}
		if _, err := interior.Member(); err != nil {
			return nil, err
		}
		return flow.presentRequested(ctx, hello, [][32]byte{leg.Entry.NodeID, leg.Interior.NodeID}, nil, false, false)
	}
}

func (flow *Flow) presentRequested(ctx context.Context, hello ardp.Hello, requestedReceivers [][32]byte, refilling *prefix.Prefix, keepIssuerControl, transfer bool) (_ []byte, result error) {
	presentation := stock.Presentation{NetworkID: hello.NetworkID, StateGeneration: hello.StateGeneration,
		StateDigest: hello.StateDigest, ProfileDigest: hello.ProfileDigest, RecipientNodeID: hello.RecipientNodeID,
		RecipientDutyGeneration: hello.RecipientDutyGeneration, ChannelNonce: hello.ChannelNonce, Deadline: hello.Deadline}
	if err := flow.authority.presentation(presentation); err != nil {
		return nil, err
	}
	class, err := role.AdmissionClass(hello.Purpose)
	if err != nil {
		return nil, err
	}
	// An admitted issuer exchange consumes already funded Control. It cannot
	// recursively issue its own missing token or reset bootstrap allowance.
	issuerControl := class == admission.ControlClass && hello.RecipientNodeID == flow.issuer
	if keepIssuerControl && (!issuerControl || hello.Purpose != ardp.PurposeIssuer) {
		return nil, errors.New("issuer presentation differs for Reader refill")
	}
	if issuerControl || hello.Purpose == ardp.PurposeAuthorization {
		presentation.KeepIssuerControl = keepIssuerControl
		return flow.holder.Take(ctx, presentation, uint8(class))
	}
	presentation.KeepForward = refilling != nil
	// Stock owns atomic consumption and allows already funded presentation
	// while another original preparation issues different missing rights.
	// Every Take independently observes authority and durably marks the token.
	// Only absence before consumption may enter preparation; other failures
	// cannot trigger another attempt or reconstruct a consumed token.
	raw, takeErr := flow.holder.Take(ctx, presentation, uint8(class))
	if takeErr == nil || stock.TransferFailureStage(takeErr) != "stock" {
		return raw, takeErr
	}
	release, err := flow.beginPresentation(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if transfer {
		view, err := flow.authority.Current()
		if err != nil || view.ProfileBinding() != flow.leg.Profile {
			return nil, errors.Join(errors.New("transfer funding authority changed"), err)
		}
		if !view.ObservedAt().Before(flow.leg.NotAfter) {
			donor, err := flow.payment.current(ctx, flow, view, hello.Deadline)
			if err != nil {
				return nil, err
			}
			if refilling != nil {
				refilling = donor.source
			}
			return donor.presentRequested(ctx, hello, requestedReceivers, refilling, keepIssuerControl, false)
		}
	}
	flow.mu.Lock()
	preparation, source, currentSource := flow.initial, flow.source, flow.currentSource
	flow.mu.Unlock()
	if preparation == nil {
		preparation, err = flow.holder.Prepare(ctx)
		if err != nil {
			return nil, err
		}
		defer func() { result = errors.Join(result, preparation.Close()) }()
	}
	requested, err := flow.challenges(nil, uint8(class), requestedReceivers)
	if err != nil {
		return nil, err
	}
	var issuingSource routeStockIssuer
	switch {
	case refilling != nil:
		issuingSource = refilling
	case currentSource != nil:
		handle, err := currentSource(ctx)
		if err != nil {
			return nil, err
		}
		defer handle.Close()
		issuingSource = handle
	case source != nil:
		issuingSource = source
	}
	end := minRouteDeadline(flow.plan.Deadline, hello.Deadline, time.Now().Add(admission.ControlClass.Lifetime()).UTC().Truncate(time.Second))
	demand := stockDemand{tokens: requested, keepIssuerControl: flow.reader && refilling != nil}
	if err := flow.fundMissing(ctx, preparation, issuingSource, demand, end); err != nil {
		return nil, err
	}
	return flow.holder.Take(ctx, presentation, uint8(class))
}

// Concurrent missing-token paths share one Stock preparation owner. Serialize
// preparation through the joined issuance and final Take, retaining each
// original caller's cancellation. The issuer's already funded Control path
// above must bypass this coordination: it is borrowed by the active issuance.
func (flow *Flow) beginPresentation(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	flow.mu.Lock()
	if flow.presenting == nil {
		flow.presenting = make(chan struct{}, 1)
	}
	presenting := flow.presenting
	flow.mu.Unlock()
	select {
	case presenting <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		<-presenting
		return nil, err
	}
	// The previous owner released the turn after joining its issuer exchange.
	// Only a retired caller loses the right to retry the exact pending batch.
	flow.mu.Lock()
	last := flow.lastIssuance
	flow.mu.Unlock()
	if flow.holder.Status(last.attempt).Retry != nil {
		if last.caller.Err() != nil {
			last.attempt.Discard()
			flow.mu.Lock()
			flow.lastIssuance = sourceIssuance{}
			flow.mu.Unlock()
		} else {
			caller := ctx
			if request, ok := ctx.(interface{ OriginalRequest() context.Context }); ok {
				caller = request.OriginalRequest()
			}
			if !reflect.ValueOf(caller).Comparable() || caller != last.caller {
				<-presenting
				return nil, errors.New("original issuance retry belongs to another live request")
			}
		}
	}
	return func() { <-presenting }, nil
}

func OpenSource(ctx context.Context, plan Plan, selected *selection.Owner, budget *hosting.Budget,
	authority Authority, holder *stock.Owner, controls int, resolution bool, retain func(error)) (*prefix.Prefix, selection.Leg, *Flow, error) {
	return openSource(ctx, ctx, plan, selected, budget, authority, holder, sourceOpening{controls: controls, resolution: resolution}, retain)
}

// ReaderSource retains the original Reader pair and its work bounds for Connection.
// PrepareSource obtains a fresh reservation for that same pair on physical reopen.
type ReaderSource struct {
	Physical                      *prefix.Prefix
	Leg                           selection.Leg
	Flow                          *Flow
	WorkUntil, NoNewRecoveryAfter time.Time
	PrepareSource                 func(context.Context) (prefix.Config, error)
	// RetireIssuance runs after the whole original Reader Source joins.
	RetireIssuance func()
}

const readerRecoveryMargin = 5 * time.Second

// OpenReaderSource binds the original Operation and selected Leg before Hosting
// or issuance. The independent setup caller can interrupt the unfinished opening.
func OpenReaderSource(operation, setup context.Context, plan Plan, selected *selection.Owner, budget *hosting.Budget,
	authority Authority, holder *stock.Owner, retain func(error)) (ReaderSource, error) {
	physical, leg, flow, err := openSource(operation, setup, plan, selected, budget, authority, holder,
		sourceOpening{reader: true, controls: 1, resolution: true}, retain)
	if err != nil {
		// The caller joins any physical Source if closing its Stock preparation failed.
		return ReaderSource{Physical: physical}, err
	}
	return ReaderSource{Physical: physical, Leg: leg, Flow: flow,
		WorkUntil: flow.plan.Deadline, NoNewRecoveryAfter: flow.plan.Deadline.Add(-readerRecoveryMargin),
		RetireIssuance: func() {
			flow.retain(flow.ClosePayment())
			flow.mu.Lock()
			last := flow.lastIssuance
			flow.lastIssuance = sourceIssuance{}
			flow.mu.Unlock()
			last.attempt.Discard()
		},
		PrepareSource: func(ctx context.Context) (prefix.Config, error) {
			config, err := PrepareSelectedPrefix(ctx, flow.plan, leg, budget, authority, holder)
			config.PresentParentRefill = flow.Present
			if flow.payment != nil {
				config.PresentTransfer = flow.PresentTransfer
			}
			return config, err
		}}, nil
}

func readerWorkUntil(operation context.Context, requested, legEnd time.Time) (time.Time, error) {
	if operation == nil {
		return time.Time{}, errors.New("original Reader Operation absent")
	}
	end := minRouteDeadline(requested, legEnd)
	if deadline, ok := operation.Deadline(); ok {
		end = minRouteDeadline(end, deadline)
	}
	end = end.UTC().Truncate(time.Second)
	if !time.Now().Before(end.Add(-readerRecoveryMargin)) {
		return time.Time{}, errors.New("original Reader Work Safety interval exhausted")
	}
	return end, operation.Err()
}

type sourceOpening struct {
	controls   int
	resolution bool
	payment    bool
	reader     bool
}

func openSource(caller, ctx context.Context, plan Plan, selected *selection.Owner, budget *hosting.Budget, authority Authority, holder *stock.Owner,
	opening sourceOpening, retain func(error)) (_ *prefix.Prefix, _ selection.Leg, _ *Flow, result error) {
	if retain == nil {
		return nil, selection.Leg{}, nil, errors.New("original Source cleanup owner absent")
	}
	preparation, err := holder.Prepare(ctx)
	if err != nil {
		return nil, selection.Leg{}, nil, err
	}
	defer func() { result = errors.Join(result, preparation.Close()) }()
	leg, err := selectPrefixLeg(ctx, selected, authority, holder)
	if err != nil {
		return nil, selection.Leg{}, nil, err
	}
	if opening.payment || plan.Permission != nil && !opening.reader {
		plan.Deadline = minRouteDeadline(plan.Deadline, leg.NotAfter)
	}
	if opening.reader {
		plan.Deadline, err = readerWorkUntil(caller, plan.Deadline, leg.NotAfter)
		if err != nil {
			return nil, selection.Leg{}, nil, err
		}
	}
	config, err := PrepareSelectedPrefix(ctx, plan, leg, budget, authority, holder)
	if err != nil {
		return nil, selection.Leg{}, nil, err
	}
	flow := &Flow{authority: authority, holder: holder, plan: plan, leg: config.Leg, budget: budget, initial: preparation, retain: retain, reader: opening.reader}
	view, err := authority.Current()
	if err != nil {
		return nil, selection.Leg{}, nil, errors.Join(err, config.Release())
	}
	issuer, err := config.Leg.IssuerDuty(view)
	if err != nil {
		return nil, selection.Leg{}, nil, errors.Join(err, config.Release())
	}
	flow.issuer = issuer.NodeID
	if plan.Permission != nil && !opening.payment {
		flow.payment = &paymentSource{operation: caller, selection: selected}
		config.PresentTransfer = flow.PresentTransfer
	}
	if (view.AuthorizationNodeID() != [32]byte{}) != (plan.Permission != nil) {
		return nil, selection.Leg{}, nil, errors.Join(errors.New("endpoint Permission mode differs from signed State"), config.Release())
	}
	flow.openingHour = admission.IssuingCohort(view.ProfileBinding().NotBefore, view.ObservedAt(), view.AuthorizationNodeID() != [32]byte{})
	if opening.controls < 1 || opening.controls > admission.MaximumBatchTokens {
		return nil, selection.Leg{}, nil, errors.Join(errors.New("initial issuer Control stock count invalid"), config.Release())
	}
	controlReceivers := make([][32]byte, opening.controls)
	for index := range controlReceivers {
		controlReceivers[index] = flow.issuer
	}
	if plan.Permission != nil {
		// A paid grant replay uses a new role channel and consumes its own Control.
		controlReceivers = append(controlReceivers, view.AuthorizationNodeID(), view.AuthorizationNodeID())
	}
	if opening.resolution {
		// The signed inventory determines this recipient before bootstrap.
		// Its actual role operation still reselects and verifies it afresh.
		duty, err := config.Leg.ResolutionDuty(view, plan.Exclusions)
		if err != nil {
			return nil, selection.Leg{}, nil, errors.Join(err, config.Release())
		}
		controlReceivers = append(controlReceivers, duty.NodeID)
	}
	if opening.payment {
		if err := flow.preparePaymentOpening(ctx, preparation, controlReceivers); err != nil {
			return nil, selection.Leg{}, nil, errors.Join(err, config.Release())
		}
	} else if plan.Permission != nil {
		// The cold exchange opens the two forwarding parents and funds the
		// known Control recipients. Subsequent demand uses the paid Source.
		need := [3]uint32{uint32(len(controlReceivers)), 2, 0}
		current, err := preparation.CanIssue(need)
		if err == nil && !current {
			err = flow.obtain(ctx, preparation, need, true, nil)
		}
		if err != nil {
			return nil, selection.Leg{}, nil, errors.Join(err, config.Release())
		}
	}
	if !opening.payment {
		err = flow.bootstrap(ctx, preparation, plan.Deadline, controlReceivers, false)
	}
	if err != nil {
		cleanup := config.Release()
		if cleanup != nil {
			retain(cleanup)
		}
		return nil, selection.Leg{}, nil, errors.Join(err, cleanup)
	}
	config.Present = func(ctx context.Context, hello ardp.Hello) ([]byte, error) {
		return flow.Present(ctx, hello, nil)
	}
	if opening.reader {
		config.PresentParentRefill = flow.Present
	}
	physical, err := prefix.OpenDuringSetup(caller, ctx, config)
	if err != nil {
		cleanup := prefix.OpeningRetirement(err)
		if cleanup == nil {
			cleanup = config.Release()
			err = errors.Join(err, cleanup)
		}
		if cleanup != nil {
			retain(cleanup)
		}
		return nil, selection.Leg{}, nil, err
	}
	flow.mu.Lock()
	flow.source, flow.initial = physical, nil
	flow.mu.Unlock()
	return physical, config.Leg, flow, nil
}

// FollowSource binds the live Publisher's retained Source acquisition after
// original construction transfers it. Funding never resolves another Source
// while preparing an already acquired generation.
func (flow *Flow) FollowSource(current func(context.Context) (*prefix.SourceHandle, error)) {
	flow.mu.Lock()
	flow.currentSource = current
	flow.mu.Unlock()
}
