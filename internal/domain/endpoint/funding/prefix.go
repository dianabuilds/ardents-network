package funding

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// PreparePrefix retains a genuine independent role selection and any configured
// Hosting reservation. It performs no dial and grants no ready physical prefix.
func PreparePrefix(ctx context.Context, plan Plan, selected *selection.Owner, budget *hosting.Budget, authority Authority, holder *stock.Owner) (prefix.Config, error) {
	leg, err := selectPrefixLeg(ctx, selected, authority, holder)
	if err != nil {
		return prefix.Config{}, err
	}
	return PrepareSelectedPrefix(ctx, plan, leg, budget, authority, holder)
}

func selectPrefixLeg(ctx context.Context, selected *selection.Owner, authority Authority, holder *stock.Owner) (selection.Leg, error) {
	if ctx == nil || selected == nil || !authority.Available() || authority.presentation == nil || holder == nil {
		return selection.Leg{}, errors.New("prefix preparation unavailable")
	}
	if err := ctx.Err(); err != nil {
		return selection.Leg{}, err
	}
	return selected.SelectContext(ctx)
}

// PrepareSelectedPrefix reserves resources for an already retained leg. This grants no selection
// or accepting observation. Prefix reobserves the original genuine authority
// before every opening/effect and at its final handoff.
func PrepareSelectedPrefix(ctx context.Context, plan Plan, leg selection.Leg, budget *hosting.Budget, authority Authority, holder *stock.Owner) (prefix.Config, error) {
	if ctx == nil || !authority.Available() || authority.witness == nil || authority.presentation == nil || holder == nil {
		return prefix.Config{}, errors.New("retained Publisher leg preparation unavailable")
	}
	if err := ctx.Err(); err != nil {
		return prefix.Config{}, err
	}
	witness, err := authority.witness()
	if err != nil {
		return prefix.Config{}, err
	}
	if err := witness.CheckCommit(leg.Profile); err != nil {
		return prefix.Config{}, err
	}
	if plan.Permission != nil {
		plan.Deadline = minRouteDeadline(plan.Deadline, leg.NotAfter)
	}
	reservation, err := plan.ReserveTraffic(ctx, budget, plan.Deadline)
	if err != nil {
		return prefix.Config{}, err
	}
	var once sync.Once
	var terminal error
	release := func() error { once.Do(func() { terminal = reservation.ReleaseJoined() }); return terminal }
	if err := ctx.Err(); err != nil {
		return prefix.Config{}, errors.Join(err, release())
	}
	return prefix.Config{Leg: leg, Current: authority.Current, Observer: authority.observer, NetworkWitness: witness, Deadline: plan.Deadline, ForwardInterval: plan.ForwardInterval, Release: release,
		HoldRefill: reservation.HoldRefill, Present: func(caller context.Context, hello ardp.Hello) ([]byte, error) {
			presentation := stock.Presentation{NetworkID: hello.NetworkID, StateGeneration: hello.StateGeneration, StateDigest: hello.StateDigest, ProfileDigest: hello.ProfileDigest, RecipientNodeID: hello.RecipientNodeID, RecipientDutyGeneration: hello.RecipientDutyGeneration, ChannelNonce: hello.ChannelNonce, Deadline: hello.Deadline}
			if err := authority.presentation(presentation); err != nil {
				return nil, err
			}
			class, err := role.AdmissionClass(hello.Purpose)
			if err != nil {
				return nil, err
			}
			return holder.Take(caller, presentation, uint8(class))
		}}, nil
}

func minRouteDeadline(end time.Time, bounds ...time.Time) time.Time {
	for _, bound := range bounds {
		if bound.Before(end) {
			end = bound
		}
	}
	return end
}

// ReserveOpening gives each physical JOIN Prefix its own local traffic budget.
func (plan Plan) ReserveOpening(budget *hosting.Budget, end time.Time) func(context.Context) (func() error, func(context.Context, uint64) (prefix.RefillHold, error), error) {
	return func(ctx context.Context) (func() error, func(context.Context, uint64) (prefix.RefillHold, error), error) {
		r, err := plan.ReserveTraffic(ctx, budget, end)
		if err != nil {
			return nil, nil, err
		}
		return r.ReleaseJoined, r.HoldRefill, nil
	}
}

func (r TrafficReservation) HoldRefill(ctx context.Context, additional uint64) (prefix.RefillHold, error) {
	if ctx == nil {
		return nil, errors.New("endpoint refill context is absent")
	}
	if r.budget == nil {
		return nil, ctx.Err()
	}
	limit := admission.ForwardClass.ByteLimit()
	held, err := r.budget.ReserveAdditionalJoint(ctx, r.held, hosting.AdditionalReservationRequest{
		Work:                 hosting.JointTraffic{Tx: additional, Rx: additional, Total: additional},
		RequiredOriginalWork: hosting.JointTraffic{Tx: limit, Rx: limit, Total: limit},
	})
	if err != nil {
		return nil, err
	}
	return held, nil
}
