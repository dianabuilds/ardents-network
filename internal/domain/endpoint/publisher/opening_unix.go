//go:build linux || darwin

package publisher

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/instance"
	publicationruntime "github.com/dianabuilds/ardents-network/internal/domain/publication/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

var errPublicationInstance = errors.New("Publisher Instance is unavailable")

func Open(ctx context.Context, plan Plan, routePlan funding.Plan, authority funding.Authority, holder *stock.Owner, operation *executionruntime.Operation, shared ...*funding.Parents) (Publication, error) {
	return openPublication(ctx, plan, routePlan, authority, holder, operation, nil, nil, shared...)
}

// openPublication takes ownership of the snapshot's original Instance root,
// or opens one here for other Publisher entry points.
func openPublication(ctx context.Context, plan Plan, routePlan funding.Plan, authority funding.Authority, holder *stock.Owner, operation *executionruntime.Operation, port filetransfer.ByteStreamPort, prepared *instance.Root, shared ...*funding.Parents) (_ Publication, result error) {
	defer func() { result = errors.Join(result, prepared.Close()) }()
	if ctx == nil || operation == nil || ctx != operation.Context() || operation.CheckPublisher() != nil || !authority.Available() || holder == nil || routePlan.Domain != 4 || !routePlan.DisjointRoots(plan.InstanceRoot, plan.Root, routePlan.EntryRoot, routePlan.InteriorRoot, routePlan.SourceInteriorRoot, routePlan.ResponderInteriorRoot) {
		return Publication{}, errors.New("publisher composition unavailable")
	}
	if operation.UsesByteStream() != (port != nil) {
		return Publication{}, errors.New("Publisher Application profile differs")
	}
	if len(shared) > 1 || len(shared) == 1 && !shared[0].Matches(routePlan) {
		return Publication{}, errors.New("shared Publisher Route owners do not match")
	}
	ownedParents := len(shared) == 0
	var installation *selection.Installation
	var budget *hosting.Budget
	var err error
	var sourceSelection, introSelection, responderSelection *selection.Owner
	var responderConfig prefix.Config
	var source, intro *prefix.Prefix
	var flow *funding.Flow
	private := prepared
	prepared = nil
	var history *durable.Root
	var owner *publicationruntime.Publisher
	var once sync.Once
	var terminal error
	closeAll := func() error {
		once.Do(func() {
			var physical error
			if owner != nil {
				terminal = owner.Close()
				cleanup, complete := owner.CleanupResult()
				if !complete {
					cleanup = errors.Join(cleanup, errors.New("original composed Publisher cleanup did not join"))
				}
				physical = cleanup
			} else {
				terminal = errors.Join(intro.Close(), source.Close())
				for _, original := range []*prefix.Prefix{intro, source} {
					if original == nil {
						continue
					}
					cleanup, complete := original.CleanupResult()
					if !complete {
						cleanup = errors.Join(cleanup, errors.New("original partial Publisher Prefix cleanup did not join"))
					}
					physical = errors.Join(physical, cleanup)
				}
				if responderConfig.Release != nil {
					returned := responderConfig.Release()
					terminal = errors.Join(terminal, returned)
					physical = errors.Join(physical, returned)
				}
			}
			owned := errors.Join(flow.ClosePayment(), private.Close(), history.Close(), responderSelection.Close(), introSelection.Close(), sourceSelection.Close())
			if ownedParents {
				if budget != nil {
					owned = errors.Join(owned, budget.Close())
				}
				owned = errors.Join(owned, installation.Close())
			}
			physical = errors.Join(physical, owned)
			terminal = errors.Join(terminal, physical)
			operation.RetainCleanup(physical)
		})
		return terminal
	}
	defer func() {
		if result != nil {
			result = errors.Join(result, closeAll())
		}
	}()
	if private == nil {
		private, err = instance.Open(ctx, plan.InstanceRoot)
		if err != nil {
			return Publication{}, setupFailure{errPublicationInstance, err}
		}
	}
	credential, err := private.Credential(ctx)
	if err != nil {
		return Publication{}, setupFailure{errPublicationInstance, err}
	}
	view, err := authority.Current()
	if err != nil {
		return Publication{}, err
	}
	value := credential.Delegation()
	if routePlan.Permission != nil && value.NotAfter.Before(routePlan.Deadline) {
		routePlan.Deadline = value.NotAfter
	}
	if value.Network != view.ProfileBinding().Network {
		return Publication{}, errors.Join(errPublicationInstance, errors.New("publisher Credential Network mismatch"))
	}
	history, err = durable.Open(ctx, durable.Config{Root: plan.Root, Target: value.Target, Network: value.Network})
	if err != nil {
		return Publication{}, setupFailure{errPublicationInstance, err}
	}
	binding, err := private.Bind(ctx, history)
	if err != nil {
		return Publication{}, setupFailure{errPublicationInstance, err}
	}
	if ownedParents {
		installation, err = selection.OpenInstallation(selection.InstallationConfig{EntryRoot: routePlan.EntryRoot, Current: authority.Current, Exclusions: routePlan.Exclusions})
		if err != nil {
			return Publication{}, err
		}
		budget, err = routePlan.OpenBudget()
		if err != nil {
			return Publication{}, err
		}
	} else {
		installation, budget = shared[0].Entry(), shared[0].Budget()
	}
	sourceSelection, err = installation.Borrow(selection.RoleConfig{InteriorRoot: routePlan.SourceInteriorRoot, Domain: 1})
	if err != nil {
		return Publication{}, err
	}
	introSelection, err = installation.Borrow(selection.RoleConfig{InteriorRoot: routePlan.InteriorRoot, Domain: 4})
	if err != nil {
		return Publication{}, err
	}
	responderSelection, err = installation.Borrow(selection.RoleConfig{InteriorRoot: routePlan.ResponderInteriorRoot, Domain: 3})
	if err != nil {
		return Publication{}, err
	}
	var sourceLeg selection.Leg
	// Initial Publication funds Forward for Introduction and Responder, then
	// Registration. The existing second bootstrap batch supplies their issuer
	// Controls and the already selected Descriptor Store Control. Two issuer
	// Controls remain after preparation, so the first Rendezvous Forward batch
	// needs no separate Control refill on the incoming capsule path.
	// The same finite allocation is debited now; failed setup never refunds it.
	source, sourceLeg, flow, err = funding.OpenSource(ctx, routePlan, sourceSelection, budget, authority, holder, 4, true, operation.RetainCleanup)
	if err != nil {
		return Publication{}, err
	}
	var leg selection.Leg
	introConfig, err := funding.PreparePrefix(ctx, routePlan, introSelection, budget, authority, holder)
	if err != nil {
		return Publication{}, err
	}
	introConfig.Present = flow.OpeningPresentation(introConfig.Leg)
	leg = introConfig.Leg
	responderConfig, err = funding.PreparePrefix(ctx, routePlan, responderSelection, budget, authority, holder)
	if err != nil {
		return Publication{}, errors.Join(err, introConfig.Release())
	}
	responderConfig.Present = flow.OpeningPresentation(responderConfig.Leg)
	if routePlan.Permission != nil {
		responderConfig.PresentTransfer = flow.PresentTransfer
		for _, end := range []time.Time{sourceLeg.NotAfter, introConfig.Deadline, responderConfig.Deadline} {
			if end.Before(routePlan.Deadline) {
				routePlan.Deadline = end
			}
		}
	}
	// Stock preparation grants no physical Responder: its first opening stays
	// after capsule validation and nonce commitment under the live Publisher.
	if err := flow.PrepareInitialOpening(ctx, leg, responderConfig.Leg); err != nil {
		return Publication{}, errors.Join(err, introConfig.Release())
	}
	intro, err = prefix.Open(ctx, introConfig)
	if err != nil {
		return Publication{}, errors.Join(err, introConfig.Release())
	}
	view, err = authority.Current()
	if err != nil {
		return Publication{}, err
	}
	duty, err := leg.IntroductionDuty(view, routePlan.Exclusions)
	if err != nil {
		return Publication{}, err
	}
	prepareResponder := func(caller context.Context) (prefix.Config, error) {
		// Retained leg is immutable. Selecting again would return fresh
		// observation timestamps and must not replace original role bindings.
		config, err := funding.PrepareSelectedPrefix(caller, routePlan, responderConfig.Leg, budget, authority, holder)
		if err == nil {
			config.Present = flow.OpeningPresentation(config.Leg)
			if routePlan.Permission != nil {
				config.PresentTransfer = flow.PresentTransfer
			}
		}
		return config, err
	}
	owner, err = publicationruntime.New(ctx, publicationruntime.Config{Operation: operation, Binding: binding, Source: source, Introduction: intro, Responder: responderConfig, PrepareResponder: prepareResponder,
		PrepareJoin: func(caller context.Context, source *prefix.SourceHandle, rendezvous network.RetainedDuty, refillingParents bool) error {
			var refillLeg *selection.Leg
			if refillingParents {
				refillLeg = &responderConfig.Leg
			}
			return flow.PrepareJoin(caller, source, rendezvous, refillLeg)
		},
		PrepareSource: func(caller context.Context) (prefix.Config, error) {
			return funding.PrepareSelectedPrefix(caller, routePlan, sourceLeg, budget, authority, holder)
		},
		Duty: duty, Deadline: routePlan.Deadline, Exclusions: routePlan.Exclusions})
	if err != nil {
		return Publication{}, err
	}
	flow.FollowSource(owner.CurrentSource)
	return Publication{owner: owner, close: closeAll, serve: func(caller context.Context) error {
		if port != nil {
			return serveByteStream(caller, owner, operation, port)
		}
		contract, err := DocumentContract(operation)
		if err != nil {
			return err
		}
		for {
			stream, err := owner.NextStream(caller, contract)
			if err != nil {
				if owner.StreamAcquisitionStopped(err) {
					// This loop acquired no work. The owning Withdraw/Close
					// still returns all retained work and physical failures.
					return nil
				}
				return err
			}
			transferred, err := operation.DeliverPublisherStream(caller, contract, stream)
			if !transferred {
				err = errors.Join(err, stream.Close())
			}
			if err != nil {
				return err
			}
		}
	}}, nil
}
