//go:build connection_limits

package connection

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// This ledger boundary takes authenticated records from one Attachment and
// retains the caller's original authority fences. Under this build tag
// limited_codec.go and limited_actor.go supply the isolated v4 codec and
// bounded record actors; the serving A Stream remains separate. Copies of a
// handle still share the same retirement and actor fences.
type limitedStream struct{ *limitedState }

type limitedState struct {
	mu                          sync.Mutex
	role                        wire.Role
	continuous                  bool
	flow                        *transfer.LimitedFlow
	send, receive               limitedWindow
	changed                     chan struct{}
	reader                      *recordRead
	writer                      *transfer.LimitedWrite
	reading, writing, selecting bool
	detached                    bool
	stopErr                     error
	episode                     *transfer.RecoveryEpisode
	proposal                    *transfer.RecoveryTicket
	loss                        error
}

func (s *limitedState) signal() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// A stale actor never observes the next Attachment. On this Attachment
// all participants see the same expiry, whichever timer woke first.
func (s *limitedState) recordError(generation uint64) error {
	if s.flow == nil || generation != s.flow.Generation() {
		return transfer.ErrIntegrity
	}
	if err := s.recoveryError(); errors.Is(err, transfer.ErrRecoveryExhausted) {
		return err
	}
	if s.detached || s.stopErr != nil {
		return transfer.ErrIntegrity
	}
	return nil
}

// Watch progress and allocator handoff without polling or parking the
// record reader. Recheck authority and cancellation under mu on every wake.
func (s *limitedState) wait(ctx context.Context, grant <-chan struct{}) {
	changed := s.changed
	var expired <-chan time.Time
	if deadline := s.episode.Deadline(); !deadline.IsZero() {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		expired = timer.C
	}
	s.mu.Unlock()
	select {
	case <-changed:
	case <-expired:
	case <-grant:
	case <-ctx.Done():
	}
	s.mu.Lock()
}

// No ring reference crosses wait. During recovery only the original
// deadline, caller cancellation or a stream transition can resume us.
func (s *limitedState) awaitApplication(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.recoveryError(); err != nil {
			return err
		}
		if !s.detached && s.episode.Deadline().IsZero() {
			return nil
		}
		s.wait(ctx, nil)
	}
}

func (s *limitedState) Read(ctx context.Context, dst []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reading {
		return 0, transfer.ErrIntegrity
	}
	s.reading = true
	defer func() { s.reading = false }()
	for {
		if err := s.awaitApplication(ctx); err != nil {
			return 0, err
		}
		full := s.flow.ReceiveFull()
		n, err := s.flow.Read(dst)
		if n > 0 {
			if full || s.receive.request != nil && !s.receive.used {
				s.growReceive()
			}
			s.signal()
		}
		if n != 0 || err != nil || len(dst) == 0 {
			return n, err
		}
		s.wait(ctx, nil)
	}
}

func (s *limitedState) growReceive() <-chan struct{} {
	if !s.flow.CanGrowReceive() {
		s.receive.release()
		return nil
	}
	if wake := s.receive.wait(); wake != nil {
		return wake
	}
	if s.flow.GrowReceive() {
		s.receive.used = true
	} else {
		s.receive.release()
	}
	return nil
}

func (s *limitedState) Write(ctx context.Context, body []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writing {
		return transfer.ErrIntegrity
	}
	s.writing = true
	defer func() {
		s.writing = false
		if !s.send.used {
			s.send.release()
		}
	}()
	for {
		if err := s.awaitApplication(ctx); err != nil {
			return err
		}
		err := s.flow.Write(body)
		if err == nil {
			s.signal()
			return nil
		}
		if err != transfer.ErrBackpressure {
			return err
		}
		var grant <-chan struct{}
		if s.flow.CanGrowSend(len(body)) {
			grant = s.send.wait()
			if grant == nil {
				if err := ctx.Err(); err != nil {
					return err
				}
				if !s.flow.GrowSend(len(body)) {
					return transfer.ErrIntegrity
				}
				s.send.used = true
				continue
			}
		}
		s.wait(ctx, grant)
	}
}

func (s *limitedState) CloseInput() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.recoveryError(); err != nil {
		return err
	}
	if s.detached || s.writing {
		return transfer.ErrIntegrity
	}
	if err := s.flow.CloseInput(); err != nil {
		return err
	}
	s.signal()
	return nil
}

// A read ticket pins the record scratch even when the ring is full.
type recordRead struct{ generation uint64 }

func (s *limitedState) BeginRecord(generation uint64) (*recordRead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reader != nil {
		return nil, transfer.ErrIntegrity
	}
	if err := s.recordError(generation); err != nil {
		return nil, err
	}
	s.reader = &recordRead{generation}
	return s.reader, nil
}

// EndRecord borrows the decoded payload only for the duration of this
// call. Truncated input never reaches either ledger.
func (s *limitedState) EndRecord(t *recordRead, r transfer.LimitedRecord, physicalErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t == nil || s.reader != t {
		return transfer.ErrIntegrity
	}
	s.reader = nil
	if physicalErr != nil {
		if s.loss == nil {
			s.loss = physicalErr
		}
		if err := s.detach(); err != nil {
			return errors.Join(physicalErr, err)
		}
		return physicalErr
	}
	if err := s.recordError(t.generation); err != nil {
		return err
	}
	before := s.flow.Progress()
	if err := s.flow.Accept(r); err != nil {
		return err
	}
	if r.Terminal != nil && !s.receive.used {
		s.receive.release()
	}
	if after := s.flow.Progress(); before != after {
		// Installation alone must not renew the original progress anchor.
		if after.AdvancedFrom(before) {
			s.episode.Progress(time.Now())
		}
		s.signal()
	}
	return nil
}

// FailRecord retires one read ticket after a complete logical contradiction.
// It is distinct from a physical read failure, which permits recovery.
func (s *limitedState) FailRecord(t *recordRead, cause error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t == nil || s.reader != t {
		return transfer.ErrIntegrity
	}
	s.reader = nil
	if s.flow == nil {
		return transfer.ErrIntegrity
	}
	return s.stop(errors.Join(transfer.ErrIntegrity, cause))
}

// Fail latches a complete logical failure after a ticket has returned.
func (s *limitedState) Fail(cause error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil {
		return transfer.ErrIntegrity
	}
	if cause == nil {
		cause = transfer.ErrIntegrity
	}
	return s.stop(cause)
}

// Admit borrows a single physical write until Finish. A local read alone
// or a later expansion can wake this writer without reverse DATA.
func (s *limitedState) Admit(ctx context.Context, generation uint64) (*transfer.LimitedWrite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writer != nil || s.selecting {
		return nil, transfer.ErrIntegrity
	}
	s.selecting = true
	defer func() { s.selecting = false }()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := s.recordError(generation); err != nil {
			return nil, err
		}
		var grant <-chan struct{}
		if s.receive.request != nil && !s.receive.used {
			grant = s.growReceive()
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		w, err := s.flow.Admit()
		if err != nil {
			return nil, err
		}
		if w != nil {
			s.writer = w
			return w, nil
		}
		s.wait(ctx, grant)
	}
}

func (s *limitedState) Finish(w *transfer.LimitedWrite, physicalErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w == nil || s.writer != w {
		return transfer.ErrIntegrity
	}
	s.writer = nil
	if physicalErr != nil && s.loss == nil {
		s.loss = physicalErr
	}
	// A late physical success must return its ticket and clear the
	// snapshot without advancing a cursor or completing a control.
	if physicalErr == nil && (s.recoveryExpired() || errors.Is(s.stopErr, transfer.ErrRecoveryExhausted)) {
		return s.flow.Finish(w, s.stop(transfer.ErrRecoveryExhausted))
	}
	before := s.flow.Progress()
	err := s.flow.Finish(w, physicalErr)
	if err != nil {
		if cause := s.detach(); cause != nil {
			return errors.Join(err, cause)
		}
		return err
	}
	if !s.detached && before != s.flow.Progress() {
		s.episode.Progress(time.Now())
	}
	s.signal()
	return nil
}
