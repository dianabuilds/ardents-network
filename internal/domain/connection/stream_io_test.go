package connection

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
)

func TestApplicationReadObservesOriginalOwnerWhenReady(t *testing.T) {
	callerFailure := errors.New("original Reader caller ended")
	for _, test := range []struct {
		name   string
		record wire.Record
		want   error
	}{
		{"data", wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Payload: []byte("ready")}}, errIntegrity},
		{"terminal", wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 1}}, errIntegrity},
		{"cancellation", wire.Record{}, callerFailure},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stream, observed, cancel := newApplicationWaitStream(t, wire.RoleInitiator)
				defer cancel(context.Canceled)
				destination := []byte{0x5a}
				done := runApplicationIO(func() (int, error) { return stream.Read(destination) })
				assertApplicationWaiting(t, done, observed)

				stream.mu.Lock()
				stream.signalLocked()
				stream.mu.Unlock()
				assertApplicationWaiting(t, done, observed)

				if test.record.Data != nil || test.record.Terminal != nil {
					stream.mu.Lock()
					err := stream.acceptRecordLocked(test.record)
					stream.mu.Unlock()
					if err != nil {
						t.Fatal("receive record", err)
					}
				} else {
					cancel(callerFailure)
				}
				if err := applicationRefusal(t, done); !errors.Is(err, test.want) || observed.checks.Load() == 0 || destination[0] != 0x5a {
					t.Fatal("read continuation escaped the original owner or changed caller bytes", err, observed.checks.Load(), destination)
				}
			})
		})
	}
}

func TestApplicationWriteWaitsForUnsentCapacityBeforeObserving(t *testing.T) {
	for _, closeStream := range []bool{false, true} {
		name := "physical completion"
		if closeStream {
			name = "close"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stream, observed, cancel := newApplicationWaitStream(t, wire.RolePublisher)
				defer cancel(context.Canceled)
				block := fillApplicationSendQueue(t, stream)
				record, ticket := beginApplicationRecordWrite(t, stream)
				done := runApplicationIO(func() (int, error) { return stream.Write(block) })
				assertApplicationWaiting(t, done, observed)
				if unsent, replay := stream.transfer.SendSpace(); unsent != 16<<10 || replay != 16<<10 || stream.replayBudget.windows != 0 {
					t.Fatal("held physical write changed capacity or reserved replay", unsent, replay, stream.replayBudget.windows)
				}

				if closeStream {
					close(stream.records.readerDone)
					close(stream.records.writerDone)
					go stream.watchLifetime()
					if err := stream.Close(); !errors.Is(err, context.Canceled) {
						t.Fatal("close lost the original cancellation", err)
					}
					if err := applicationRefusal(t, done); !errors.Is(err, context.Canceled) {
						t.Fatal("close did not unblock the application writer", err)
					}
					return
				}
				stream.mu.Lock()
				finished, err := stream.finishRecordWriteLocked(stream.records, ticket, record, nil)
				stream.mu.Unlock()
				if finished || err != nil {
					t.Fatal("complete held physical write", finished, err)
				}
				if err := applicationRefusal(t, done); !errors.Is(err, errIntegrity) || observed.checks.Load() == 0 {
					t.Fatal("new unsent space did not reach the original owner", err, observed.checks.Load())
				}
				if offsets := stream.transfer.ReplayOffsets(); offsets.SendEnd != 5*uint64(len(block)) || stream.replayBudget.windows != 0 {
					t.Fatal("refused handoff changed bytes or reserved replay", offsets, stream.replayBudget.windows)
				}
			})
		})
	}
}

func TestApplicationWriteWithOnlyReplayBackpressureReachesOriginalOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stream, observed, cancel := newApplicationWaitStream(t, wire.RolePublisher)
		defer cancel(context.Canceled)
		block := fillApplicationSendQueue(t, stream)
		for range 5 {
			_, ticket := beginApplicationRecordWrite(t, stream)
			if err := stream.transfer.FinishRecordWrite(ticket, nil); err != nil {
				t.Fatal("complete physical write without acknowledgement", err)
			}
		}
		if unsent, replay := stream.transfer.SendSpace(); unsent != 256<<10 || replay != 16<<10 {
			t.Fatal("expected only unacknowledged replay to limit the next block", unsent, replay)
		}
		done := runApplicationIO(func() (int, error) { return stream.Write(block) })
		if err := applicationRefusal(t, done); !errors.Is(err, errIntegrity) || observed.checks.Load() == 0 {
			t.Fatal("expandable replay did not reach the original owner", err, observed.checks.Load())
		}
		if offsets := stream.transfer.ReplayOffsets(); offsets.SendEnd != 5*uint64(len(block)) || stream.replayBudget.windows != 0 {
			t.Fatal("refused handoff changed bytes or reserved replay", offsets, stream.replayBudget.windows)
		}
	})
}

// The fixture observes entry into the original logical owner and refuses there.
// It holds no Route or Instance authority and cannot admit Application bytes.
type observedApplicationOwner struct {
	context.Context
	checks atomic.Int32
}

func (owner *observedApplicationOwner) Err() error {
	owner.checks.Add(1)
	return owner.Context.Err()
}

func newApplicationWaitStream(t *testing.T, role wire.Role) (*Stream, *observedApplicationOwner, context.CancelCauseFunc) {
	t.Helper()
	logical, cancelLogical := context.WithCancelCause(t.Context())
	observed := &observedApplicationOwner{Context: logical}
	owner := &AuthenticatedAttachment{
		role: role, operation: &executionruntime.Operation{}, logicalContext: observed,
		cancelLogical: func() { cancelLogical(context.Canceled) },
	}
	owner.self = owner
	stream := newContinuousTestStream(t, logical, owner, &ReplayBudget{})
	admitTestStream(t, &endpointMemory{}, stream)
	return stream, observed, cancelLogical
}

func fillApplicationSendQueue(t *testing.T, stream *Stream) []byte {
	t.Helper()
	block := make([]byte, wire.MaximumContinuousDataBytes)
	for range 5 {
		if err := stream.transfer.Write(block); err != nil {
			t.Fatal("seed accepted bytes", err)
		}
	}
	return block
}

type applicationIOResult struct {
	n   int
	err error
}

func runApplicationIO(run func() (int, error)) <-chan applicationIOResult {
	done := make(chan applicationIOResult, 1)
	go func() {
		n, err := run()
		done <- applicationIOResult{n, err}
	}()
	return done
}

func assertApplicationWaiting(t *testing.T, done <-chan applicationIOResult, observed *observedApplicationOwner) {
	t.Helper()
	synctest.Wait()
	select {
	case result := <-done:
		t.Fatal("local queue wait returned early", result)
	default:
	}
	if checks := observed.checks.Load(); checks != 0 {
		t.Fatal("local queue wait observed the original owner", checks)
	}
}

func applicationRefusal(t *testing.T, done <-chan applicationIOResult) error {
	t.Helper()
	synctest.Wait()
	select {
	case result := <-done:
		if result.n != 0 || result.err == nil {
			t.Fatal("application operation bypassed the refusing owner", result)
		}
		return result.err
	default:
		t.Fatal("readiness or retirement left the application operation blocked")
		return nil
	}
}

func TestApplicationWriteWakesOnJoinedNeighborReplayWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		waiting, observed, cancel := newApplicationWaitStream(t, wire.RolePublisher)
		defer cancel(context.Canceled)
		budget := waiting.replayBudget
		neighbors := make([]*Stream, replayWindowsPerOwner)
		for i := range neighbors {
			owner := &AuthenticatedAttachment{}
			owner.self = owner
			neighbor := newContinuousTestStream(t, t.Context(), owner, budget)
			admitTestStream(t, waiting.memory, neighbor)
			neighbor.settled = true
			block := fillApplicationSendQueue(t, neighbor)
			_, ticket := beginApplicationRecordWrite(t, neighbor)
			if err := neighbor.transfer.FinishRecordWrite(ticket, nil); err != nil {
				t.Fatal(err)
			}
			if err := neighbor.writeApplicationLocked(block); err != nil || !neighbor.replayReserved {
				t.Fatal("neighbor failed to acquire its replay reservation", err)
			}
			close(neighbor.records.readerDone)
			neighbors[i] = neighbor
		}
		defer func() {
			for _, neighbor := range neighbors[1:] {
				close(neighbor.records.writerDone)
				neighbor.retire()
			}
		}()
		block := fillApplicationSendQueue(t, waiting)
		_, ticket := beginApplicationRecordWrite(t, waiting)
		if err := waiting.transfer.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
		unsent, replay := waiting.transfer.SendSpace()
		if unsent < uint64(len(block)) || replay >= uint64(len(block)) {
			t.Fatal("expected replay-only backpressure", unsent, replay)
		}
		done := runApplicationIO(func() (int, error) { return waiting.Write(block) })
		go neighbors[0].retire()
		assertApplicationWaiting(t, done, observed)
		close(neighbors[0].records.writerDone)
		<-neighbors[0].joined
		if err := applicationRefusal(t, done); !errors.Is(err, errIntegrity) || observed.checks.Load() == 0 {
			t.Fatal("returned window did not reach the original owner", err)
		}
		if waiting.replayReserved || budget.windows != replayWindowsPerOwner-1 || waiting.transfer.ReplayOffsets().SendEnd != 5*uint64(len(block)) {
			t.Fatal("refused handoff reserved a window or accepted bytes")
		}
	})
}
