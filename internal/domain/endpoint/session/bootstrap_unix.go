//go:build linux || darwin

package session

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/route/bootstrap"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// This composition retains actual selection and Hosting roots until the finite
// bootstrap transport joins. The subsequent admitted Prefix reopens those same
// retained roots; issuance cannot relabel the bootstrap generation.
func OpenBootstrap(ctx context.Context, plan funding.Plan, authority funding.Authority, holder *stock.Owner) (_ Prefix, result error) {
	if ctx == nil || !authority.Available() || holder == nil || plan.Domain != 1 || !plan.DisjointRoots(plan.EntryRoot, plan.InteriorRoot) {
		return Prefix{}, errors.New("route bootstrap composition invalid")
	}
	selected, err := selection.Open(ctx, selection.Config{EntryRoot: plan.EntryRoot, InteriorRoot: plan.InteriorRoot, Domain: 1, Current: authority.Current, Exclusions: plan.Exclusions})
	if err != nil {
		return Prefix{}, err
	}
	budget, err := plan.OpenBudget()
	if err != nil {
		return Prefix{}, errors.Join(err, selected.Close())
	}
	defer func() {
		if result != nil {
			result = errors.Join(result, selected.Close(), budget.Close())
		}
	}()
	leg, err := selected.SelectContext(ctx)
	if err != nil {
		return Prefix{}, err
	}
	end := minRouteDeadline(plan.Deadline, leg.NotAfter, time.Now().Add(bootstrap.Lifetime).UTC().Truncate(time.Second))
	if bound, ok := ctx.Deadline(); ok {
		end = minRouteDeadline(end, bound.UTC().Truncate(time.Second))
	}
	reservation, err := plan.ReserveTraffic(ctx, budget, end)
	if err != nil {
		return Prefix{}, err
	}
	var once sync.Once
	var releaseErr error
	release := func() error {
		once.Do(func() {
			releaseErr = errors.Join(reservation.ReleaseJoined(), selected.Close(), budget.Close())
		})
		return releaseErr
	}
	opened, err := prefix.OpenBootstrap(ctx, prefix.BootstrapConfig{Leg: leg, Current: authority.Current, Deadline: end, Release: release})
	if err != nil {
		return Prefix{}, errors.Join(err, release())
	}
	return Prefix{bootstrap: true, close: opened.Close, done: opened.Done(), issue: func(ctx context.Context, class uint8, receivers [][32]byte) error {
		return opened.Issue(ctx, end, funding.IssuerPreparation(ctx, authority, holder, leg, class, receivers, nil, nil))
	}}, nil
}
