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

// Pause the first writer between readiness and the original authority
// handoff. A later writer must not steal the last window. The record actor
// runs on scripted input, without TLS or successful Application authority.
func TestLastReplayWindowAcrossHandoff(t *testing.T) {
	for _, owners := range []string{"shared", "separate"} {
		for _, event := range []string{"expand", "cancel", "ACK before commit", "ACK while queued"} {
			t.Run(owners+"/"+event, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { testLastReplayWindow(t, owners == "separate", event) })
			})
		}
	}
}

func testLastReplayWindow(t *testing.T, split bool, event string) {
	var memory endpointMemory
	var a, b ReplayBudget
	other := &a
	if split {
		other = &b
	}
	build := func(owner *ReplayBudget) *Stream {
		s := newDeferredStream(t, true, owner)
		admitTestStream(t, &memory, s)
		close(s.records.writerDone)
		return s
	}
	var held []*Stream
	for range 3 {
		s := build(other)
		close(s.records.readerDone)
		sendUnacknowledged(t, s, 6)
		held = append(held, s)
	}
	const size = wire.MaximumContinuousDataBytes
	first, later := build(&a), build(other)
	for _, s := range []*Stream{first, later} {
		fillApplicationSendQueue(t, s)
		for range 2 {
			_, ticket := beginApplicationRecordWrite(t, s)
			if err := s.transfer.FinishRecordWrite(ticket, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	reader, idle := first, later
	if event == "ACK while queued" {
		reader, idle = later, first
	}
	close(idle.records.readerDone)
	f := startRecordReader(t, reader)
	block := uniformBlock(size)
	f.offer(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Offset: 5 * size, Payload: block}})
	if f.consumed() != 1 || reader.transfer.ReceiveDeferred() != size {
		t.Fatal("missing deferred data")
	}
	for range 2 {
		if wait, grant := first.blockedWriteChange(size); wait != nil || grant != nil {
			t.Fatal("first writer queued behind itself")
		}
	}
	wait, grant := later.blockedWriteChange(size)
	if wait == nil || grant == nil {
		t.Fatal("later writer could take the last window during handoff")
	}
	if memory.expanded != 16<<20 || first.replayReserved || first.transfer.ReplayOffsets().SendEnd != 5*size {
		t.Fatal("readiness must reserve capacity without expanding or accepting bytes")
	}
	write := func(s *Stream, expanded bool) {
		t.Helper()
		if wait, grant := s.blockedWriteChange(size); wait != nil || grant != nil {
			t.Fatal("writer still blocked after grant or sufficient ACK")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := s.writeApplicationLocked(block); err != nil || s.replayReserved != expanded || s.transfer.ReplayOffsets().SendEnd != 6*size {
			t.Fatal("wrong delivery", err, s.replayReserved)
		}
	}
	switch event {
	case "expand":
		write(first, true)
		select {
		case <-grant:
			t.Fatal("live expansion returned")
		default:
		}
	case "cancel":
		first.Stop()
		if first.transfer.ReplayOffsets().SendEnd != 5*size {
			t.Fatal("canceled writer accepted data")
		}
	case "ACK before commit", "ACK while queued":
		ack := func(offset uint64) {
			f.offer(wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1, Offset: offset}})
			synctest.Wait()
			if reader.transfer.ReplayOffsets().SendBase != offset || reader.transfer.ReceiveDeferred() != size {
				t.Fatal("ACK did not pass deferred data", offset)
			}
		}
		ack(1)
		if reader.request == nil {
			t.Fatal("partial ACK discarded the request")
		}
		select {
		case <-grant:
			t.Fatal("partial ACK returned the window")
		default:
		}
		ack(2 * size)
		if reader.request != nil {
			t.Fatal("ACK left an unnecessary claim")
		}
		if reader == later {
			select {
			case <-wait:
			default:
				t.Fatal("ACK did not wake blocked writer")
			}
			write(later, false)
			write(first, true)
		} else {
			write(first, false)
		}
	}
	f.locked(func() { f.records.retiring = true; reader.notifyLocked(recordReadReady) })
	f.end()
	if event == "expand" {
		// The physical actors still own the expanded ring until joined.
		first.retire()
	}
	if event != "ACK while queued" {
		select {
		case <-grant:
		default:
			t.Fatal("window did not pass to the queued writer")
		}
		write(later, true)
	}
	first.retire()
	later.retire()
	for _, s := range held {
		s.retire()
	}
	if memory.base != 0 || memory.expanded != 0 || len(memory.owners) != 0 || a.windows != 0 || b.windows != 0 {
		t.Fatal("leaked claims")
	}
}
