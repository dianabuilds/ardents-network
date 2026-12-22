package connection

import (
	"bytes"
	"errors"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func admitTestStream(t *testing.T, m *endpointMemory, s *Stream) {
	t.Helper()
	var owner AuthenticatedAttachment
	if err := m.reserveInitial(&owner); err != nil {
		t.Fatal(err)
	}
	owner.transferMemoryLocked(s)
	owner.releaseInitialLocked()
}

func TestEndpointReservesBothDirectionsBeforeAdmission(t *testing.T) {
	var memory endpointMemory
	var streams [320]Stream
	for i := range streams {
		streams[i].continuous = true
		admitTestStream(t, &memory, &streams[i])
	}
	var denied AuthenticatedAttachment
	var refusal endpointstream.SetupRefusalError
	if err := memory.reserveInitial(&denied); !errors.As(err, &refusal) || refusal.Outcome().Class != endpointstream.CapacityUnavailable || denied.memory != nil {
		t.Fatal("missing capacity refusal", err)
	}
	if memory.base != 320*9056*1024 || memory.expanded != 0 {
		t.Fatal(memory.base, memory.expanded)
	}
	for i := range streams {
		streams[i].releaseMemoryLocked()
		streams[i].releaseMemoryLocked()
	}
	if memory.base != 0 {
		t.Fatal(memory.base)
	}
	if err := memory.reserveInitial(&denied); err != nil {
		t.Fatal(err)
	}
	denied.self = &denied
	// No physical Service in this fixture. The failed close still returns
	// untransferred capacity exactly once.
	for attempt := range 2 {
		if !errors.Is(denied.Close(), errIntegrity) || memory.base != 0 {
			t.Fatal("wrong failed setup result or claim", attempt, memory.base)
		}
	}
	var plain Stream
	admitTestStream(t, &memory, &plain)
	if memory.base != 1312<<10 {
		t.Fatal(memory.base)
	}
	plain.releaseMemoryLocked()
}

func TestReturnedWindowsRotateOwnersAndWriters(t *testing.T) {
	var memory endpointMemory
	var holder, a, b ReplayBudget
	build := func(budget *ReplayBudget) *Stream {
		s := newDeferredStream(t, true, budget)
		admitTestStream(t, &memory, s)
		close(s.records.readerDone)
		close(s.records.writerDone)
		return s
	}
	var held []*Stream
	for range 4 {
		s := build(&holder)
		sendUnacknowledged(t, s, 6)
		held = append(held, s)
	}
	const size = wire.MaximumContinuousDataBytes
	block := uniformBlock(size)
	writers := []*Stream{build(&a), build(&a), build(&b), build(&b), build(&a)}
	var ready []<-chan struct{}
	for _, s := range writers {
		for range 5 {
			if err := s.writeApplicationLocked(block); err != nil {
				t.Fatal(err)
			}
			_, ticket := beginApplicationRecordWrite(t, s)
			if err := s.transfer.FinishRecordWrite(ticket, nil); err != nil {
				t.Fatal(err)
			}
		}
		wait, grant := s.blockedWriteChange(size)
		if wait == nil || grant == nil {
			t.Fatal("missing wait")
		}
		ready = append(ready, grant)
	}
	writers[3].retire() // queued cancellation
	expect := func(i int) {
		t.Helper()
		for j, ch := range ready {
			if ch == nil {
				continue
			}
			select {
			case <-ch:
				if i != j {
					t.Fatal("unexpected grant", j)
				}
			default:
				if i == j {
					t.Fatal("lost grant", i)
				}
			}
		}
		ready[i] = nil
	}
	held[0].retire()
	expect(0)
	writers[0].retire() // cancellation after grant transfers the same window
	expect(2)
	for i, index := range []int{2, 1, 4} {
		if i != 0 {
			held[i].retire()
			expect(index)
		}
		s := writers[index]
		if err := s.writeApplicationLocked(block); err != nil || !s.replayReserved || memory.expanded != 16<<20 {
			t.Fatal(index, err, memory.expanded)
		}
	}
	for _, s := range append(writers, held...) {
		s.retire()
	}
	if len(memory.owners) != 0 || memory.base != 0 || memory.expanded != 0 || a.windows+b.windows+holder.windows != 0 {
		t.Fatal("pending claims survived join")
	}
}

// Use both original ledgers, with no TLS or Route authority. Occupy the
// windows before opening the new pair. The physical writer completes ten
// records per turn or stops earlier if the base sender needs an ACK.
func TestDuplexWithSlowNeighbors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		split bool
	}{
		{"two shared", 2, false}, {"two independent", 2, true},
		{"four shared", 4, false}, {"four independent", 4, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pools [2]endpointMemory
			var owners [2]ReplayBudget
			var pair [2]*Stream
			var slow []*Stream
			const size = wire.MaximumContinuousDataBytes
			for side := range pair {
				for range tc.count {
					b := &owners[side]
					if tc.split {
						b = &ReplayBudget{}
					}
					s := newDeferredStream(t, true, b)
					admitTestStream(t, &pools[side], s)
					sendUnacknowledged(t, s, 6)
					close(s.records.readerDone)
					close(s.records.writerDone)
					slow = append(slow, s)
				}
				owner := &AuthenticatedAttachment{}
				owner.self = owner
				s := newContinuousTestStream(t, t.Context(), owner, &owners[side])
				admitTestStream(t, &pools[side], s)
				close(s.records.readerDone)
				close(s.records.writerDone)
				pair[side] = s
			}
			var sent, received [2]int
			var queues [2][]wire.Record
			payload := make([]byte, size)
			const blocks = 48
			for turn := 0; received[0]+received[1] < 2*blocks; turn++ {
				if turn > blocks {
					t.Fatal("duplex stalled", received)
				}
				for k, s := range pair {
					for range 10 {
						if sent[k] < blocks {
							for i := range payload {
								payload[i] = byte(k*blocks + sent[k])
							}
							err := s.writeApplicationLocked(payload)
							if err == nil {
								sent[k]++
							} else if !errors.Is(err, transfer.ErrBackpressure) {
								t.Fatal(err)
							}
						}
						r, ticket, err := s.transfer.BeginRecordWrite(size)
						if err != nil {
							t.Fatal(err)
						}
						if ticket == nil {
							break
						}
						queues[k] = append(queues[k], r)
						if err := s.transfer.FinishRecordWrite(ticket, nil); err != nil {
							t.Fatal(err)
						}
					}
				}
				for k, q := range queues {
					dst := pair[1-k]
					for _, r := range q {
						if step := feed(t, dst, r); step.err != nil || step.changed != nil {
							t.Fatal(step)
						}
						if r.Data != nil {
							n, err := dst.readApplicationLocked(payload)
							if err != nil || n != size || bytes.Count(payload, []byte{byte(k*blocks + received[k])}) != size {
								t.Fatal("lost or reordered bytes", k, received[k], err)
							}
							received[k]++
						}
					}
					queues[k] = nil
				}
			}
			for k, s := range pair {
				if pools[k].expanded != min(tc.count+1, 4)*(4<<20) || s.replayReserved != (tc.count == 2) {
					t.Fatal("wrong expansion", k, pools[k].expanded)
				}
				s.retire()
			}
			for _, s := range slow {
				// Replacement uses the original replay ring and retains unread data.
				m := s.memory
				before, extra := m.base, m.expanded
				next, err := s.transfer.PrepareReplacement(2, wire.Continuity{SendEnd: 5 * size, ReceiveNext: 2 * size})
				if err != nil {
					t.Fatal(err)
				}
				next.Commit()
				for i := range 4 {
					r, ticket := beginApplicationRecordWrite(t, s)
					if r.Data.Offset != uint64(2+i)*size || r.Data.AttachmentGeneration != 2 || !bytes.Equal(r.Data.Payload, uniformBlock(size)) {
						t.Fatal("lost replay", i)
					}
					if err := s.transfer.FinishRecordWrite(ticket, nil); err != nil {
						t.Fatal(err)
					}
				}
				for range 5 {
					if n, err := s.readApplicationLocked(payload); err != nil || n != size || !bytes.Equal(payload, uniformBlock(size)) {
						t.Fatal("lost neighbor bytes", err)
					}
				}
				if before != m.base || extra != m.expanded {
					t.Fatal("replacement changed claims")
				}
				s.retire()
				s.retire()
			}
			for k := range pools {
				if pools[k].base != 0 || pools[k].expanded != 0 || len(pools[k].owners) != 0 {
					t.Fatal("claims survived join")
				}
			}
		})
	}
}

// Initial Continuity can enable the peer to send before local Application
// handoff. Cover the larger profile before either authentication flight.
// Only the original Attachment owns this claim until it transfers it.
func (m *endpointMemory) reserveInitial(owner *AuthenticatedAttachment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if initialReserve > baseLimit-m.base {
		return endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.CapacityUnavailable})
	}
	m.base += initialReserve
	owner.memory = m
	return nil
}

func (owner *AuthenticatedAttachment) transferMemoryLocked(s *Stream) {
	m := owner.memory
	owner.memory = nil
	s.memory = m
	s.charge = initialReserve
	if !s.continuous {
		s.charge = transfer.PlainStorage + recordReserve
		m.mu.Lock()
		m.base -= initialReserve - s.charge
		m.mu.Unlock()
	}
}
