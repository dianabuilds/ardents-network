package channel

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// refillCapacityDelta means no output started: release serialization before
// requesting the additional local capacity exposed by intervening traffic.
type refillCapacityDelta struct{ additional uint64 }

// ErrForwardRefused leaves the previously confirmed time and byte bounds live.
var ErrForwardRefused = errors.New("forward successor refused")

// parentExchange is the one in-flight lane-zero exchange. Its fields belong
// to the session lock; the control lane borrows this same state rather than
// keeping another accounting witness or capacity counter.
type parentExchange struct {
	refusal      error
	originalEnd  time.Time
	timeOnly     bool
	request      [32]byte // incoming sequenced exchange, guarded by Session.mu
	repeat       bool
	expected     ardp.ForwardReceipt
	traffic      *TrafficRefill
	caller       context.Context
	reply        chan ardp.Frame
	charged      bool
	witness      uint64
	remaining    uint64
	held         uint64
	requiresHold bool
}

func (x *parentExchange) checkReceipt(f ardp.Frame) error {
	if x.expected.Sequence != 0 {
		got, err := ardp.DecodeForwardReceipt(f)
		if err == nil && got.Sequence == x.expected.Sequence && got.Request == x.expected.Request && got.Bytes == 0 && got.Until.Equal(x.originalEnd) {
			return ErrForwardRefused
		}
		if x.timeOnly && err == nil && got.Bytes != 0 && got.Bytes <= x.remaining {
			// Opposite-direction frames may have crossed this request.
			// The peer reports its own witness, never new local credit.
			got.Bytes = x.expected.Bytes
		}
		if err != nil || got != x.expected {
			return errors.New("forward receipt differs from pending successor")
		}
		return nil
	}
	status, credit, err := ardp.DecodeAcceptFrame(f)
	if err != nil || status != 0 || credit != Window {
		return errors.New("route refill acknowledgement refused")
	}
	return nil
}

// ForwardFrame binds the next request of this original channel. Its caller
// already owns the pending exchange. Only the sole reader commits a receipt.
func (s *Session) ForwardFrame(binding [32]byte, until time.Time, raw []byte) (ardp.Frame, error) {
	return s.PaymentFrame(binding, until, raw, true)
}

// PaymentFrame binds a byte or time successor to this physical predecessor.
func (s *Session) PaymentFrame(binding [32]byte, until time.Time, raw []byte, refill bool) (ardp.Frame, error) {
	s.mu.Lock()
	last := s.lastForward
	s.mu.Unlock()
	return (ardp.ForwardRequest{Binding: binding, Previous: last.Request, Sequence: last.Sequence + 1, RefillBytes: refill, Until: until, Token: raw}).Frame()
}

func (e *refillCapacityDelta) Error() string { return "route refill capacity changed before output" }

// ExchangeParent keeps one requested control exchange on the original parent. Its
// sole reader delivers ACCEPT; presentation cannot start a second reader.
func (s *Session) ExchangeParent(ctx, caller context.Context, end time.Time, remaining uint64, prepare func(context.Context) (ardp.Frame, error), holds ...func(context.Context, uint64) error) error {
	if ctx == nil || caller == nil || prepare == nil || remaining == 0 {
		return errors.New("route replenishment composition unavailable")
	}
	s.mu.Lock()
	if s.stopped || (s.dedicated && s.joinReceiveLane == nil) || s.exchange != nil || s.parentControl != nil || s.used+s.selectedOutputCharge >= s.limit || end != s.end {
		s.mu.Unlock()
		return errors.New("route replenishment parent unavailable")
	}
	traffic, _ := caller.(*TrafficRefill)
	exchange := &parentExchange{remaining: remaining, traffic: traffic, originalEnd: s.confirmedForwardEnd()}
	s.exchange = exchange
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.exchange = nil; s.mu.Unlock() }()
	if traffic != nil {
		defer traffic.finishExchange(exchange)
	}
	check := func() error {
		if err := errors.Join(ctx.Err(), caller.Err(), s.ctx.Err()); err != nil {
			return err
		}
		if s.check != nil {
			return errors.Join(s.check(), ctx.Err(), caller.Err(), s.ctx.Err())
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	frame, err := prepare(ctx)
	if err != nil {
		return err
	}
	defer clear(frame.Body)
	if frame.Kind == ardp.KindForwardRenew {
		request, decodeErr := ardp.DecodeForwardRequest(frame)
		if decodeErr != nil || request.Until.Before(exchange.originalEnd) || request.Until.After(end) || !request.RefillBytes && !request.Until.After(exchange.originalEnd) {
			return errors.New("invalid Forward payment bounds")
		}
		exchange.timeOnly = !request.RefillBytes
		exchange.expected, err = ardp.CommitForward(frame, request.Until, remaining)
		if err != nil {
			return err
		}
	}
	// The steps before the output loop only set up local exchange state.
	// Preserve cancellation here; the loop reobserves authority before writing.
	if err := errors.Join(ctx.Err(), caller.Err(), s.ctx.Err()); err != nil {
		return err
	}
	op, cancel := context.WithCancelCause(s.ctx)
	defer cancel(nil)
	request := requestContext{Context: ctx, caller: caller}
	control := &Lane{s: s, end: s.end, hardEnd: s.end, writeEnd: s.end, ctx: op, caller: request, cancel: cancel}
	if end, ok := ctx.Deadline(); ok && end.Before(control.writeEnd) {
		control.writeEnd = end
	}
	reply := make(chan ardp.Frame, 1)
	s.mu.Lock()
	exchange.reply = reply
	exchange.caller = request
	control.refill = exchange
	s.mu.Unlock()
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(interrupted)
		s.mu.Lock()
		control.stopLocked(ctx.Err())
		deadline := control.interruptOutputLocked()
		s.mu.Unlock()
		_, err := s.applyOutputDeadline(deadline)
		if err != nil {
			s.Retire(err)
		}
	})
	defer func() {
		if !stop() {
			<-interrupted
		}
	}()
	exchange.requiresHold = !exchange.timeOnly && len(holds) != 0 && holds[0] != nil
	for {
		if err := check(); err != nil {
			return err
		}
		err := s.write(control, frame, false)
		if changed, ok := errors.AsType[*refillCapacityDelta](err); ok {
			// The selected turn has returned without charging/emitting ADMIT.
			// Child frames continue while Hosting performs durable reservation.
			if err := check(); err != nil {
				return err
			}
			if err := holds[0](ctx, changed.additional); err != nil {
				return err
			}
			s.mu.Lock()
			exchange.held += changed.additional
			s.mu.Unlock()
			continue
		}
		if err != nil {
			return errors.Join(err, ctx.Err(), caller.Err())
		}
		break
	}
	// Only a sequenced request has an idempotent response. Re-emit its
	// original bytes once on this live channel; cancellation and the existing
	// absolute expiry continue to fence the request and its physical writer.
	var retry <-chan time.Time
	if exchange.expected.Sequence != 0 {
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		retry = timer.C
	}
	var accepted ardp.Frame
	for accepted.Kind == 0 {
		select {
		case accepted = <-reply:
		case <-retry:
			retry = nil
			s.mu.Lock()
			outstanding := exchange.reply != nil
			if outstanding {
				s.repeatReceipt = exchange.expected
			}
			s.mu.Unlock()
			if outstanding {
				if err := check(); err != nil {
					s.Retire(err)
					return err
				}
				if err := s.write(control, frame, false); err != nil {
					s.Retire(err)
					return err
				}
			}
		case <-ctx.Done():
			s.Retire(ctx.Err())
			return ctx.Err()
		case <-caller.Done():
			s.Retire(caller.Err())
			return caller.Err()
		case <-s.ctx.Done():
			s.Retire(s.ctx.Err())
			s.mu.Lock()
			failure := s.failure
			s.mu.Unlock()
			return errors.Join(s.ctx.Err(), failure)
		}
	}
	err = exchange.checkReceipt(accepted)
	if err == ErrForwardRefused {
		if current := check(); current != nil {
			return errors.Join(err, current)
		}
		if !time.Now().Before(exchange.originalEnd) {
			return errors.Join(err, context.DeadlineExceeded)
		}
		exchange.refusal = errors.Join(err)
		return exchange.refusal
	}
	// The sole reader committed and debited ACCEPT before handoff. Observe
	// current authority once for the caller's completion of that transition.
	if err = errors.Join(err, check()); err != nil || !time.Now().Before(s.end) {
		err = errors.Join(errors.New("route refill acknowledgement refused"), err)
		s.Retire(err)
		return err
	}
	return nil
}

// AcceptParent owns the receiving framing commit and its separately accounted
// ACK. The operation supplies bytes only after genuine verification, capacity
// and durable spend; the framing owner alone changes the usage limit and emits
// the canonical control frame within its immutable physical horizon.
func (s *Session) AcceptParent(ctx context.Context, witness, remaining uint64) error {
	if err := s.replaceRemaining(witness, remaining); err != nil {
		return err
	}
	accepted, err := ardp.AcceptFrame(0, Window)
	if err != nil {
		return err
	}
	return s.WriteParentReceipt(ctx, accepted)
}

// StartPayment bounds a newly prepared holder before its reader starts.
// The caller has already verified ACCEPT and retains the hard operation end.
func (s *Session) StartPayment(first time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started || s.stopped || s.expiry != nil || !first.Before(s.end) || !time.Now().Before(first) {
		return errors.New("invalid initial Forward payment")
	}
	s.paidEnd.Store(&first)
	s.expiry = time.AfterFunc(time.Until(first), s.expireForward)
	return nil
}

// PaidUntil reports the current local payment, never an OPEN extension.
func (s *Session) PaidUntil() time.Time { return s.confirmedForwardEnd() }

func (s *Session) confirmedForwardEnd() time.Time {
	if end := s.paidEnd.Load(); end != nil {
		return *end
	}
	return s.end
}

func (s *Session) expireForward() {
	s.mu.Lock()
	expired := !s.stopped && !time.Now().Before(s.confirmedForwardEnd())
	s.mu.Unlock()
	if expired {
		// Installation requires a live predecessor under the same lock.
		// Once observed expired it can never win a later cutover.
		s.Retire(context.DeadlineExceeded)
	}
}

// InstallForwardTime is called only after a verified successor and its
// provider reserve are committed. Recheck the still-live predecessor after
// deadline I/O. A late callback for the previous timer sees the new expiry.
func (s *Session) InstallForwardTime(prior, next time.Time) error {
	check := func() error {
		if s.paidEnd.Load() == nil || s.stopped || s.ctx.Err() != nil || !s.confirmedForwardEnd().Equal(prior) || !time.Now().Before(prior) || !next.After(prior) {
			return errors.New("cannot advance confirmed time for Forward parent")
		}
		if hard, ok := s.ctx.Deadline(); ok && next.After(hard) {
			return errors.New("requested Forward successor exceeds caller deadline")
		}
		return nil
	}
	s.mu.Lock()
	err := check()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	// A nested role already installed its exact lower lane, preserving any
	// shorter explicit read deadline there. Only a direct Carrier needs I/O.
	if lowerFramingLane(s.conn) == nil {
		if err := s.conn.SetReadDeadline(next); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := check(); err != nil {
		return err
	}
	s.paidEnd.Store(&next)
	s.expiry.Reset(time.Until(next))
	return nil
}

// WriteParentReceipt charges the reply on this original parent's serialized
// writer. Exact replay uses it without installing any allowance again.
func (s *Session) WriteParentReceipt(ctx context.Context, accepted ardp.Frame) error {
	if accepted.Kind != ardp.KindAccept && accepted.Kind != ardp.KindForwardReceipt {
		return errors.New("invalid parent receipt")
	}
	end := s.confirmedForwardEnd()
	return s.write(&Lane{s: s, end: end, writeEnd: end, ctx: ctx}, accepted, false)
}

// AcceptForwardReceipt installs a verified byte effect at its original wire
// position before acknowledging. A time change needs separate live coverage.
func (s *Session) AcceptForwardReceipt(ctx context.Context, witness uint64, receipt ardp.ForwardReceipt) error {
	if !s.confirmedForwardEnd().Equal(receipt.Until) {
		return errors.New("forward receipt exceeds confirmed channel time")
	}
	frame, err := receipt.Frame()
	if err != nil {
		return err
	}
	if receipt.Bytes != 0 {
		if err := s.replaceRemaining(witness, receipt.Bytes); err != nil {
			return err
		}
	}
	return s.WriteParentReceipt(ctx, frame)
}

// replaceRemaining commits a verified refill against the usage witnessed after
// its ADMIT debit. Traffic charged during verification remains charged against
// the replacement reserve; cumulative usage and child credit never reset.
func (s *Session) replaceRemaining(witness, remaining uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.dedicated || !time.Now().Before(s.confirmedForwardEnd()) || remaining == 0 ||
		witness > s.used || s.used > s.limit || witness > math.MaxUint64-remaining || s.used-witness+s.outputHeldLocked() > remaining {
		return errors.New("route replenishment transition unavailable")
	}
	s.limit = witness + remaining
	s.signalPaidOutputLocked()
	return nil
}
