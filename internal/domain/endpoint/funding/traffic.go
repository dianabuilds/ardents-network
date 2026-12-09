package funding

import (
	"context"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

// DisjointRoots includes the operator's accounting directory only when declared.
func (plan Plan) DisjointRoots(roots ...string) bool {
	if plan.HostingRoot != "" {
		roots = append(roots, plan.HostingRoot)
	}
	return pathsyntax.DisjointRoots(roots...)
}

// OpenBudget opens only an explicitly configured provider quota. A missing or
// unreadable configured journal is an error, including after an OS restart.
func (plan Plan) OpenBudget() (*hosting.Budget, error) {
	if plan.HostingRoot != "" {
		return hosting.Open(plan.HostingRoot)
	}
	if plan.Work != (hosting.Traffic{}) || plan.Termination != (hosting.Traffic{}) {
		return nil, errors.New("endpoint hosting amounts require a hosting root")
	}
	return nil, nil
}

// TrafficReservation holds the local provider quota, when configured, for a
// physical opening. Remote admission and Route flow control apply in both cases.
type TrafficReservation struct {
	budget *hosting.Budget
	held   *hosting.Reservation
}

func (plan Plan) ReserveTraffic(ctx context.Context, budget *hosting.Budget, end time.Time) (TrafficReservation, error) {
	if ctx == nil || (plan.HostingRoot != "") != (budget != nil) {
		return TrafficReservation{}, errors.New("endpoint hosting configuration differs from its open budget")
	}
	if err := ctx.Err(); err != nil {
		return TrafficReservation{}, err
	}
	if budget == nil {
		if plan.Work != (hosting.Traffic{}) || plan.Termination != (hosting.Traffic{}) {
			return TrafficReservation{}, errors.New("endpoint hosting amounts require a hosting root")
		}
		return TrafficReservation{}, nil
	}
	held, err := budget.Reserve(ctx, hosting.ReservationRequest{Work: plan.Work, Termination: plan.Termination, WorkUntil: end, HoldUntil: end.Add(5 * time.Second)})
	return TrafficReservation{budget: budget, held: held}, err
}

func (r TrafficReservation) ReleaseJoined() error {
	if r.held == nil {
		return nil
	}
	return r.held.ReleaseJoined()
}

func (r TrafficReservation) HoldRefill(ctx context.Context, additional uint64) (func() error, error) {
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
	return held.ReturnThroughOriginal, nil
}
