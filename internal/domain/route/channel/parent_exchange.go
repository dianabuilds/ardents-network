package channel

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// parentExchange is the one in-flight lane-zero exchange. Its fields belong
// to the session lock; the control lane borrows this same state rather than
// keeping another accounting witness or capacity counter.
type parentExchange struct {
	traffic   *TrafficRefill
	caller    context.Context
	reply     chan ardp.Frame
	charged   bool
	increment uint64
}

// CarriesAbove reports whether a live parent already holds more than
// the requested balance. Pending output is still covered until charged.
func (s *Session) CarriesAbove(amount uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.stopped && !s.finishingRole && s.used < s.limit && s.limit-s.used > amount
}

// ExchangeParent keeps one requested control exchange on the original parent. Its
// sole reader delivers ACCEPT; presentation cannot start a second reader.
func (s *Session) ExchangeParent(ctx, caller context.Context, end time.Time, increment uint64, prepare func(context.Context) (ardp.Frame, error), holds ...func(context.Context, uint64) (func(bool) error, error)) (result error) {
	if ctx == nil || caller == nil || prepare == nil || increment == 0 {
		return errors.New("route replenishment composition unavailable")
	}
	s.mu.Lock()
	if s.stopped || (s.dedicated && s.joinReceiveLane == nil) || s.exchange != nil || s.parentControl != nil || end != s.end ||
		s.used >= s.limit || s.limit-s.used > increment || s.limit > math.MaxUint64-increment ||
		s.availableLocked() <= ardp.HeaderSize+355 {
		s.mu.Unlock()
		return errors.New("route replenishment parent unavailable")
	}
	traffic, _ := caller.(*TrafficRefill)
	exchange := &parentExchange{increment: increment, traffic: traffic}
	s.exchange = exchange
	s.mu.Unlock()
	var finish func(bool) error
	defer func() {
		// The writer has returned and cancellation has joined. Detach the
		// sole reader before deciding whether the addition was ever exposed.
		s.mu.Lock()
		charged := exchange.charged
		s.exchange = nil
		s.mu.Unlock()
		if finish != nil {
			if err := finish(charged); err != nil {
				s.Retire(err)
				result = errors.Join(result, err)
			}
		}
	}()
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
	// Presentation can block on durable stock. Reobserve authority before
	// publishing the exchange to the reader and arming its cancellation.
	if err := check(); err != nil {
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
	// One immutable increment. No physical writer is held during storage,
	// and intervening traffic cannot increase the price of a refill.
	if len(holds) != 0 && holds[0] != nil {
		if err := check(); err != nil {
			return err
		}
		finish, err = holds[0](ctx, increment)
		if err != nil {
			return err
		}
	}
	if err := check(); err != nil {
		return err
	}
	if err := s.write(control, frame, false); err != nil {
		return errors.Join(err, ctx.Err(), caller.Err())
	}
	// Once token bytes were emitted, lost acknowledgement cannot be retried on
	// this parent: retire uncertainty and preserve irreversible presentation.
	var accepted ardp.Frame
	select {
	case accepted = <-reply:
	case <-ctx.Done():
		s.Retire(ctx.Err())
		return ctx.Err()
	case <-caller.Done():
		s.Retire(caller.Err())
		return caller.Err()
	case <-s.ctx.Done():
		// The physical deadline can fire before the reader seals the parent.
		// Retire the unacknowledged ADMIT before releasing this exchange.
		s.Retire(s.ctx.Err())
		s.mu.Lock()
		failure := s.failure
		s.mu.Unlock()
		return errors.Join(s.ctx.Err(), failure)
	}
	status, credit, err := ardp.DecodeAcceptFrame(accepted)
	// The sole reader committed and debited ACCEPT before handoff. Observe
	// current authority once for the caller's completion of that transition.
	if err = errors.Join(err, check()); err != nil || status != 0 || credit != Window || !time.Now().Before(s.end) {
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
	if err := s.installBalance(witness, remaining); err != nil {
		return err
	}
	control := &Lane{s: s, end: s.end, writeEnd: s.end, ctx: ctx}
	accepted, err := ardp.AcceptFrame(0, Window)
	if err != nil {
		return err
	}
	return s.write(control, accepted, false)
}

// installBalance commits a verified refill against the usage witnessed after
// its ADMIT debit. Traffic charged during verification remains charged against
// the combined balance; cumulative usage and child credit never reset.
func (s *Session) installBalance(witness, remaining uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.dedicated || !time.Now().Before(s.end) || remaining == 0 ||
		witness > s.used || s.used > s.limit || witness >= s.limit || remaining <= s.limit-witness ||
		witness > math.MaxUint64-remaining || s.outputHeldLocked() > s.limit-s.used {
		return errors.New("route replenishment transition unavailable")
	}
	s.limit = witness + remaining
	s.signalPaidOutputLocked()
	return nil
}
