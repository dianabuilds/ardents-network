package hosting

import (
	"context"
	"errors"
	"math"
	"time"
)

// JointTraffic bounds both component directions and their combined traffic.
// It describes a workload envelope, not measured counters or billing authority.
type JointTraffic struct {
	Tx, Rx, Total uint64
}

func (traffic JointTraffic) cost(policy Policy) (uint64, error) {
	if traffic.Total == 0 || traffic.Tx > traffic.Total || traffic.Rx > traffic.Total ||
		traffic.Tx < traffic.Total-traffic.Rx {
		return 0, ErrInvalid
	}
	switch policy.Directions {
	case "tx":
		return traffic.Tx, nil
	case "rx":
		return traffic.Rx, nil
	case "tx+rx":
		return traffic.Total, nil
	default:
		return 0, ErrInvalid
	}
}

func (traffic JointTraffic) checkCoverage(policy Policy, held uint64) error {
	if traffic == (JointTraffic{}) {
		return nil
	}
	needed, err := traffic.cost(policy)
	if err != nil {
		return err
	}
	if needed > held {
		return ErrCapacity
	}
	return nil
}

// AdditionalReservationRequest describes new work and the minimum coverage
// required from the original Work reservation, excluding Termination.
type AdditionalReservationRequest struct {
	Work, RequiredOriginalWork JointTraffic
	// WorkUntil, when supplied, must be covered by the original reservation.
	WorkUntil time.Time
}

// ReserveAdditionalJoint reserves an additional shared directional envelope,
// retaining the exact original termination dependency and absolute bounds.
// Release additions after physical join before releasing the original; early
// original Release seals additions and returns ErrReservationInUse without
// returning any capacity.
func (owner *Budget) ReserveAdditionalJoint(ctx context.Context, original *Reservation, additional AdditionalReservationRequest) (*Reservation, error) {
	if owner == nil || owner.budgetState == nil || ctx == nil || original == nil || original.reservationState == nil {
		return nil, ErrInvalid
	}
	p := original.reservationState
	p.mu.Lock()
	if p.owner != owner || p.parent != nil || p.released || p.sealed || p.request.Termination == (Traffic{}) || p.additionErr != nil || p.borrowers == math.MaxUint64 {
		p.mu.Unlock()
		return nil, ErrUnavailable
	}
	request := p.request
	if additional.WorkUntil.After(request.WorkUntil) {
		p.mu.Unlock()
		return nil, ErrCapacity
	}
	var reserved uint64
	mutating := false
	state, _, err := owner.transact(ctx, 0, func(state *checkedPeriod, now time.Time) error {
		if cause := context.Cause(owner.uncertainty); cause != nil {
			return cause
		}
		view := state.observation(now)
		if view.Protect || view.Drain || !now.Before(request.WorkUntil) || request.HoldUntil.After(state.Policy.End) {
			return ErrCapacity
		}
		if err := additional.RequiredOriginalWork.checkCoverage(state.Policy, p.workBytes); err != nil {
			return err
		}
		bytes, err := additional.Work.cost(state.Policy)
		if err != nil || bytes == 0 {
			return ErrInvalid
		}
		if bytes > view.RemainingBytes || view.RemainingBytes-bytes < state.Policy.LowWatermarkBytes {
			return ErrCapacity
		}
		reserved = bytes
		mutating = true
		state.Reserved += bytes
		return nil
	})
	if err != nil {
		if mutating {
			// The durable addition may exist, but no usable handle was handed
			// out. Retain both the uncertainty and its termination dependency.
			p.borrowers++
			p.sealed = true
			p.additionErr = errors.Join(ErrUncertain, err)
		}
		p.mu.Unlock()
		return nil, err
	}
	p.borrowers++
	addition := &Reservation{reservationState: &reservationState{owner: owner, bytes: reserved, parent: p,
		request: ReservationRequest{Work: Traffic{Tx: additional.Work.Tx, Rx: additional.Work.Rx}, WorkUntil: request.WorkUntil, HoldUntil: request.HoldUntil}}}
	p.mu.Unlock()
	handoffErr := p.checkAdditionalHandoff(ctx, state.Observed, request.WorkUntil)
	if handoffErr != nil {
		return nil, errors.Join(handoffErr, addition.ReleaseJoined())
	}
	return addition, nil
}

// The clock can reenter Release. Keep it outside mu, and never use a
// pre-wait observation to authorize work after another journal transaction.
func (p *reservationState) checkAdditionalHandoff(ctx context.Context, observed, until time.Time) error {
	before := p.owner.now()
	for {
		p.mu.Lock()
		sealed := p.sealed || p.released
		p.mu.Unlock()
		if sealed || before.Before(observed) || !before.Before(until) {
			return errors.Join(ErrCapacity, ctx.Err())
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		now := p.owner.now()
		if now.Before(before) || !now.Before(until) {
			return errors.Join(ErrCapacity, ctx.Err())
		}
		if p.mu.TryLock() {
			sealed = p.sealed || p.released
			p.mu.Unlock()
			if sealed {
				return errors.Join(ErrCapacity, ctx.Err())
			}
			return ctx.Err()
		}
		before = now
	}
}

// ExtendJoint adds a crossed debit before the same request reaches the
// wire. Both reservations borrow the same termination. Transfer only the
// independent return, without sealing the still-live parent or refunding it.
func (r *Reservation) ExtendJoint(ctx context.Context, n uint64) error {
	if r == nil || r.reservationState == nil || r.parent == nil || n == 0 {
		return ErrInvalid
	}
	p := r.parent
	p.mu.Lock()
	closed := r.released
	p.mu.Unlock()
	if closed {
		return ErrUnavailable
	}
	extra, err := p.owner.ReserveAdditionalJoint(ctx, &Reservation{p}, AdditionalReservationRequest{Work: JointTraffic{Tx: n, Rx: n, Total: n}})
	if err != nil {
		return err
	}
	p.mu.Lock()
	if r.released || p.sealed || p.additionErr != nil || ctx.Err() != nil || r.bytes > math.MaxUint64-extra.bytes {
		p.mu.Unlock()
		return errors.Join(ErrUnavailable, ctx.Err(), extra.ReleaseJoined())
	}
	r.mu.Lock()
	r.bytes += extra.bytes
	r.mu.Unlock()
	p.borrowers--
	extra.released = true
	p.mu.Unlock()
	return nil
}

// ReturnThroughOriginal transfers a joined addition's return to its original
// reservation. It seals the original to further additions and keeps the debit
// held until the original is released. Call only after this addition's
// physical work has joined and when the same caller will release the original.
func (reservation *Reservation) ReturnThroughOriginal() error {
	if reservation == nil || reservation.reservationState == nil || reservation.parent == nil {
		return ErrInvalid
	}
	p := reservation.parent
	p.mu.Lock()
	if p.additionErr != nil {
		// The original cannot come back through its normal release. Return
		// this independently known addition using its existing release path.
		p.mu.Unlock()
		return reservation.ReleaseJoined()
	}
	defer p.mu.Unlock()
	reservation.mu.Lock()
	defer reservation.mu.Unlock()
	if reservation.released {
		return reservation.err
	}
	if reservation.bytes > math.MaxUint64-p.bytes {
		return ErrInvalid
	}

	p.sealed = true
	p.bytes += reservation.bytes
	p.borrowers--
	reservation.released = true
	return nil
}
