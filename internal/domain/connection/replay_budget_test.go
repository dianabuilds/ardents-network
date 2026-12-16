package connection

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// Finish physical writes without peer ACKs. An already expanded sender
// cannot take a returned window instead of waiting for its reader's ACK.
func sendUnacknowledged(t *testing.T, stream *Stream, blocks int) {
	t.Helper()
	block := uniformBlock(wire.MaximumContinuousDataBytes)
	for range blocks {
		if err := stream.writeApplicationLocked(block); err != nil {
			t.Fatal(err)
		}
		_, ticket := beginApplicationRecordWrite(t, stream)
		if err := stream.transfer.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
	}
	if !stream.replayReserved {
		t.Fatal("sender did not expand")
	}
}

func replayNeighbor(t *testing.T, budget *ReplayBudget) *Stream {
	t.Helper()
	neighbor := newDeferredStream(t, true, budget)
	sendUnacknowledged(t, neighbor, 6)
	close(neighbor.records.readerDone)
	close(neighbor.records.writerDone)
	return neighbor
}

// Five records fit the unread queue. Six more fill the base read-ahead
// allowance, leaving the cumulative ACK as the very next record.
func queueReplayACK(t *testing.T, budget *ReplayBudget) recordReaderFixture {
	t.Helper()
	stream, _, cancel := newApplicationWaitStream(t, wire.RolePublisher)
	t.Cleanup(func() { cancel(context.Canceled) })
	stream.replayBudget = budget
	const size = wire.MaximumContinuousDataBytes
	sendUnacknowledged(t, stream, (4<<20)/size)
	f := startRecordReader(t, stream)
	for i := range 11 {
		f.offer(wire.Record{Data: &wire.Data{AttachmentGeneration: initialAttachmentGeneration,
			Offset: uint64(i * size), Payload: bytes.Repeat([]byte{byte(i)}, size)}})
	}
	f.offer(wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: initialAttachmentGeneration, Offset: 2 * size}})
	if got := f.consumed(); got != 6 {
		t.Fatal("read past deferred data without ACK demand", got)
	}
	return f
}

func waitForReplayACK(t *testing.T, f recordReaderFixture) <-chan applicationIOResult {
	t.Helper()
	done := runApplicationIO(func() (int, error) { return f.stream.Write(uniformBlock(wire.MaximumContinuousDataBytes)) })
	if got := f.consumed(); got != 11 || !awaitsACKs(f.stream) || f.stream.readAheadReserved {
		t.Fatal("expected a blocked writer and the ACK still on the wire", got)
	}
	return done
}

func checkReplayACK(t *testing.T, f recordReaderFixture, done <-chan applicationIOResult) {
	t.Helper()
	const size = wire.MaximumContinuousDataBytes
	if got := f.consumed(); got != 12 || !f.stream.readAheadReserved || f.stream.transfer.ReplayOffsets().SendBase != 2*size {
		t.Fatal("returned window did not release the ACK", got, f.stream.transfer.ReplayOffsets())
	}
	// The fixture refuses at the original owner. Only ACK processing and
	// the writer's return to that check are under test.
	if err := applicationRefusal(t, done); !errors.Is(err, errIntegrity) {
		t.Fatal("writer missed the original owner", err)
	}
	f.locked(func() {
		body := make([]byte, size)
		for i := range 11 {
			if n, err := f.stream.readApplicationLocked(body); n != size || err != nil || !bytes.Equal(body, bytes.Repeat([]byte{byte(i)}, size)) {
				t.Fatal("incorrect data after ACK", i, n, err)
			}
		}
	})
	f.end()
	close(f.records.writerDone)
	f.stream.retire()
}

func TestReaderResumesACKsOnReplayWindowReturn(t *testing.T) {
	for _, order := range []string{"free_before", "free_after"} {
		t.Run(order, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var budget ReplayBudget
				defer replayNeighbor(t, &budget).retire()
				defer replayNeighbor(t, &budget).retire()
				neighbor := replayNeighbor(t, &budget)
				f := queueReplayACK(t, &budget)
				var done <-chan applicationIOResult
				if order == "free_after" {
					done = waitForReplayACK(t, f)
				}
				neighbor.retire()
				if order == "free_before" {
					if got := f.consumed(); got != 6 || budget.windows != 3 {
						t.Fatal("return without demand changed the reader", got, budget.windows)
					}
					done = runApplicationIO(func() (int, error) { return f.stream.Write(uniformBlock(wire.MaximumContinuousDataBytes)) })
				}
				checkReplayACK(t, f, done)
				if budget.windows != 2 {
					t.Fatal("retirement did not return both reservations", budget.windows)
				}
			})
		})
	}
}

func TestReplayWindowReturnAdmitsOneWaitingReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var budget ReplayBudget
		neighbor, last := replayNeighbor(t, &budget), replayNeighbor(t, &budget)
		first, second := queueReplayACK(t, &budget), queueReplayACK(t, &budget)
		a, b := waitForReplayACK(t, first), waitForReplayACK(t, second)
		neighbor.retire()
		synctest.Wait()
		if second.stream.readAheadReserved {
			first, second, a, b = second, first, b, a
		}
		if budget.windows != 4 || first.consumed() != 12 || second.consumed() != 11 || !awaitsACKs(second.stream) {
			t.Fatal("one slot must release exactly one ACK", budget.windows, first.consumed(), second.consumed())
		}
		checkReplayACK(t, first, a)
		checkReplayACK(t, second, b)
		last.retire()
		if budget.windows != 0 {
			t.Fatal("unexpected remaining reservations", budget.windows)
		}
	})
}

func TestReplayWindowWaitRechecksReaderState(t *testing.T) {
	for _, event := range []string{"demand ended", "canceled", "retiring", "stale generation"} {
		t.Run(event, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var budget ReplayBudget
				for range 3 {
					budget.reserve()
				}
				f := queueReplayACK(t, &budget)
				stream := f.stream
				if wait, _ := stream.blockedWriteChange(wire.MaximumContinuousDataBytes); wait == nil || f.consumed() != 11 {
					t.Fatal("expected a reader waiting for a replay window")
				}
				switch event {
				case "demand ended":
					stream.acknowledgementDemandEnded()
				case "canceled":
					stream.cancel()
					synctest.Wait()
					if f.recordsWait() || !errors.Is(f.records.readerResult, context.Canceled) {
						t.Fatal("reader did not exit on cancellation alone")
					}
				case "retiring":
					f.locked(func() { f.records.retiring = true })
				case "stale generation":
					f.locked(func() { f.records.generation++ })
				}
				budget.release()
				if got := f.consumed(); got != 11 || budget.windows != 3 || stream.transfer.ReplayOffsets().SendBase != 0 {
					t.Fatal("obsolete demand consumed the ACK or a window", got, budget.windows)
				}
				if f.recordsWait() != (event == "demand ended") {
					t.Fatal("wrong reader lifetime after wakeup")
				}
				if event == "stale generation" && !errors.Is(f.records.readerResult, errIntegrity) {
					t.Fatal("stale reader lost its refusal", f.records.readerResult)
				}
				close(f.records.writerDone)
				stream.retire()
				if budget.windows != 2 {
					t.Fatal("sender leaked its window", budget.windows)
				}
			})
		})
	}
}
