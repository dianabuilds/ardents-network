package hosting

import (
	"context"
	"errors"
	"slices"
	"time"
)

const maxPeriodGroup = 16

type periodRequest struct {
	owner     *Budget
	ctx, wait context.Context
	change    func(*checkedPeriod, time.Time) error
	done      chan struct{}
	claimed   bool
	followers []*periodRequest
	err       error
	state     checkedPeriod
}

func (owner *Budget) commitPeriod(ctx context.Context, change func(*checkedPeriod, time.Time) error) (checkedPeriod, error) {
	first := &periodRequest{owner: owner, ctx: ctx, change: change, done: make(chan struct{})}
	lease, err := queuePeriod(ctx, owner.root, first)
	if err != nil {
		return checkedPeriod{}, err
	}
	if lease == nil {
		return first.state, first.err
	}
	state, err := owner.readState(false)
	group := append([]*periodRequest{first}, first.followers...)
	if err == nil {
		err = owner.applyPeriodGroup(&state, group)
	}
	if closeErr := lease.close(); closeErr != nil {
		err = errors.Join(ErrUncertain, err, closeErr)
	}
	for _, r := range group {
		if err != nil {
			r.err = err
		} else {
			r.state = state
		}
		close(r.done)
	}
	return first.state, first.err
}

func (owner *Budget) refreshPeriod(state *checkedPeriod) error {
	now := owner.now()
	if now.Before(state.Observed) {
		return errors.New("hosting observation moved backward")
	}
	reading, err := owner.measure(state.Policy.Interfaces)
	if err != nil {
		return err
	}
	// A collector can reuse its buffer on the next observation.
	reading.Interfaces = slices.Clone(reading.Interfaces)
	return state.observe(reading, now)
}

// Samples may reuse a confirmed reading. They never join a mutation group.
func (owner *Budget) samplePeriod(ctx context.Context, maximumAge time.Duration) (checkedPeriod, error) {
	lease, err := acquireTransactionLease(ctx, owner.root)
	if err != nil {
		return checkedPeriod{}, err
	}
	var state checkedPeriod
	if err = ctx.Err(); err == nil {
		state, err = owner.readState(true)
	}
	if err == nil {
		now := owner.now()
		if now.Before(state.Observed) {
			err = errors.New("hosting observation moved backward")
		} else if now.Sub(state.Observed) > maximumAge {
			err = owner.refreshPeriod(&state)
			if err == nil && ctx.Err() == nil {
				if e := owner.writeState(state.hostingState); e != nil {
					err = errors.Join(ErrUncertain, e)
				}
			}
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if e := lease.close(); e != nil {
		err = errors.Join(ErrUncertain, err, e)
	}
	return state, err
}

// Finish all measurements before sealing any return. A later charge
// therefore limits even the first grant. On discontinuity preserve the
// valid prefix of measured usage, but run no reservation callbacks.
func (owner *Budget) applyPeriodGroup(state *checkedPeriod, group []*periodRequest) error {
	for i, r := range group {
		if err := r.owner.refreshPeriod(state); err != nil {
			if i > 0 {
				return errors.Join(err, owner.confirmPeriod(state))
			}
			return err
		}
	}
	for _, r := range group {
		r.err = r.ctx.Err()
		if r.err != nil || r.change == nil {
			continue
		}
		current := r.owner.now()
		if current.Before(state.Observed) {
			r.err = errors.New("hosting clock moved backward during observation")
			continue
		}
		r.err = r.change(state, current)
	}
	return owner.confirmPeriod(state)
}

func (owner *Budget) confirmPeriod(state *checkedPeriod) error {
	if err := owner.writeState(state.hostingState); err != nil {
		return errors.Join(ErrUncertain, err)
	}
	return nil
}
