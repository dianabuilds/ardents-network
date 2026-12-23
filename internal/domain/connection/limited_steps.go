package connection

import (
	"context"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
)

// limitedPark names every wakeup source for one parked limited operation.
// The channels are captured under the ledger lock; a later signal closes or
// grants them, so a wakeup between the failed step and the wait is retained.
type limitedPark struct {
	changed  <-chan struct{}
	grant    <-chan struct{}
	deadline time.Time
}

func (s *limitedState) blockedWait(wake *limitedWake, grant <-chan struct{}) limitedPark {
	var deadline time.Time
	if s.episode != nil {
		deadline = s.episode.Deadline()
	}
	return limitedPark{changed: wake.subscribe(), grant: grant, deadline: deadline}
}

// parkLimited parks an Application call or record actor outside every original
// authority barrier. It owns no ring span while parked.
func parkLimited(ctx context.Context, wait limitedPark) {
	var timer *time.Timer
	var expired <-chan time.Time
	if !wait.deadline.IsZero() {
		timer = time.NewTimer(time.Until(wait.deadline))
		expired = timer.C
	}
	select {
	case <-wait.changed:
	case <-wait.grant:
	case <-expired:
	case <-ctx.Done():
	}
	if timer != nil {
		timer.Stop()
	}
}

// waitReadyLocked checks Application access without blocking. The caller holds s.mu.
func (s *limitedState) waitReadyLocked(ctx context.Context) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	if err := s.recoveryError(); err != nil {
		return false, err
	}
	return !s.detached && !s.flow.AwaitingConfirmation(), nil
}

// closeStep attempts to fix the local final offset under the ledger lock. A
// recovery gap parks the Application close until the replacement is confirmed,
// the caller cancels or the stream stops, mirroring readStep and writeStep.
func (s *limitedState) closeStep(ctx context.Context) (done bool, wait limitedPark, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ready, err := s.waitReadyLocked(ctx)
	if err != nil {
		return false, limitedPark{}, err
	}
	if !ready {
		return false, s.blockedWait(&s.writeReady, nil), nil
	}
	if s.writing {
		return false, limitedPark{}, transfer.ErrIntegrity
	}
	if err := s.flow.CloseInput(); err != nil {
		return false, limitedPark{}, err
	}
	s.outputReady.notify()
	return true, limitedPark{}, nil
}

// readStep attempts one Application read under the ledger lock. When blocked
// it returns a wakeup and no error; the caller waits outside the handoff fence.
func (s *limitedState) readStep(ctx context.Context, dst []byte) (int, limitedPark, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil || s.reading {
		return 0, limitedPark{}, transfer.ErrIntegrity
	}
	ready, err := s.waitReadyLocked(ctx)
	if err != nil {
		return 0, limitedPark{}, err
	}
	if !ready {
		return 0, s.blockedWait(&s.readReady, nil), nil
	}
	s.reading = true
	defer func() { s.reading = false }()
	n, err := s.readLocked(dst)
	if n != 0 || err != nil || len(dst) == 0 {
		return n, limitedPark{}, err
	}
	return 0, s.blockedWait(&s.readReady, s.receiveGrowthWakeLocked()), nil
}

// receiveGrowthWakeLocked finishes an already granted expansion or returns
// the grant queue channel a parked read must also observe. The caller holds s.mu.
func (s *limitedState) receiveGrowthWakeLocked() <-chan struct{} {
	if s.receive.request == nil || s.receive.used {
		return nil
	}
	if !s.flow.CanGrowReceive() {
		s.receive.release()
		return nil
	}
	if wake := s.receive.wait(); wake != nil {
		return wake
	}
	if s.flow.GrowReceive() {
		s.receive.used = true
		s.outputReady.notify()
	} else {
		s.receive.release()
	}
	return nil
}

// writeStep commits up to one chunk under the ledger lock. A partial
// admission returns both the accepted count and a wait for the suffix.
func (s *limitedState) writeStep(ctx context.Context, body []byte) (n int, wait limitedPark, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil || s.writing {
		return 0, limitedPark{}, transfer.ErrIntegrity
	}
	ready, err := s.waitReadyLocked(ctx)
	if err != nil {
		return 0, limitedPark{}, err
	}
	if !ready {
		return 0, s.blockedWait(&s.writeReady, nil), nil
	}
	s.writing = true
	defer func() { s.writing = false }()
	for {
		err := s.flow.Write(body)
		if err == nil {
			// A racing ACK may have admitted this chunk on the base.
			// Do not tie up a grant across the rest of a large Write.
			if !s.send.used {
				s.send.release()
			}
			s.outputReady.notify()
			return len(body), limitedPark{}, nil
		}
		if err != transfer.ErrBackpressure {
			return 0, limitedPark{}, err
		}
		var grant <-chan struct{}
		if s.flow.CanGrowSend(len(body)) {
			grant = s.send.wait()
			if grant == nil {
				if ctx != nil {
					if cerr := ctx.Err(); cerr != nil {
						return 0, limitedPark{}, cerr
					}
				}
				if !s.flow.GrowSend(len(body)) {
					return 0, limitedPark{}, transfer.ErrIntegrity
				}
				s.send.used = true
				continue
			}
			// CanGrowSend verified the entire chunk, including its bound
			// and unsent space. Only replay is short. Keep the same queue
			// position while the writer exposes the available prefix.
			n = s.flow.ReplaySpace()
			if n > 0 {
				if err := s.flow.Write(body[:n]); err != nil {
					return 0, limitedPark{}, err
				}
				s.outputReady.notify()
			}
		}
		return n, s.blockedWait(&s.writeReady, grant), nil
	}
}

// admitStep attempts one writer selection under the ledger lock. The physical
// write happens outside; Finish completes the retained ticket.
func (s *limitedState) admitStep(ctx context.Context, generation uint64) (*transfer.LimitedWrite, limitedPark, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writer != nil || s.selecting {
		return nil, limitedPark{}, transfer.ErrIntegrity
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, limitedPark{}, err
		}
	}
	if err := s.recordError(generation); err != nil {
		return nil, limitedPark{}, err
	}
	s.selecting = true
	defer func() { s.selecting = false }()
	var grant <-chan struct{}
	if s.receive.request != nil && !s.receive.used {
		grant = s.receiveGrowthWakeLocked()
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, limitedPark{}, err
		}
	}
	w, err := s.flow.Admit()
	if err != nil {
		return nil, limitedPark{}, err
	}
	if w != nil {
		s.writer = w
		return w, limitedPark{}, nil
	}
	return nil, s.blockedWait(&s.outputReady, grant), nil
}

// abandonSendWindow returns an unused expansion request after the Application
// write ends. A used expansion stays charged until Stream retirement.
func (s *limitedState) abandonSendWindow() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow != nil && !s.send.used {
		s.send.release()
	}
}

// abandonRecord clears one read ticket when its final commit could not run
// after retirement sealed the stream.
func (s *limitedState) abandonRecord(t *recordRead) {
	if t == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reader == t {
		s.reader = nil
	}
}

// abandonWrite clears one writer ticket when its final commit could not run
// after retirement sealed the stream.
func (s *limitedState) abandonWrite(w *transfer.LimitedWrite, writeErr error) {
	if w == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writer == w && s.flow != nil {
		s.writer = nil
		// A physical success does not authorize progress after the final
		// commit was denied. Even a missing refusal must discard the loan.
		if writeErr == nil {
			writeErr = context.Canceled
		}
		_ = s.flow.Finish(w, writeErr)
	}
}

// releaseRecord clears a read ticket whose physical stream ended cleanly.
func (s *limitedState) releaseRecord(t *recordRead) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t == nil || s.reader != t {
		return transfer.ErrIntegrity
	}
	s.reader = nil
	return nil
}

// seal latches the first stream-level cause and wakes every parked operation.
// It performs no physical work and leaves buffer release to Retire.
func (s *limitedState) seal(cause error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil {
		return
	}
	if cause == nil {
		cause = context.Canceled
	}
	s.stop(cause)
}

func (s *limitedState) deliveryComplete() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow != nil && s.flow.DeliveryComplete()
}

func (s *limitedState) terminalComplete() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow != nil && s.flow.TerminalComplete()
}

func (s *limitedState) peerConfirmedTerminal() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow != nil && s.flow.PeerConfirmedTerminal()
}

func (s *limitedState) inputClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow == nil || s.flow.InputClosed()
}
