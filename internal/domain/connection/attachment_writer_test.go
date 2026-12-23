package connection

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
)

type recordWriterFunc func([]byte) (int, error)

func (write recordWriterFunc) Write(p []byte) (int, error) { return write(p) }

// Exercise the actor's actual output buffers and the local Stream transitions
// with an in-memory physical Write. This fixture supplies no Route authority.
func TestAttachmentWriterKeepsWrappedDataAcrossInflightACK(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const window = 256 << 10
		const block = wire.MaximumContinuousDataBytes
		const start = window - block/2
		stream := newContinuousTestStream(t, t.Context(), nil, nil)
		state, records := stream.transfer, stream.records
		close(records.readerDone)
		writer := attachmentRecordWriter{dataLimit: block, continuous: true}

		accept := func(record wire.Record) {
			t.Helper()
			stream.mu.Lock()
			defer stream.mu.Unlock()
			if err := stream.acceptRecordLocked(record); err != nil {
				t.Fatal("accept record", err)
			}
		}
		ack := func(offset uint64) {
			t.Helper()
			accept(wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1, Offset: offset}})
		}
		queue := func(payload []byte) {
			t.Helper()
			stream.mu.Lock()
			defer stream.mu.Unlock()
			for len(payload) != 0 {
				n := min(len(payload), block)
				if err := stream.writeApplicationLocked(payload[:n]); err != nil {
					t.Fatal("queue Application data", err)
				}
				payload = payload[n:]
			}
		}

		// Prime the empty ring so the first observed snapshot spans both ends.
		for offset := 0; offset < start; {
			size := min(block, start-offset)
			queue(make([]byte, size))
			_, ticket := beginApplicationRecordWrite(t, stream)
			if err := state.FinishRecordWrite(ticket, nil); err != nil {
				t.Fatal(err)
			}
			offset += size
			ack(uint64(offset))
		}
		pending := make([]byte, window)
		for i := range pending {
			pending[i] = byte(i*37 + i/257)
		}
		queue(pending)
		next := bytes.Repeat([]byte{0xe7}, block)

		stream.mu.Lock()
		first, firstTicket, err := state.BeginRecordWriteInto(block, &writer.snapshot)
		stream.mu.Unlock()
		if err != nil || first.Data == nil || first.Data.Offset != start || first.Data.AttachmentGeneration != 1 ||
			!bytes.Equal(first.Data.Payload, pending[:block]) {
			t.Fatal("first snapshot did not copy both ring spans", err)
		}
		snapshot := first.Data.Payload
		var canonical bytes.Buffer
		if err := wire.WriteContinuousRecord(&canonical, wire.Record{Data: &wire.Data{
			AttachmentGeneration: 1, Offset: start, Payload: pending[:block],
		}}); err != nil {
			t.Fatal(err)
		}
		entered, release := make(chan struct{}), make(chan struct{})
		releaseWrite := sync.OnceFunc(func() { close(release) })
		defer releaseWrite()
		physicalResult := make(chan error, 1)
		var envelope []byte
		go func() {
			physicalResult <- writer.write(recordWriterFunc(func(p []byte) (int, error) {
				envelope = p
				close(entered)
				<-release
				if !bytes.Equal(p, canonical.Bytes()) {
					return 0, errors.New("in-flight wire bytes changed")
				}
				return len(p), nil
			}), first)
		}()
		<-entered
		if &envelope[wire.DataEnvelopeOverhead] != &snapshot[0] {
			t.Fatal("writer copied the snapshot into a separate envelope")
		}
		ack(start + block)
		queue(next) // overwrites both ranges just released by the in-flight ACK
		if !bytes.Equal(snapshot, pending[:block]) {
			t.Error("ACK and ring refill changed the in-flight snapshot")
		}
		// A cumulative peer-direction ACK becomes due during that same Write.
		accept(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Payload: pending[:block]}})
		accept(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Offset: block, Payload: pending[block : 64<<10]}})
		releaseWrite()
		if err := <-physicalResult; err != nil {
			t.Fatal(err)
		}
		stream.mu.Lock()
		_, err = stream.finishRecordWriteLocked(records, firstTicket, first, nil)
		stream.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}

		control, ticket, err := state.BeginRecordWriteInto(block, &writer.snapshot)
		if err != nil || control.Acknowledgement == nil || control.Acknowledgement.Offset != 64<<10 {
			t.Fatal("queued ACK lost its turn after Data", err)
		}
		var encodedACK bytes.Buffer
		if err := writer.write(&encodedACK, control); err != nil {
			t.Fatal(err)
		}
		decodedACK, err := wire.ReadContinuousStream(&encodedACK)
		if err != nil || decodedACK.Acknowledgement == nil || *decodedACK.Acknowledgement != *control.Acknowledgement {
			t.Fatal("control packet changed", err)
		}
		if err := state.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}

		second, ticket, err := state.BeginRecordWriteInto(block, &writer.snapshot)
		if err != nil || second.Data == nil || second.Data.Offset != start+block || second.Data.AttachmentGeneration != 1 ||
			&second.Data.Payload[0] != &snapshot[0] || !bytes.Equal(second.Data.Payload, pending[block:2*block]) {
			t.Fatal("second Data failed to reuse the snapshot in order", err)
		}
		writes := 0
		writeErr := writer.write(recordWriterFunc(func(p []byte) (int, error) {
			writes++
			if &p[0] != &envelope[0] {
				t.Error("second Data failed to reuse the envelope")
			}
			return len(p) - 1, nil
		}), second)
		const confirmed = start + block + 101
		ack(confirmed)
		stream.mu.Lock()
		_, err = stream.finishRecordWriteLocked(records, ticket, second, writeErr)
		stream.mu.Unlock()
		if writeErr != io.ErrShortWrite || err != io.ErrShortWrite || writes != 1 {
			t.Fatalf("short physical write outcome %v, finish %v, writes %d", writeErr, err, writes)
		}

		writer.finish(records, err)
		if !errors.Is(records.join(), io.ErrShortWrite) || !allRecordBytesZero(snapshot) || !allRecordBytesZero(envelope) {
			t.Fatal("joined writer lost its result or retained Data bytes")
		}
		candidate, err := state.PrepareReplacement(2, wire.Continuity{ReceiveNext: confirmed, SendEnd: 64 << 10})
		if err != nil {
			t.Fatal(err)
		}
		candidate.Commit()
		replacement := attachmentRecordWriter{dataLimit: block, continuous: true}
		replayed, newTicket, err := state.BeginRecordWriteInto(block, &replacement.snapshot)
		if err != nil || replayed.Data == nil || replayed.Data.Offset != confirmed || replayed.Data.AttachmentGeneration != 2 ||
			&replayed.Data.Payload[0] == &snapshot[0] || !bytes.Equal(replayed.Data.Payload, pending[block+101:2*block+101]) {
			t.Fatal("replacement did not replay from the confirmed offset with its own snapshot", err)
		}
		if err := replacement.write(recordWriterFunc(func(p []byte) (int, error) {
			if &p[0] == &envelope[0] {
				t.Error("replacement borrowed the original envelope")
			}
			return len(p), nil
		}), replayed); err != nil {
			t.Fatal(err)
		}
		if err := state.FinishRecordWrite(newTicket, nil); err != nil {
			t.Fatal(err)
		}
	})
}

func allRecordBytesZero(buf []byte) bool {
	for _, b := range buf {
		if b != 0 {
			return false
		}
	}
	return true
}

func TestAttachmentWriterClearsDataWhenOriginalFinishRefuses(t *testing.T) {
	for _, name := range []string{"caller canceled", "original owner gone"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				caller, cancelCaller := context.WithCancelCause(t.Context())
				defer cancelCaller(nil)
				original, cancelOriginal := context.WithCancel(t.Context())
				defer cancelOriginal()
				owner := &AuthenticatedAttachment{
					operation: &executionruntime.Operation{}, logicalContext: original, cancelLogical: cancelOriginal,
				}
				owner.self = owner
				stream := newContinuousTestStream(t, caller, owner, nil)
				records := stream.records
				close(records.readerDone)
				const block = wire.MaximumContinuousDataBytes
				writer := attachmentRecordWriter{dataLimit: block, continuous: true}
				if err := stream.transfer.Write([]byte("private output")); err != nil {
					t.Fatal(err)
				}
				record, ticket, err := stream.transfer.BeginRecordWriteInto(block, &writer.snapshot)
				if err != nil || record.Data == nil {
					t.Fatal("prepare original write", err)
				}
				snapshot := record.Data.Payload
				before := stream.transfer.Progress()
				physicalFailure := errors.New("original physical failure")
				cause := errors.New("original caller canceled")
				var envelope []byte
				writeErr := writer.write(recordWriterFunc(func(p []byte) (int, error) {
					envelope = p
					if &p[wire.DataEnvelopeOverhead] != &snapshot[0] {
						t.Error("writer copied the snapshot before the refused Finish")
					}
					if name == "caller canceled" {
						cancelCaller(cause)
					} else {
						cancelOriginal()
						cause = context.Canceled
					}
					return len(p) - 1, physicalFailure
				}), record)
				finished := false
				finishErr := stream.commit(func() error {
					finished = true
					_, err := stream.finishRecordWriteLocked(records, ticket, record, writeErr)
					return err
				})
				if finished || !errors.Is(finishErr, cause) || writeErr != physicalFailure ||
					stream.transfer.Progress() != before || stream.transfer.CanReplace() {
					t.Fatal("second fence changed the original result or consumed the scalar ticket", finishErr)
				}
				result := errors.Join(writeErr, finishErr)
				stream.failRecord(records, result)
				writer.finish(records, result)
				if err := records.join(); !errors.Is(err, cause) || !errors.Is(err, physicalFailure) ||
					!allRecordBytesZero(snapshot) || !allRecordBytesZero(envelope) {
					t.Fatal("refused Finish retained Data bytes or replaced the original errors", err)
				}
			})
		})
	}
}
