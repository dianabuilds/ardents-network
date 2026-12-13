//go:build linux || darwin

package reader

import (
	"context"
	"errors"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/connection"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/reachability"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// readerRoute retains the original selection and any configured Hosting budget for the
// Reader operation. Each physical Source joins its own reservations.
type readerRoute struct {
	installation *selection.Installation
	selected     *selection.Owner
	budget       *hosting.Budget
	borrowed     bool
}

func openReaderRoute(ctx context.Context, plan funding.Plan, authority funding.Authority, shared *funding.Parents) (_ *readerRoute, result error) {
	if shared != nil && !shared.Matches(plan) {
		return nil, errors.New("shared Reader Route owners do not match")
	}
	route := &readerRoute{borrowed: shared != nil}
	defer func() {
		if result != nil {
			result = errors.Join(result, route.close())
		}
	}()
	var err error
	if shared == nil {
		route.installation, err = selection.OpenInstallationContext(ctx, selection.InstallationConfig{EntryRoot: plan.EntryRoot, Current: authority.Current, Exclusions: plan.Exclusions})
		if err != nil {
			return nil, err
		}
	} else {
		route.installation, route.budget = shared.Entry(), shared.Budget()
	}
	route.selected, err = route.installation.BorrowContext(ctx, selection.RoleConfig{InteriorRoot: plan.InteriorRoot, Domain: 1})
	if err != nil {
		return nil, err
	}
	if shared == nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		route.budget, err = plan.OpenBudget()
		if err != nil {
			return nil, err
		}
	}
	return route, nil
}

func (route *readerRoute) close() error {
	if route == nil {
		return nil
	}
	err := route.selected.Close()
	if !route.borrowed {
		err = errors.Join(err, route.budget.Close(), route.installation.Close())
	}
	return err
}

// Each Source owns its history and physical work. Preparing another Source
// shares the already retained selection instead of opening the same root twice.
func (route *readerRoute) openSource(ctx context.Context, operation *executionruntime.Operation, plan funding.Plan, authority funding.Authority, holder *stock.Owner, target string, replay *connection.ReplayBudget) (_ *connection.InitiatorSource, closeSource func() error, result error) {
	if ctx == nil || ctx.Err() != nil || operation == nil || operation.CheckReader() != nil || plan.Domain != 1 || !authority.Available() || holder == nil {
		return nil, nil, errors.New("original document Reader composition is unavailable")
	}
	var source *connection.InitiatorSource
	var physical *prefix.Prefix
	var retireIssuance func()
	var err error
	history := &reachability.History{}
	var once sync.Once
	var terminal error
	closeAll := func() error {
		once.Do(func() {
			var cleanup error
			if source != nil {
				// Source retains its own exact physical result into this original
				// Operation; its full logical outcome remains with the caller.
				terminal = source.Close()
			} else {
				terminal = physical.Close()
				if physical != nil {
					var complete bool
					cleanup, complete = physical.CleanupResult()
					if !complete {
						cleanup = errors.Join(cleanup, errors.New("original partial Reader Prefix cleanup did not join"))
					}
				}
			}
			if retireIssuance != nil {
				retireIssuance()
			}
			cleanup = errors.Join(cleanup, history.Close())
			terminal = errors.Join(terminal, cleanup)
			operation.RetainCleanup(cleanup)
		})
		return terminal
	}
	defer func() {
		if result != nil {
			result = errors.Join(result, closeAll())
		}
	}()
	opening, err := funding.OpenReaderSource(operation.Context(), ctx, plan, route.selected, route.budget, authority, holder, operation.RetainCleanup)
	physical, retireIssuance = opening.Physical, opening.RetireIssuance
	if err != nil {
		return nil, nil, err
	}
	choice, err := selection.NewRendezvous(opening.Leg, authority.Current, plan.Exclusions)
	if err != nil {
		return nil, nil, err
	}
	config := connection.InitiatorSourceConfig{
		Operation: operation, Source: physical, History: history, Rendezvous: choice, TargetLink: target,
		Network: opening.Leg.Profile.Network, Profile: opening.Leg.Profile.Digest, Exclusions: plan.Exclusions,
		PrepareRoute:       opening.Flow.PrepareRoute,
		ReplayBudget:       replay,
		PrepareSource:      opening.PrepareSource,
		WorkSafetyNotAfter: opening.WorkUntil, WorkSafetyMaximum: opening.WorkUntil, NoNewRecoveryAfter: opening.NoNewRecoveryAfter,
	}
	if plan.Permission != nil && plan.ForwardInterval == 0 {
		config.ForwardUntil = opening.WorkUntil
	}
	source, err = connection.NewInitiatorSource(config)
	if err != nil {
		return nil, nil, err
	}
	return source, closeAll, nil
}
