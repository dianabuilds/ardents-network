package channel

import (
	"context"
	"errors"
	"net"
	"os"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func decodeChildOpen(body []byte) (ardp.Open, error) {
	if len(body) == 50 {
		envelope, err := ardp.DecodeNodeOpen(body)
		return envelope.Recipient, err
	}
	return ardp.DecodeOpen(body)
}

// Open claims one child and emits its exact OPEN before giving it to the caller.
func (s *Session) Open(ctx, caller context.Context, body []byte) (*Lane, error) {
	if ctx == nil || caller == nil || len(body) != 49 && len(body) != 50 {
		return nil, errors.New("route OPEN shape invalid")
	}
	if err := validateChildOpenShape(s.nodeCarrier, body); err != nil {
		return nil, err
	}
	opened, err := decodeChildOpen(body)
	if err != nil {
		return nil, err
	}
	if !time.Now().Before(opened.Deadline) {
		return nil, errors.New("route OPEN facts invalid")
	}
	// Allocation and complete OPEN emission share one bounded operation. The
	// peer enforces monotonically increasing IDs, so a later allocation must
	// not enter physical scheduling ahead of an earlier caller.
	openEnd := MinDeadline(MinDeadline(opened.Deadline, s.end), time.Now().Add(10*time.Second))
	if err := s.waitOpening(ctx, caller, openEnd); err != nil {
		return nil, err
	}
	defer func() { <-s.opening }()
	if err := s.openingCurrent(ctx, caller, openEnd); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.stopped || s.finishingRole || s.next == 0 {
		s.mu.Unlock()
		return nil, errors.New("route child capacity unavailable")
	}
	id := s.next
	l, err := s.newChildLocked(id, body)
	if err != nil {
		s.mu.Unlock()
		return nil, errors.New("route child capacity unavailable")
	}
	s.next += 2
	// Cancellation of the physical child may lose the original deadline reason.
	// Retain the actual caller so retirement cannot resurrect expired output.
	l.caller = caller
	l.openEnd = openEnd
	s.mu.Unlock()
	return s.emitOpen(ctx, caller, l, body, opened.Deadline)
}

func (s *Session) waitOpening(ctx, caller context.Context, openEnd time.Time) error {
	timer := time.NewTimer(time.Until(openEnd))
	defer timer.Stop()
	select {
	case s.opening <- struct{}{}:
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	case <-caller.Done():
		return caller.Err()
	case <-timer.C:
		return os.ErrDeadlineExceeded
	}
	return nil
}

func (s *Session) openingCurrent(ctx, caller context.Context, openEnd time.Time) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := caller.Err(); err != nil {
		return err
	}
	if !time.Now().Before(openEnd) {
		return os.ErrDeadlineExceeded
	}
	return nil
}

func (s *Session) emitOpen(ctx, caller context.Context, l *Lane, body []byte, end time.Time) (*Lane, error) {
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(interrupted); _ = l.Close() })
	defer func() {
		if !stop() {
			<-interrupted
		}
	}()
	if err := l.Bound(end); err != nil {
		_ = l.Close()
		l.FinishDiscardInput()
		return nil, err
	}
	l.writeMu.Lock()
	err := s.write(l, ardp.Frame{Kind: ardp.KindOpen, Lane: l.id, Body: body}, false)
	l.writeMu.Unlock()
	if err == nil {
		err = s.announceForwardingCredit(l)
	}
	if err != nil {
		_ = l.Close()
		l.FinishDiscardInput()
		return nil, errors.Join(ctx.Err(), caller.Err(), err)
	}
	if err := errors.Join(ctx.Err(), caller.Err()); err != nil {
		closeErr := l.Close()
		l.FinishDiscardInput()
		return nil, errors.Join(err, closeErr)
	}
	return l, nil
}

// PrepareJoined reserves and installs the sole lane before an accepted
// RESULT can be emitted. Its owner starts reading only after the actual paired
// result barrier, or closes this preparation on any refusal.
func PrepareJoined(ctx context.Context, conn net.Conn, end time.Time, remaining uint64, check func() error, queues *Budget) (*Session, *Lane, error) {
	if ctx == nil || conn == nil || queues == nil || !time.Now().Before(end) || remaining < ardp.HeaderSize+1 {
		return nil, nil, errors.New("route joined framing bounds invalid")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !queues.child() {
		return nil, nil, errors.New("route joined lane capacity unavailable")
	}
	s := Prepare(ctx, conn, end, remaining, check, false, queues, Handlers{})
	s.dedicated = true
	l := s.newLaneLocked(1)
	s.next, s.last = 3, 1
	return s, l, nil
}

// PrepareJoined keeps the shared physical-principal budget inside its
// session owner. The JOIN caller supplies its exact connection and bounds;
// preparing a lane reserves its bounded slot but starts no reader and grants
// no Network or Admission authority.
func (s *Session) PrepareJoined(ctx context.Context, conn net.Conn, end time.Time, remaining uint64, check func() error) (*Session, *Lane, error) {
	return PrepareJoined(ctx, conn, end, remaining, check, s.queues)
}
