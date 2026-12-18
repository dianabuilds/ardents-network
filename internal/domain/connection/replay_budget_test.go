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

// Five records fit the unread queue. Six more cross the 256 KiB
// base replay boundary before the cumulative ACK.
func queueReplayACK(t *testing.T, memory *endpointMemory, budget *ReplayBudget) recordReaderFixture {
	t.Helper()
	stream, _, cancel := newApplicationWaitStream(t, wire.RolePublisher)
	t.Cleanup(func() { cancel(context.Canceled) })
	stream.releaseMemoryLocked()
	admitTestStream(t, memory, stream)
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

func checkReplayACK(t *testing.T, f recordReaderFixture, done <-chan applicationIOResult) {
	t.Helper()
	const size = wire.MaximumContinuousDataBytes
	if got := f.consumed(); got != 12 || f.stream.transfer.ReplayOffsets().SendBase != 2*size {
		t.Fatal("ACK did not pass the deferred data", got, f.stream.transfer.ReplayOffsets())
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

func TestReaderReachesACKWithoutAnyReturnedWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var memory endpointMemory
		var budget ReplayBudget
		first := queueReplayACK(t, &memory, &budget)
		second := queueReplayACK(t, &memory, &budget)
		for range 2 {
			neighbor := newDeferredStream(t, true, &budget)
			admitTestStream(t, &memory, neighbor)
			sendUnacknowledged(t, neighbor, 6)
			close(neighbor.records.readerDone)
			close(neighbor.records.writerDone)
			defer neighbor.retire()
		}
		write := func(f recordReaderFixture) <-chan applicationIOResult {
			return runApplicationIO(func() (int, error) { return f.stream.Write(uniformBlock(wire.MaximumContinuousDataBytes)) })
		}
		a, b := write(first), write(second)
		if first.consumed() != 12 || second.consumed() != 12 || budget.windows != 4 || memory.expanded != 16<<20 {
			t.Fatal("both ACKs must pass before any return")
		}
		checkReplayACK(t, first, a)
		checkReplayACK(t, second, b)
		if budget.windows != 2 {
			t.Fatal("wrong joined window count", budget.windows)
		}
	})
}

func TestDeferredReaderRechecksDemandAndGeneration(t *testing.T) {
	for _, event := range []string{"demand ended", "canceled", "retiring", "stale generation"} {
		t.Run(event, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var memory endpointMemory
				var budget ReplayBudget
				f := queueReplayACK(t, &memory, &budget)
				stream := f.stream
				f.locked(func() {
					stream.writeAwaitsACK = true
					stream.notifyLocked(recordReadReady)
					switch event {
					case "demand ended":
						stream.writeAwaitsACK = false
					case "canceled":
						stream.cancel()
					case "retiring":
						f.records.retiring = true
					case "stale generation":
						f.records.generation++
					}
				})
				if f.consumed() != 6 || stream.transfer.ReplayOffsets().SendBase != 0 || f.recordsWait() != (event == "demand ended") {
					t.Fatal("obsolete reader changed replay or lifetime")
				}
				if event == "stale generation" && !errors.Is(f.records.readerResult, errIntegrity) {
					t.Fatal(f.records.readerResult)
				}
				if event == "canceled" && !errors.Is(f.records.readerResult, context.Canceled) {
					t.Fatal(f.records.readerResult)
				}
				close(f.records.writerDone)
				stream.retire()
				if memory.base != 0 || memory.expanded != 0 || budget.windows != 0 {
					t.Fatal("memory leak")
				}
			})
		})
	}
}
