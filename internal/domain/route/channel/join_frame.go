//go:build join_limits

package channel

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

var errJoinFrame = errors.New("route JOIN frame outside reservation")

type joinDirection struct {
	position, offer, allowed uint64
	active                   *JoinFrame
	demand                   bool
}

// JoinFrame retains the entire outstanding promise through validation and
// settlement. The owner reports physical charges, never a second reservation
// for the same nested write. Only one actor per direction can use a ticket.
type JoinFrame struct {
	owner *JoinReservation
	input bool
	size  uint64
	left  joinAmounts
}

func (r *JoinReservation) direction(input bool) *joinDirection {
	if input {
		return &r.flow[1]
	}
	return &r.flow[0]
}

// SelectSend selects exactly one legal body. The caller keeps excess
// ciphertext for a later frame and does not hold a physical writer here.
func (r *JoinReservation) SelectSend(body int) (*JoinFrame, error) {
	return r.startFrame(false, body)
}

// BeginReceive checks the authenticated lane-1 BYTES length before reading
// the body. No short read counts as a complete frame.
func (r *JoinReservation) BeginReceive(body int) (*JoinFrame, error) {
	return r.startFrame(true, body)
}

func (r *JoinReservation) startFrame(input bool, body int) (*JoinFrame, error) {
	if r == nil || r.self != r || !r.side || body < 1 || body > ardp.MaximumJoinBytes {
		return nil, errJoinFrame
	}
	r.lock()
	defer r.unlock()
	if err := r.current(); err != nil {
		return nil, err
	}
	if r.nested != nil {
		return nil, errJoinFrame
	}
	d := r.direction(input)
	size := uint64(body + ardp.HeaderSize)
	if d.active != nil || d.allowed-d.position < size {
		return nil, errJoinFrame
	}
	f := &JoinFrame{owner: r, input: input, size: size, left: joinWire(size)}
	d.active = f
	if !input {
		for i, p := range r.parents() {
			p.joins.selected += f.left[i+1]
		}
	}
	return f, nil
}

// Convert exactly the original owner's hold. An admitted output is
// irrevocable. Complete input, not its header, establishes the new C.
func (r *JoinReservation) debit(level int, n uint64) {
	r.held[level] -= n
	if level == 0 {
		r.gross -= n
		return
	}
	p := r.parents()[level-1]
	p.joins.live -= n
	p.debitLocked(nil, n)
	p.signalPaidOutputLocked()
}

// Charge records an actual debit at the dedicated role (0), Interior (1)
// or Entry (2). Lower layers can settle a piece at a time. After seal, only
// already started work may settle. Partial effects survive failed I/O.
func (f *JoinFrame) Charge(level int, n uint64) error {
	if f == nil || f.owner == nil || level < 0 || level >= 3 || n == 0 {
		return errJoinFrame
	}
	r := f.owner
	r.lock()
	defer r.unlock()
	if r.direction(f.input).active != f || n > f.left[level] {
		return errJoinFrame
	}
	if f.left == joinWire(f.size) {
		if err := r.current(); err != nil {
			return err
		}
	}
	f.left[level] -= n
	if !f.input && level != 0 {
		r.parents()[level-1].joins.selected -= n
	}
	r.debit(level, n)
	return nil
}

// Cancel returns a proven unstarted selection. It cannot undo any debit.
func (f *JoinFrame) Cancel() error { return f.finish(true, nil) }

// Finish follows physical return and, on input, full validation. Failure
// seals this side only. Its parent and sibling claims stay live.
func (f *JoinFrame) Finish(cause error) error { return f.finish(false, cause) }

func (f *JoinFrame) finish(cancel bool, cause error) error {
	if f == nil || f.owner == nil {
		return errJoinFrame
	}
	r := f.owner
	r.lock()
	defer r.unlock()
	return f.finishLocked(cancel, cause)
}

func (f *JoinFrame) finishLocked(cancel bool, cause error) error {
	r := f.owner
	d := r.direction(f.input)
	if d.active != f || cancel && f.left != joinWire(f.size) {
		return errJoinFrame
	}
	d.active = nil
	for i, p := range r.parents() {
		if !f.input && r.nested == nil {
			p.joins.selected -= f.left[i+1]
		}
		p.signalPaidOutputLocked()
	}
	defer r.releaseJoined()
	if cancel {
		return nil
	}
	if cause == nil && f.left != (joinAmounts{}) {
		cause = errJoinFrame
	}
	if cause == nil {
		cause = r.current()
	}
	if cause != nil {
		r.closed = true
		return cause
	}
	// Only now is the packing slack proven. Rounding is per direction.
	before := joinPromise(d.offer - d.position)
	d.position += f.size
	after := joinPromise(d.offer - d.position)
	for i, cost := range joinWire(f.size) {
		slack := before[i] - after[i] - cost
		r.held[i] -= slack
		if i != 0 {
			r.parents()[i-1].joins.live -= slack
		}
	}
	d.demand = false
	r.feedbackProgress(!f.input)
	return nil
}
