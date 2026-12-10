package transfer

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestContinuousSenderExpandsReplayWithoutExpandingApplicationQueue(t *testing.T) {
	const blockSize = 32 << 10
	state, err := NewContinuous(1, 16<<20, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	block := func(index int) []byte { return bytes.Repeat([]byte{byte(index)}, blockSize) }
	queue := func(index int) {
		t.Helper()
		if err := state.Write(block(index)); err != nil {
			t.Fatal("queue data", index, err)
		}
	}
	send := func(index int, physicalErr error) {
		t.Helper()
		record, ticket, err := state.BeginRecordWrite(blockSize)
		if err != nil || record.Data == nil || record.Data.Offset != uint64(index*blockSize) ||
			record.Data.AttachmentGeneration != state.Generation() || !bytes.Equal(record.Data.Payload, block(index)) {
			t.Fatal("unexpected send data at block", index, err)
		}
		if err := state.FinishRecordWrite(ticket, physicalErr); err != physicalErr {
			t.Fatal("finish original writer", err)
		}
	}
	for index := 0; index < 8; index++ {
		queue(index)
	}
	for index := 0; index < 6; index++ {
		send(index, nil)
	}
	if err := state.AcceptRecord(wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1, Offset: 4 * blockSize}}); err != nil {
		t.Fatal(err)
	}
	for index := 8; index < 12; index++ {
		queue(index)
	}
	if _, replay := state.SendSpace(); replay != 0 || !state.ExpandSendReplay(blockSize) || state.ExpandSendReplay(blockSize) {
		t.Fatal("expanded replay must hold the wrapped sender only")
	}
	if state.receive.data != nil {
		t.Fatal("outbound replay allocated receive storage")
	}
	queue(12)
	queue(13)
	if err := state.Write(block(14)); !errors.Is(err, ErrBackpressure) {
		t.Fatal("expanded replay enlarged the unsent Application queue", err)
	}
	for index := 6; index < 13; index++ {
		send(index, nil)
	}
	send(13, io.ErrUnexpectedEOF)
	if state.send.firstSent != 13*blockSize {
		t.Fatal("failed physical write released the unsent extent")
	}
	replacement, err := state.PrepareReplacement(2, wire.Continuity{ReceiveNext: 5 * blockSize})
	if err != nil {
		t.Fatal(err)
	}
	replacement.Commit()
	if state.send.firstSent != 13*blockSize {
		t.Fatal("replacement rewound the first-send extent")
	}
	for index := 5; index < 14; index++ {
		send(index, nil)
	}
	for index := 14; index < 5+expandedReplayBytes/blockSize; index++ {
		queue(index)
		send(index, nil)
	}
	if _, replay := state.SendSpace(); replay != 0 || !errors.Is(state.Write(block(5+expandedReplayBytes/blockSize)), ErrBackpressure) {
		t.Fatal("expanded replay growth exceeded the finite reservation")
	}
	inbound := wire.Data{AttachmentGeneration: state.Generation(), Payload: []byte{1}}
	if err := state.AcceptRecord(wire.Record{Data: &inbound}); err != nil || len(state.receive.data) != logicalQueueLimit {
		t.Fatal("expanded send replay changed the receive window", err)
	}
	state.Retire()
	if state.send.data != nil || state.receive.data != nil {
		t.Fatal("retirement retained payload storage")
	}
}
