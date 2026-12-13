package connection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/recordio"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// feed runs one decoded record through the record reader's own locked decision.
func feed(t *testing.T, stream *Stream, record wire.Record) readStep {
	t.Helper()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	step := stream.readRecordLocked(record)
	if step.finished || step.retire {
		t.Fatal("an ordinary record ended the reader", step)
	}
	return step
}

// decide is the reader's decision after a wakeup behind deferred bytes.
func decide(stream *Stream) readStep {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.readBehindLocked()
}

func awaitsACKs(stream *Stream) bool {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.writeAwaitsACK
}

// The production codec and both production ledgers exchange records between
// a slow reader that also sends in the reverse direction and a fast peer that
// reads everything. The slow reader's unread queue is full and its reverse
// replay window is exhausted, so the peer's cumulative ACKs wait on the wire
// behind one more Data record. The fixture drives the reader's own record
// decision; it grants no Route, TLS or Application authority.
func TestReaderAccountsAcknowledgementsBehindDeferredData(t *testing.T) {
	const blockSize = wire.MaximumContinuousDataBytes
	for _, tc := range []struct {
		name     string
		capacity int
	}{{"base replay", 256 << 10}, {"expanded replay", 4 << 20}} {
		t.Run(tc.name, func(t *testing.T) {
			newStream := func(budget *ReplayBudget) *Stream {
				state, err := transfer.NewContinuous(1, 16<<20, 16<<20)
				if err != nil {
					t.Fatal(err)
				}
				stream := &Stream{transfer: state, ctx: t.Context(), continuous: true, replayBudget: budget}
				stream.self = stream
				return stream
			}
			var fastBudget, slowBudget ReplayBudget
			if tc.capacity == 256<<10 {
				// The owner's four windows are reserved: the slow sender keeps
				// its base replay window.
				for range replayWindowsPerOwner {
					slowBudget.reserve()
				}
			}
			slow, fast := newStream(&slowBudget), newStream(&fastBudget)
			enqueue := func(stream *Stream, body []byte, canGrow bool) {
				t.Helper()
				err := stream.transfer.Write(body)
				if errors.Is(err, transfer.ErrBackpressure) && canGrow && stream.transfer.ExpandSendReplay(len(body)) {
					err = stream.transfer.Write(body)
				}
				if err != nil {
					t.Fatal("enqueue", err)
				}
			}
			emit := func(stream *Stream, out *bytes.Buffer) wire.Record {
				t.Helper()
				record, ticket, err := stream.transfer.BeginRecordWrite(blockSize)
				if err != nil || ticket == nil {
					t.Fatal("begin", err, ticket)
				}
				if err := wire.WriteContinuousRecord(out, record); err != nil {
					t.Fatal("encode", err)
				}
				if err := stream.transfer.FinishRecordWrite(ticket, nil); err != nil {
					t.Fatal("finish", err)
				}
				return record
			}
			decode := func(input *recordio.StreamReader) wire.Record {
				t.Helper()
				record, _, err := input.ReadRecord()
				if err != nil {
					t.Fatal("decode", err)
				}
				return wire.Record{Data: record.Data, Acknowledgement: record.Acknowledgement, Terminal: record.Terminal}
			}
			buffer := make([]byte, blockSize)
			drain := func(stream *Stream, size int) []byte {
				t.Helper()
				n, err := stream.transfer.Read(buffer[:size])
				if n != size || err != nil {
					t.Fatal("drain", n, err, "wanted", size)
				}
				return buffer[:n]
			}

			var inbound, outbound bytes.Buffer
			slowInput := recordio.NewContinuousStreamReader(&inbound)
			fastInput := recordio.NewContinuousStreamReader(&outbound)
			defer slowInput.Discard()
			defer fastInput.Discard()
			inboundExpected, inboundActual := sha256.New(), sha256.New()
			outboundExpected, outboundActual := sha256.New(), sha256.New()

			for n := range 6 {
				block := bytes.Repeat([]byte{byte(n + 1)}, blockSize)
				inboundExpected.Write(block)
				enqueue(fast, block, true)
				if record := emit(fast, &inbound); record.Data == nil {
					t.Fatal("expected inbound Data")
				}
			}
			for range 5 {
				if step := feed(t, slow, decode(slowInput)); step.err != nil || step.changed != nil {
					t.Fatal("ordinary inbound Data did not let the reader decode on", step.err)
				}
			}
			if step := feed(t, slow, decode(slowInput)); step.err != nil || step.changed == nil || slow.transfer.ReceiveDeferred() != blockSize {
				t.Fatal("without acknowledgement demand the reader decoded past the deferred Data record", step.err)
			}

			blocks := tc.capacity / blockSize
			acks := 0 // ACK records the peer queued behind the deferred Data record.
			offerAndConsume := func(n int, canGrow bool) {
				t.Helper()
				block := bytes.Repeat([]byte{byte(n*7 + 31)}, blockSize)
				outboundExpected.Write(block)
				enqueue(slow, block, canGrow)
				for {
					written := emit(slow, &outbound)
					if err := fast.transfer.AcceptRecord(decode(fastInput)); err != nil {
						t.Fatal("fast peer accept", err)
					}
					if written.Data != nil {
						break
					}
				}
				outboundActual.Write(drain(fast, blockSize))
				if fast.transfer.RecordWritePending() {
					if record := emit(fast, &inbound); record.Acknowledgement == nil {
						t.Fatal("expected the peer's cumulative ACK behind the deferred Data record")
					}
					acks++
				}
			}
			for n := range blocks {
				offerAndConsume(n, tc.capacity > 256<<10)
			}
			if !bytes.Equal(outboundExpected.Sum(nil), outboundActual.Sum(nil)) {
				t.Fatal("peer drained incorrect reverse bytes")
			}
			wait, window := slow.blockedWriteChange(blockSize)
			unsent, replay := slow.transfer.SendSpace()
			before := slow.transfer.ReplayOffsets()
			if wait == nil || unsent != 256<<10 || replay != 16<<10 ||
				before.SendBase != 0 || before.SendEnd != uint64(blocks*blockSize) || acks == 0 {
				t.Fatalf("expected a replay-only stall: unsent=%d replay=%d offsets=%+v waiting_ack_records=%d",
					unsent, replay, before, acks)
			}

			// The reverse Write waits. The reader wakes and decodes behind its
			// deferred record without any local Application read.
			if step := decide(slow); step.changed != nil {
				t.Fatal("the reverse write awaits acknowledgements, but the reader still holds behind the deferred Data record")
			}
			for n := range acks {
				received := decode(slowInput)
				step := feed(t, slow, received)
				if received.Acknowledgement == nil {
					t.Fatal("unexpected inbound record behind the deferred Data record")
				}
				if n+1 < acks && step.changed != nil {
					t.Fatal("the reader stopped before the peer's last acknowledgement")
				}
			}
			select {
			case <-wait:
			default:
				t.Fatal("acknowledgements the peer had already sent did not release the reverse write")
			}
			select {
			case <-window:
				t.Fatal("a full owner budget returned a replay window")
			default:
			}
			acknowledged, replay := slow.transfer.SendSpace()
			if acknowledged == 0 || replay < blockSize || slow.transfer.ReceiveDeferred() != blockSize {
				t.Fatalf("reverse replay space=%d, deferred=%d", replay, slow.transfer.ReceiveDeferred())
			}

			waiting := acks

			// The reverse Write returned: its demand ends and the reader holds again.
			slow.acknowledgementDemandEnded()
			acks = 0
			offerAndConsume(blocks, false)
			if !bytes.Equal(outboundExpected.Sum(nil), outboundActual.Sum(nil)) || acks != 1 {
				t.Fatal("reverse direction did not resume after the acknowledgements")
			}
			received := decode(slowInput)
			if step := feed(t, slow, received); received.Acknowledgement == nil || step.changed == nil {
				t.Fatal("an acknowledgement was delayed, or the reader kept decoding without demand")
			}

			// The local Application reads later and receives every byte in order.
			for remaining := 6 * blockSize; remaining != 0; {
				size := min(remaining, blockSize)
				inboundActual.Write(drain(slow, size))
				remaining -= size
			}
			if n, err := slow.transfer.Read(buffer[:1]); n != 0 || err != nil {
				t.Fatal("deferred bytes were repeated", n, err)
			}
			if !bytes.Equal(inboundExpected.Sum(nil), inboundActual.Sum(nil)) {
				t.Fatal("local reader drained incorrect inbound bytes")
			}
			t.Logf("reverse direction sent %d bytes; %d ACK records waited behind one deferred Data record and were accounted without a local Application read; reverse replay free=%d of %d; SHA-256 both directions OK",
				blocks*blockSize, waiting, replay, tc.capacity)
		})
	}
}

// Without acknowledgement demand the reader leaves the next record on its
// Attachment. A write blocked only by unsent capacity asks for nothing; one
// blocked by an exhausted replay window wakes the waiting reader, and the
// demand ends with that write.
func TestDeferredBytesHoldTheReaderUntilAWriteAwaitsACKs(t *testing.T) {
	const blockSize = wire.MaximumContinuousDataBytes
	stream := newDeferredStream(t, true, &ReplayBudget{})
	state := stream.transfer
	head := wire.Data{AttachmentGeneration: initialAttachmentGeneration, Offset: 5 * blockSize, Payload: bytes.Repeat([]byte{6}, blockSize)}
	if step := feed(t, stream, wire.Record{Data: &head}); step.err != nil || step.changed == nil {
		t.Fatal("full unread queue did not hold the reader", step.err)
	}
	stream.mu.Lock()
	held := stream.changeLocked(recordReadReady)
	stream.mu.Unlock()

	// send accepts one reverse block per call and completes its physical write.
	send := func(blocks int) {
		t.Helper()
		for range blocks {
			stream.mu.Lock()
			err := stream.writeApplicationLocked(uniformBlock(blockSize))
			stream.mu.Unlock()
			if err != nil {
				t.Fatal("enqueue reverse bytes", err)
			}
			_, ticket, err := state.BeginRecordWrite(blockSize)
			if err != nil || ticket == nil {
				t.Fatal("begin physical Data write", err)
			}
			if err := state.FinishRecordWrite(ticket, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	send(6) // Unacknowledged bytes exhaust the base replay window; the sixth block expands it.
	acknowledged := wire.Acknowledgement{AttachmentGeneration: initialAttachmentGeneration, Offset: 6 * blockSize}
	if step := feed(t, stream, wire.Record{Acknowledgement: &acknowledged}); step.err != nil {
		t.Fatal("acknowledgement behind deferred bytes was refused", step.err)
	}
	// An expanded sender with acknowledged bytes drains a full unsent queue
	// through physical writes alone.
	for range 5 {
		if err := state.Write(uniformBlock(blockSize)); err != nil {
			t.Fatal("fill the unsent queue", err)
		}
	}
	if unsent, replay := state.SendSpace(); unsent >= blockSize || replay < blockSize {
		t.Fatal("fixture did not reach an unsent-only block", unsent, replay)
	}
	if wait, _ := stream.blockedWriteChange(blockSize); wait == nil {
		t.Fatal("expected the unsent queue to block the write")
	}
	select {
	case <-held:
		t.Fatal("unsent capacity asked for acknowledgements")
	default:
	}
	if step := decide(stream); step.changed == nil || awaitsACKs(stream) {
		t.Fatal("a write waiting for unsent capacity released the reader")
	}

	// No further acknowledgement arrives: the expanded replay window fills.
	for range 5 {
		_, ticket, err := state.BeginRecordWrite(blockSize)
		if err != nil || ticket == nil {
			t.Fatal("begin physical Data write", err)
		}
		if err := state.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
	}
	for unsent, replay := state.SendSpace(); replay >= blockSize; unsent, replay = state.SendSpace() {
		if unsent < blockSize {
			t.Fatal("fixture lost its expanded replay window", unsent, replay)
		}
		send(1)
	}
	if wait, _ := stream.blockedWriteChange(blockSize); wait == nil {
		t.Fatal("expected the exhausted replay window to block the write")
	}
	select {
	case <-held:
	default:
		t.Fatal("acknowledgement demand did not wake the waiting reader")
	}
	if step := decide(stream); step.changed != nil || !awaitsACKs(stream) {
		t.Fatal("acknowledgement demand did not release the reader")
	}

	stream.acknowledgementDemandEnded()
	if step := decide(stream); step.changed == nil || awaitsACKs(stream) {
		t.Fatal("the ended write left its acknowledgement demand behind")
	}
}

// Demand never exceeds one peer replay window plus the record being decoded:
// the peer cannot have more unacknowledged bytes in flight. One expanded
// window belongs to the same owner budget as an expanded sender.
func TestReaderBoundsDeferredBytesToOnePeerReplayWindow(t *testing.T) {
	const blockSize = wire.MaximumContinuousDataBytes
	for _, tc := range []struct {
		name       string
		continuous bool
		held       int // Windows the owner budget lent to other streams.
		reserved   int // Windows the read-ahead may take.
		limit      int
		max        int
	}{
		{"continuous with a free owner window", true, 0, 1, 4 << 20, 86 * blockSize},
		{"continuous with an exhausted owner budget", true, replayWindowsPerOwner, 0, 256 << 10, 6 * blockSize},
		{"plain byte stream", false, 0, 0, 256 << 10, 17 * wire.MaximumDataBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var budget *ReplayBudget
			if tc.continuous {
				budget = &ReplayBudget{}
				for range tc.held {
					budget.reserve()
				}
			}
			stream := newDeferredStream(t, tc.continuous, budget)
			record := blockSize
			if !tc.continuous {
				record = wire.MaximumDataBytes
			}
			stream.mu.Lock()
			stream.writeAwaitsACK = true
			fed := 0
			for {
				value := wire.Data{AttachmentGeneration: initialAttachmentGeneration,
					Offset: stream.transfer.ReplayOffsets().ReceiveNext + uint64(stream.transfer.ReceiveDeferred()), Payload: uniformBlock(record)}
				step := stream.readRecordLocked(wire.Record{Data: &value})
				if step.err != nil {
					t.Fatal("ordinary Data refused", step.err)
				}
				fed++
				if step.changed != nil {
					break
				}
			}
			stream.mu.Unlock()
			if got := stream.transfer.ReceiveDeferred(); got != tc.max || got > tc.limit+record {
				t.Fatalf("reader deferred %d bytes in %d records, want at most one %d-byte window plus one record", got, fed, tc.limit)
			}
			if budget != nil && budget.windows != tc.held+tc.reserved {
				t.Fatal("read-ahead reserved the wrong number of owner windows", budget.windows)
			}

			// Cross the window boundary by one byte while still holding
			// deferred data. Each read must let the reader reconsider demand.
			// The first read also admits bytes into any space left by
			// the whole records that initially filled the queue.
			free := (256 << 10) % record
			for i, size := range []int{tc.max - tc.limit - free - 1, 1} {
				wait := decide(stream).changed
				stream.mu.Lock()
				n, err := stream.readApplicationLocked(make([]byte, size))
				stream.mu.Unlock()
				if n != size || err != nil {
					t.Fatal("partial read", n, err)
				}
				select {
				case <-wait:
				default:
					t.Fatal("partial read lost the ACK waiter's wakeup")
				}
				if held := decide(stream).changed != nil; held != (i == 0) || stream.transfer.ReceiveDeferred() != tc.limit+1-i {
					t.Fatal("wrong read-ahead decision at boundary", stream.transfer.ReceiveDeferred())
				}
			}

			close(stream.records.readerDone)
			close(stream.records.writerDone)
			stream.retire()
			if budget != nil && budget.windows != tc.held {
				t.Fatal("retirement did not return the read-ahead window", budget.windows)
			}
		})
	}
}

// Contradictions behind a deferred record refuse exactly as they did at the
// head of the queue. The peer's Terminal is final for its direction at once;
// only the EOF of the bytes before it waits for their delivery.
func TestPeerTerminalStaysFinalBehindDeferredBytes(t *testing.T) {
	const blockSize = wire.MaximumContinuousDataBytes
	stream := newDeferredStream(t, true, nil)
	state := stream.transfer
	head := wire.Data{AttachmentGeneration: initialAttachmentGeneration, Offset: 5 * blockSize, Payload: bytes.Repeat([]byte{6}, blockSize)}
	if step := feed(t, stream, wire.Record{Data: &head}); step.err != nil || step.changed == nil {
		t.Fatal("full unread queue did not defer the Data record", step.err)
	}
	closed := uint64(6 * blockSize)
	for name, record := range map[string]wire.Record{
		"Terminal beyond its deferred range": {Terminal: &wire.Terminal{AttachmentGeneration: initialAttachmentGeneration, Offset: closed + 1}},
		"Terminal of another generation":     {Terminal: &wire.Terminal{AttachmentGeneration: initialAttachmentGeneration + 1, Offset: closed}},
		"Data gap behind deferred bytes":     {Data: &wire.Data{AttachmentGeneration: initialAttachmentGeneration, Offset: closed + 1, Payload: uniformBlock(1)}},
	} {
		if step := feed(t, stream, record); !errors.Is(step.err, errIntegrity) {
			t.Fatal("contradiction behind deferred bytes accepted", name, step.err)
		}
	}
	if step := feed(t, stream, wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: initialAttachmentGeneration, Offset: closed}}); step.err != nil || step.changed == nil {
		t.Fatal("peer Terminal behind deferred bytes was refused or released the reader", step.err)
	}
	after := wire.Data{AttachmentGeneration: initialAttachmentGeneration, Offset: closed, Payload: uniformBlock(1)}
	if step := feed(t, stream, wire.Record{Data: &after}); !errors.Is(step.err, errIntegrity) {
		t.Fatal("fresh Data accepted after the peer's Terminal", step.err)
	}
	if state.ReceiveDeferred() != blockSize || state.DeliveryComplete() || !state.ReadReady() {
		t.Fatal("peer Terminal completed or hid undelivered bytes")
	}
	record, ticket, err := state.BeginRecordWrite(blockSize)
	if err != nil || ticket == nil || record.Acknowledgement == nil || !record.Acknowledgement.Terminal || record.Acknowledgement.Offset != closed {
		t.Fatal("peer Terminal did not make its receipt due", err)
	}
	if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}

	body := make([]byte, blockSize)
	var got []byte
	for {
		n, err := state.Read(body)
		got = append(got, body[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil || n == 0 {
			t.Fatal("deferred bytes stalled behind consumption", n, err)
		}
	}
	if len(got) != 6*blockSize || !bytes.Equal(got[5*blockSize:], head.Payload) || state.ReceiveDeferred() != 0 {
		t.Fatal("deferred bytes were lost or reordered before EOF", len(got))
	}
}

// A clean truncation decoded behind deferred bytes cannot retire: settlement
// requires their delivery, so the peer's confirmation keeps the reader
// waiting. The original tail rule retires after the Application read them.
func TestCleanTailBehindDeferredBytesWaitsForTheirDelivery(t *testing.T) {
	const blockSize = wire.MaximumContinuousDataBytes
	stream := newDeferredStream(t, true, nil)
	state := stream.transfer
	if err := state.Write(bytes.Repeat([]byte{2}, blockSize)); err != nil {
		t.Fatal(err)
	}
	if _, ticket, err := state.BeginRecordWrite(blockSize); err != nil || ticket == nil {
		t.Fatal("begin local Data write", err)
	} else if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	if err := state.CloseInput(); err != nil {
		t.Fatal(err)
	}
	generation, local := initialAttachmentGeneration, uint64(blockSize)
	head := wire.Data{AttachmentGeneration: generation, Offset: 5 * blockSize, Payload: bytes.Repeat([]byte{6}, blockSize)}
	if step := feed(t, stream, wire.Record{Data: &head}); step.err != nil || step.changed == nil {
		t.Fatal("full unread queue did not defer the Data record", step.err)
	}
	peerTerminal := wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: generation, Offset: 6 * blockSize}}
	if step := feed(t, stream, peerTerminal); step.err != nil || step.changed == nil {
		t.Fatal("peer Terminal behind deferred bytes was refused or released the reader", step.err)
	}
	finishTerminalRecord(t, state, false, false)
	finishTerminalRecord(t, state, true, false)
	for _, acknowledgement := range []wire.Acknowledgement{
		{AttachmentGeneration: generation, Offset: local},
		{AttachmentGeneration: generation, Offset: local, Terminal: true},
		{AttachmentGeneration: generation, Offset: 6 * blockSize, Terminal: true, TerminalConfirmation: true},
	} {
		if step := feed(t, stream, wire.Record{Acknowledgement: &acknowledgement}); step.err != nil || step.changed == nil {
			t.Fatal("peer control behind deferred bytes was refused or released the reader", step.err)
		}
	}
	finishTerminalRecord(t, state, true, true)
	if !state.PeerConfirmedTerminal() || state.DeliveryComplete() || state.ReceiveDeferred() != blockSize {
		t.Fatal("fixture did not reach a confirmed Terminal above undelivered bytes")
	}
	stream.mu.Lock()
	tail := stream.readTailLocked(stream.records, io.EOF, 0, nil)
	stream.mu.Unlock()
	if tail.err != nil || tail.finished || tail.retire || tail.changed == nil || stream.recovery != nil {
		t.Fatal("clean tail behind deferred bytes did not wait for delivery", tail.err)
	}

	body := make([]byte, blockSize)
	for remaining := 6 * blockSize; remaining != 0; {
		n, err := stream.readApplicationLocked(body[:min(remaining, blockSize)])
		if n == 0 || err != nil {
			t.Fatal("deferred bytes stalled behind consumption", n, err)
		}
		remaining -= n
	}
	eofWait := stream.changeLocked(recordReadReady)
	if n, err := stream.readApplicationLocked(body); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatal("EOF did not follow the delivered bytes", n, err)
	}
	select {
	case <-eofWait:
	default:
		t.Fatal("EOF did not wake the tail reader")
	}
	stream.mu.Lock()
	stream.settled = true
	tail = stream.readTailLocked(stream.records, io.EOF, 0, nil)
	stream.mu.Unlock()
	if !tail.finished || !tail.retire || tail.err != nil || tail.changed != nil {
		t.Fatal("delivered bytes did not restore the original tail retirement", tail.err)
	}
}

// newDeferredStream fills a stream's unread queue, acknowledges what it
// accepted and leaves the record writers joined. The fixture grants no
// Operation, Route or transport.
func newDeferredStream(t *testing.T, continuous bool, budget *ReplayBudget) *Stream {
	t.Helper()
	state, err := transfer.New(initialAttachmentGeneration, 16<<20, 16<<20)
	if continuous {
		state, err = transfer.NewContinuous(initialAttachmentGeneration, 16<<20, 16<<20)
	}
	if err != nil {
		t.Fatal(err)
	}
	record := wire.MaximumDataBytes
	if continuous {
		record = wire.MaximumContinuousDataBytes
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	owner := &AuthenticatedAttachment{}
	owner.self = owner
	stream := &Stream{owner: owner, transfer: state, ctx: ctx, cancel: cancel, continuous: continuous, replayBudget: budget,
		records: &attachmentRecords{generation: initialAttachmentGeneration, readerDone: make(chan struct{}), writerDone: make(chan struct{})},
		joined:  make(chan struct{}), outcome: make(chan endpointstream.Outcome, 1)}
	stream.self = stream
	for n := range transfer.ReceiveReadAhead(false, 0) / record {
		value := wire.Data{AttachmentGeneration: initialAttachmentGeneration, Offset: uint64(n * record), Payload: uniformBlock(record)}
		if err := state.AcceptRecord(wire.Record{Data: &value}); err != nil {
			t.Fatal(err)
		}
	}
	for {
		_, ticket, err := state.BeginRecordWrite(record)
		if err != nil {
			t.Fatal(err)
		}
		if ticket == nil {
			break
		}
		if err := state.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
	}
	return stream
}

func uniformBlock(size int) []byte {
	return bytes.Repeat([]byte{1}, size)
}
