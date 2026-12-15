package hosting

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// ReservationRequest fixes work and cleanup coverage before any durable I/O.
// WorkUntil is the last time a reservation may be transferred for work.
// HoldUntil covers completion; neither date automatically refunds a reservation.
type ReservationRequest struct {
	Work, Termination    Traffic
	WorkUntil, HoldUntil time.Time
	RequiredWork         JointTraffic // Optional provider-counted minimum, excluding Termination.
}

// Reservation holds admitted work and termination capacity until the
// consumer joins that work and releases it. Losing the handle retains the debit.
type Reservation struct{ *reservationState }

type reservationState struct {
	mu sync.Mutex
	// Keep the issuing handle for identity only. All operations use the
	// captured open state, even if the caller later reuses its Budget slot.
	issuer *Budget
	owner  Budget
	// These are independent physical obligations. Only an interface
	// measurement changes usage. A joined addition never becomes original
	// work or termination capacity.
	workBytes        uint64
	terminationBytes uint64
	joinedWorkBytes  uint64
	released         bool
	err              error
	request          ReservationRequest
	parent           *reservationState
	borrowers        uint64
	refills          *reservationState // one additional borrower for this channel, guarded by the original lock
	sealed           bool
	additionErr      error
}

// ReserveAt requires the exact configured path as well as the open budget.
// A plan cannot charge another budget merely because both declare a quota.
func (owner *Budget) ReserveAt(ctx context.Context, root string, request ReservationRequest) (*Reservation, error) {
	if owner == nil || owner.budgetState == nil || owner.root == nil || root != owner.root.Name() {
		return nil, ErrUnavailable
	}
	return owner.Reserve(ctx, request)
}

// Reserve commits both work and termination before the caller may admit effects.
// A deadline cannot cross this period; the caller still enforces its independent
// original authority and byte/time limits. Low-watermark space is not lendable.
func (owner *Budget) Reserve(ctx context.Context, request ReservationRequest) (*Reservation, error) {
	if request.WorkUntil.IsZero() || request.HoldUntil.Before(request.WorkUntil) {
		return nil, ErrInvalid
	}
	var terminationBytes, workBytes uint64
	state, _, err := owner.transact(ctx, 0, func(state *checkedPeriod, now time.Time) error {
		if cause := context.Cause(owner.uncertainty); cause != nil {
			return cause
		}
		if !owner.currentDirectory() {
			return ErrUnavailable
		}
		view := state.observation(now)
		if view.Protect || view.Drain || !now.Before(request.WorkUntil) || request.HoldUntil.After(state.Policy.End) {
			return ErrCapacity
		}
		workCost, err := state.Policy.cost(request.Work)
		if err != nil {
			return err
		}
		if err := request.RequiredWork.checkCoverage(state.Policy, workCost); err != nil {
			return err
		}
		terminalCost, err := state.Policy.cost(request.Termination)
		if err != nil || workCost == 0 || terminalCost == 0 || terminalCost > math.MaxUint64-workCost {
			return ErrInvalid
		}
		workBytes, terminationBytes = workCost, terminalCost
		reserved := workCost + terminalCost
		if reserved > view.RemainingBytes || view.RemainingBytes-reserved < state.Policy.LowWatermarkBytes {
			return ErrCapacity
		}
		state.Reserved += reserved
		return nil
	})
	if err != nil {
		return nil, err
	}
	held := &Reservation{reservationState: &reservationState{issuer: owner, owner: *owner, workBytes: workBytes, terminationBytes: terminationBytes, request: request}}
	if !owner.currentDirectory() {
		return nil, errors.Join(ErrUnavailable, held.ReleaseJoined())
	}
	transferredAt := owner.now()
	if ctx.Err() != nil || transferredAt.Before(state.Observed) || !transferredAt.Before(request.WorkUntil) {
		return nil, errors.Join(ErrCapacity, ctx.Err(), held.ReleaseJoined())
	}
	return held, nil
}

// ReleaseJoined returns a reservation after its consumer has joined or after
// handoff was refused. It uses a separate bounded context so cancellation of
// the work cannot skip release.
func (reservation *Reservation) ReleaseJoined() error {
	return reservation.releaseJoined(context.Background())
}

// Only lease acquisition can return this exact error, after closing its file
// and before entering the journal transaction. A joined storage/close error
// can also wrap a deadline and must retain its original outcome.
var errLeaseWait = fmt.Errorf("hosting lease wait: %w", context.DeadlineExceeded)

func (reservation *Reservation) releaseJoined(parent context.Context) error {
	if parent == nil {
		return ErrInvalid
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	for {
		err := reservation.Release(ctx)
		if err != errLeaseWait || ctx.Err() != nil {
			return err
		}
	}
}

// Release is called only after the consumer has joined its admitted work and
// termination. Actual observed traffic stays spent; an ambiguous release is not
// retried as a second refund against another owner's reservation.
func (reservation *Reservation) Release(ctx context.Context) error {
	if reservation == nil || reservation.reservationState == nil {
		return nil
	}
	if reservation.parent != nil {
		reservation.parent.mu.Lock()
		defer reservation.parent.mu.Unlock()
	}
	reservation.mu.Lock()
	defer reservation.mu.Unlock()
	if reservation.released {
		return reservation.err
	}
	reservation.sealed = true
	if reservation.borrowers != 0 {
		return errors.Join(ErrReservationInUse, reservation.additionErr)
	}
	if reservation.additionErr != nil {
		return reservation.additionErr
	}
	mutating := false
	_, _, reservation.err = reservation.owner.transact(ctx, 0, func(state *checkedPeriod, _ time.Time) error {
		mutating = true
		// A refused callback can still persist the fresh interface
		// reading. Validate the entire return before mutating Reserved.
		remaining, ok := reservation.remainingAfterReturn(state.Reserved)
		if !ok {
			return errors.New("hosting reservation continuity is unavailable")
		}
		state.Reserved = remaining
		return nil
	})
	// A rejected context before this callback has not started a mutation and
	// leaves this handle retryable. Once the callback starts, a later storage
	// failure may follow a committed refund, so the handle remains unresolved.
	reservation.released = mutating
	if reservation.parent != nil && mutating && reservation.err == nil {
		reservation.parent.borrowers--
	}
	if reservation.parent != nil && mutating && reservation.err != nil {
		reservation.parent.sealed = true
		reservation.parent.additionErr = errors.Join(reservation.parent.additionErr, ErrUncertain, reservation.err)
	}
	return reservation.err
}

// DetachTermination transfers the original, already reserved termination
// share to a separate release owner. It creates no durable debit, new traffic
// or time. The work handle can no longer lend termination to additional work.
func (reservation *Reservation) DetachTermination() (func(context.Context) error, error) {
	if reservation == nil || reservation.reservationState == nil {
		return nil, ErrInvalid
	}
	p := reservation.reservationState
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.parent != nil || p.released || p.sealed || p.borrowers != 0 || p.workBytes == 0 || p.terminationBytes == 0 {
		return nil, ErrUnavailable
	}
	terminal := &Reservation{reservationState: &reservationState{owner: p.owner, terminationBytes: p.terminationBytes}}
	p.terminationBytes = 0
	p.request.Termination = Traffic{}
	return terminal.releaseJoined, nil
}

// The caller holds r.mu. Subtract each share without forming an unchecked sum.
func (r *reservationState) remainingAfterReturn(remaining uint64) (uint64, bool) {
	for _, part := range [...]uint64{r.workBytes, r.terminationBytes, r.joinedWorkBytes} {
		if part > remaining {
			return 0, false
		}
		remaining -= part
	}
	return remaining, true
}
