//go:build connection_limits

package connection

import (
	"context"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// This boundary takes authenticated records from one Attachment. It has
// no codec or transport. The caller retains the original authority fences.
// Copies of a handle still share the same retirement and actor fences.
type limitedStream struct{ *limitedState }

type limitedState struct {
	mu                          sync.Mutex
	role                        wire.Role
	flow                        *transfer.LimitedFlow
	send, receive               limitedWindow
	changed                     chan struct{}
	reader                      *recordRead
	writer                      *transfer.LimitedWrite
	reading, writing, selecting bool
	detached, stopped           bool
	episode                     *transfer.RecoveryEpisode
	proposal                    *transfer.RecoveryTicket
}

func (s *limitedState) signal() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *limitedState) live(generation uint64) bool {
	return !s.detached && !s.stopped && generation == s.flow.Generation()
}

// Watch progress and allocator handoff without polling or parking the
// record reader. Recheck authority and cancellation under mu on every wake.
func (s *limitedState) wait(ctx context.Context, grant <-chan struct{}) {
	changed := s.changed
	s.mu.Unlock()
	select {
	case <-changed:
	case <-grant:
	case <-ctx.Done():
	}
	s.mu.Lock()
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
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if s.detached || s.stopped {
			return 0, transfer.ErrIntegrity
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
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.detached || s.stopped {
			return transfer.ErrIntegrity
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
	if s.detached || s.stopped || s.writing {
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
	if !s.live(generation) || s.reader != nil {
		return nil, transfer.ErrIntegrity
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
		s.detach()
		return physicalErr
	}
	if !s.live(t.generation) {
		return transfer.ErrIntegrity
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
		if before.Progress != after.Progress {
			s.episode.Progress(time.Now())
		}
		s.signal()
	}
	return nil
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
		if !s.live(generation) {
			return nil, transfer.ErrIntegrity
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
	before := s.flow.Progress()
	err := s.flow.Finish(w, physicalErr)
	if err != nil {
		s.detach()
		return err
	}
	if !s.detached && before != s.flow.Progress() {
		s.episode.Progress(time.Now())
	}
	s.signal()
	return nil
}
