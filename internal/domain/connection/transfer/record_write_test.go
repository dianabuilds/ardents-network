package transfer

import (
	"bytes"
	"errors"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestContinuousStreamBatchesAcknowledgements(t *testing.T) {
	state, err := NewContinuous(1, 1<<20, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, wire.MaximumDataBytes)
	receive := func(size int) {
		t.Helper()
		record := wire.Data{AttachmentGeneration: 1, Offset: state.ReplayOffsets().ReceiveNext, Payload: payload[:size]}
		if err := state.AcceptRecord(wire.Record{Data: &record}); err != nil {
			t.Fatal(err)
		}
	}
	expectACK := func(offset uint64) *RecordWrite {
		t.Helper()
		if !state.RecordWritePending() {
			t.Fatal("an eligible acknowledgement left the writer idle")
		}
		record, ticket, err := state.BeginRecordWrite(wire.MaximumDataBytes)
		if err != nil || record.Acknowledgement == nil || record.Acknowledgement.Offset != offset {
			t.Fatalf("wanted cumulative acknowledgement at %d, got %+v, %v", offset, record, err)
		}
		return ticket
	}
	expectNoACK := func() {
		t.Helper()
		if state.RecordWritePending() {
			t.Fatal("sub-threshold Data woke an otherwise idle writer")
		}
		if _, ticket, err := state.BeginRecordWrite(wire.MaximumDataBytes); ticket != nil || err != nil {
			t.Fatal("sub-threshold Data queued a physical write", err)
		}
	}
	for range 3 {
		receive(len(payload))
		expectNoACK()
	}
	receive(len(payload))
	full := expectACK(64 << 10)
	receive(9)
	if err := state.FinishRecordWrite(full, nil); err != nil {
		t.Fatal(err)
	}
	expectNoACK()
	if n, err := state.Read(make([]byte, (64<<10)+9)); n != (64<<10)+9 || err != nil {
		t.Fatal("the pending acknowledgement withheld application bytes", n, err)
	}
}

func TestContinuousPeerTerminalFlushesSmallAcknowledgement(t *testing.T) {
	state, err := NewContinuous(1, 1<<20, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.AcceptRecord(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Payload: []byte("tail")}}); err != nil {
		t.Fatal(err)
	}
	if err := state.AcceptRecord(wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 1, Offset: 4}}); err != nil {
		t.Fatal(err)
	}
	record, ticket, err := state.BeginRecordWrite(wire.MaximumDataBytes)
	if err != nil || ticket == nil || record.Acknowledgement == nil || record.Acknowledgement.Offset != 4 {
		t.Fatalf("peer Terminal left the short acknowledgement unflushed: %+v, %v", record, err)
	}
}

func TestAcknowledgementCompletesOnlyThroughOriginalWrite(t *testing.T) {
	state, err := New(1, 16, 16)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.AcceptRecord(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Payload: []byte("a")}}); err != nil {
		t.Fatal(err)
	}
	record, ticket, err := state.BeginRecordWrite(wire.MaximumDataBytes)
	if err != nil || ticket == nil || record.Acknowledgement == nil || record.Acknowledgement.Offset != 1 {
		t.Fatal("original acknowledgement unavailable", err)
	}
	copied := *ticket
	if err := state.FinishRecordWrite(&copied, nil); !errors.Is(err, ErrIntegrity) {
		t.Fatal("copied acknowledgement completed original write", err)
	}
	if err := state.AcceptRecord(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Offset: 1, Payload: []byte("b")}}); err != nil {
		t.Fatal(err)
	}
	if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	record, pending, err := state.BeginRecordWrite(wire.MaximumDataBytes)
	if err != nil || pending == nil || record.Acknowledgement == nil || record.Acknowledgement.Offset != 2 {
		t.Fatal("older physical write hid the newly queued acknowledgement", err)
	}
}

func TestContinuousReceiveLeavesTurnsForOutboundDataAndEOF(t *testing.T) {
	state, err := New(1, 16, 16)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Write([]byte("out")); err != nil {
		t.Fatal(err)
	}
	if err := state.CloseInput(); err != nil {
		t.Fatal(err)
	}

	for i := uint64(0); i < 5; i++ {
		// A fresh inbound record always replaces the pending ACK before the
		// writer picks its next turn.
		if err := state.AcceptRecord(wire.Record{Data: &wire.Data{
			AttachmentGeneration: 1, Offset: i, Payload: []byte{byte(i)},
		}}); err != nil {
			t.Fatal(err)
		}
		record, ticket, err := state.BeginRecordWrite(wire.MaximumDataBytes)
		if err != nil || ticket == nil {
			t.Fatalf("turn %d: no writer ticket: %v", i, err)
		}
		switch i {
		case 1:
			if record.Data == nil || string(record.Data.Payload) != "out" {
				t.Fatalf("turn %d: fresh input displaced outbound Data", i)
			}
		case 3:
			if record.Terminal == nil || record.Terminal.Offset != 3 {
				t.Fatalf("turn %d: fresh input displaced outbound EOF", i)
			}
		default:
			if record.Acknowledgement == nil || record.Acknowledgement.Offset != i+1 {
				t.Fatalf("turn %d: the newest cumulative acknowledgement was lost", i)
			}
		}
		if err := state.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBorrowedDataUsesExactLimitAndFinishesWithOriginalOffsets(t *testing.T) {
	const limit = wire.MaximumDataBytes - 257
	state, err := New(1, 64<<10, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot DataSnapshot
	if record, ticket, err := state.BeginRecordWriteInto(0, &snapshot); record.Data != nil || ticket != nil || err != nil || snapshot.buffer != nil {
		t.Fatal("idle writer selected Data or allocated", err)
	}
	if err := state.AcceptRecord(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Payload: []byte{1}}}); err != nil {
		t.Fatal(err)
	}
	ack, ticket, err := state.BeginRecordWriteInto(0, &snapshot)
	if err != nil || ack.Acknowledgement == nil || ack.Acknowledgement.Offset != 1 || snapshot.buffer != nil {
		t.Fatal("control record touched Data storage", err)
	}
	if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}

	payload := make([]byte, limit+13)
	for i := range payload {
		payload[i] = byte(i + 1)
	}
	if err := state.Write(payload); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []int{0, -1, wire.MaximumDataBytes + 1} {
		if _, ticket, err := state.BeginRecordWriteInto(invalid, &snapshot); err != ErrIntegrity || ticket != nil || snapshot.buffer != nil {
			t.Fatal("invalid Data limit allocated or selected Data", invalid, err)
		}
	}
	first, ticket, err := state.BeginRecordWriteInto(limit, &snapshot)
	if err != nil || first.Data == nil || len(first.Data.Payload) != limit ||
		len(snapshot.buffer) != limit+wire.DataEnvelopeOverhead || cap(snapshot.buffer) != limit+wire.DataEnvelopeOverhead ||
		!bytes.Equal(first.Data.Payload, payload[:limit]) {
		t.Fatal("snapshot did not use the exact original limit", err)
	}
	buffer := snapshot.buffer
	// The physical writer has returned. Discarding its borrowed record view
	// cannot change the offsets committed by the ticket.
	first.Data.Offset = 1
	first.Data.Payload = nil
	if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	tail, ticket, err := state.BeginRecordWriteInto(limit, &snapshot)
	if err != nil || tail.Data == nil || tail.Data.Offset != limit || tail.Data.AttachmentGeneration != 1 ||
		!bytes.Equal(tail.Data.Payload, payload[limit:]) || &tail.Data.Payload[0] != &buffer[wire.DataEnvelopeOverhead] || cap(tail.Data.Payload) != 13 {
		t.Fatal("partial tail used the wrong snapshot or physical offset", err)
	}
	if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}

	if err := state.Write([]byte("owned")); err != nil {
		t.Fatal(err)
	}
	owned, ticket, err := state.BeginRecordWrite(limit)
	if err != nil || owned.Data == nil || owned.Data.Offset != uint64(len(payload)) {
		t.Fatal("owning API lost the next offset", err)
	}
	if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	snapshot.Discard()
	if snapshot.buffer != nil || snapshot.record.Payload != nil || !bytes.Equal(buffer, make([]byte, limit+wire.DataEnvelopeOverhead)) ||
		string(owned.Data.Payload) != "owned" {
		t.Fatal("discard retained the snapshot or changed the independently owned Data")
	}
}
