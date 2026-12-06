package transfer

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestSendRecoveryImmediatelyReplaysRetainedSuffix(t *testing.T) {
	ledger, err := newSendLedger(1, 9)
	if err != nil {
		t.Fatal(err)
	}
	input := []byte("request")
	if err := ledger.accept(input); err != nil {
		t.Fatal(err)
	}
	input[0] = 'X'
	firstRecord, first, err := ledger.beginWrite(wire.MaximumDataBytes, nil)
	if err != nil || first == nil || string(firstRecord.Payload) != "request" {
		t.Fatal("accepted bytes were not owned")
	}
	if err := ledger.acknowledge(1, 3); err != nil {
		t.Fatal(err)
	}
	if err := ledger.replace(2, 3); err != nil {
		t.Fatal(err)
	}
	physical := errors.New("old writer failed")
	if current, err := ledger.finishWrite(first, physical); current || err != physical || ledger.next != 3 {
		t.Fatal("stale writer changed replacement or erased error")
	}
	// No new Application input/EOF triggers this replay.
	replayRecord, replay, err := ledger.beginWrite(wire.MaximumDataBytes, nil)
	if err != nil || replay == nil || replayRecord.Offset != 3 || replayRecord.AttachmentGeneration != 2 || string(replayRecord.Payload) != "uest" {
		t.Fatal("immediate ordered suffix replay differs")
	}
	if current, err := ledger.finishWrite(replay, nil); !current || err != nil {
		t.Fatal(err)
	}
	if err := ledger.accept([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	nextRecord, next, err := ledger.beginWrite(wire.MaximumDataBytes, nil)
	if err != nil || next == nil || nextRecord.Offset != 7 || string(nextRecord.Payload) != "ok" {
		t.Fatal("later bytes overtook replay")
	}
	if err := ledger.accept([]byte("!")); !errors.Is(err, ErrIntegrity) {
		t.Fatal("directional counter reset on replacement")
	}
	end := ledger.closeInput()
	if end != 9 || ledger.closeInput() != end {
		t.Fatal("repeat CloseInput changed final offset")
	}
	if err := ledger.accept([]byte("later")); !errors.Is(err, ErrIntegrity) {
		t.Fatal("bytes admitted after CloseInput")
	}
}

func TestSendQueueBoundAppliesBackpressureButAllowsReplay(t *testing.T) {
	ledger, _ := newSendLedger(1, 1<<20)
	payload := bytes.Repeat([]byte{42}, 16384)
	for range 16 {
		if err := ledger.accept(payload); err != nil {
			t.Fatal(err)
		}
		_, ticket, err := ledger.beginWrite(wire.MaximumDataBytes, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ledger.finishWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(ledger.data) != 262144 {
		t.Fatal("queue did not retain exact bound")
	}
	if err := ledger.accept([]byte{1}); !errors.Is(err, ErrBackpressure) {
		t.Fatal("queue bound bypassed")
	}
	if err := ledger.replace(2, 0); err != nil {
		t.Fatal(err)
	}
	replayRecord, replay, err := ledger.beginWrite(wire.MaximumDataBytes, nil)
	if err != nil || replay == nil || replayRecord.Offset != 0 || !bytes.HasPrefix(payload, replayRecord.Payload) || len(replayRecord.Payload) == 0 {
		t.Fatal("full queue blocked required replay")
	}
	exposed := uint64(len(replayRecord.Payload))
	if err := ledger.acknowledge(2, exposed+1); !errors.Is(err, ErrIntegrity) {
		t.Fatal("repacked record exposed a byte its writer never received", err)
	}
	if err := ledger.acknowledge(2, exposed); err != nil {
		t.Fatal(err)
	}
	if err := ledger.accept(payload[:exposed]); err != nil {
		t.Fatal("ACK failed to release bounded space")
	}
	if cap(ledger.data) != logicalQueueLimit || ledger.end-ledger.base != logicalQueueLimit || ledger.end != logicalQueueLimit+exposed {
		t.Fatal("replacement reset byte counter or expanded live queue")
	}
}

func TestSendAcknowledgementRequiresExposedCurrentRange(t *testing.T) {
	ledger, _ := newSendLedger(1, 20)
	if err := ledger.accept([]byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := ledger.acknowledge(1, 5); !errors.Is(err, ErrIntegrity) {
		t.Fatal("unsent queued range acknowledged")
	}
	_, ticket, _ := ledger.beginWrite(wire.MaximumDataBytes, nil)
	if err := ledger.acknowledge(1, 5); err != nil {
		t.Fatal("peer-observed in-flight range refused")
	}
	if _, err := ledger.finishWrite(ticket, nil); err != nil || ledger.next != 5 {
		t.Fatal("ACK/write race rolled offsets backward")
	}
	if err := ledger.acknowledge(1, 2); err != nil || ledger.base != 5 {
		t.Fatal("matching delayed ACK changed base")
	}
	for _, value := range [][2]uint64{{0, 5}, {2, 5}, {1, 6}, {1, math.MaxUint64}} {
		if err := ledger.acknowledge(value[0], value[1]); !errors.Is(err, ErrIntegrity) {
			t.Fatal("foreign/future ACK accepted")
		}
	}
	if err := ledger.replace(2, 4); !errors.Is(err, ErrIntegrity) {
		t.Fatal("Continuity ACK rollback accepted")
	}
	if err := ledger.replace(2, 5); err != nil {
		t.Fatal(err)
	}
}

func TestSendWriterTicketsAndOffsetOverflow(t *testing.T) {
	ledger, _ := newSendLedger(1, 20)
	if err := ledger.accept([]byte("bytes")); err != nil {
		t.Fatal(err)
	}
	_, ticket, _ := ledger.beginWrite(wire.MaximumDataBytes, nil)
	if _, _, err := ledger.beginWrite(wire.MaximumDataBytes, nil); err == nil {
		t.Fatal("second physical writer admitted")
	}
	copyTicket := *ticket
	if _, err := ledger.finishWrite(&copyTicket, nil); !errors.Is(err, ErrIntegrity) {
		t.Fatal("copied ticket accepted")
	}
	physical := errors.New("output failed")
	if current, err := ledger.finishWrite(ticket, physical); !current || err != physical || ledger.next != 0 {
		t.Fatal("failed output advanced offsets")
	}
	if _, err := ledger.finishWrite(ticket, nil); !errors.Is(err, ErrIntegrity) {
		t.Fatal("write ticket consumed twice")
	}
	ledger.end, ledger.limit = math.MaxUint64, math.MaxUint64
	if err := ledger.accept([]byte{1}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("offset overflow accepted")
	}
	ledger.generation = math.MaxUint64
	if err := ledger.replace(0, 0); !errors.Is(err, ErrIntegrity) {
		t.Fatal("Attachment generation overflow accepted")
	}
}

func TestSendReplacementRefusesCopiedAndForeignWriteTickets(t *testing.T) {
	for _, replacement := range []bool{false, true} {
		name := "original"
		if replacement {
			name = "replacement"
		}
		t.Run(name, func(t *testing.T) {
			ledger, _ := newSendLedger(1, 20)
			foreign, _ := newSendLedger(1, 20)
			for _, owner := range []*sendLedger{ledger, foreign} {
				if err := owner.accept([]byte("bytes")); err != nil {
					t.Fatal(err)
				}
			}
			_, ticket, _ := ledger.beginWrite(wire.MaximumDataBytes, nil)
			_, foreignTicket, _ := foreign.beginWrite(wire.MaximumDataBytes, nil)
			copied := *ticket
			if replacement {
				if err := ledger.replace(2, 0); err != nil {
					t.Fatal(err)
				}
			}
			for _, rejected := range []*dataWrite{&copied, foreignTicket} {
				if current, err := ledger.finishWrite(rejected, nil); current || !errors.Is(err, ErrIntegrity) {
					t.Error("copied or foreign Data writer bypassed original identity", current, err)
				}
			}
			if ticket.consumed || foreignTicket.consumed || ledger.next != 0 || ledger.base != 0 || ledger.end != 5 {
				t.Fatal("rejected writer changed originals or byte counters")
			}
			physical := errors.New("original Data output failed")
			if current, err := ledger.finishWrite(ticket, physical); current == replacement || err != physical || !ticket.consumed {
				t.Fatal("actual Data writer lost its retained result", current, err)
			}
			if current, err := foreign.finishWrite(foreignTicket, nil); !current || err != nil || foreign.next != 5 {
				t.Fatal("rejected foreign ticket lost original completion", current, err)
			}
			if replacement {
				replayRecord, _, err := ledger.beginWrite(wire.MaximumDataBytes, nil)
				if err != nil || replayRecord.AttachmentGeneration != 2 || replayRecord.Offset != 0 || string(replayRecord.Payload) != "bytes" {
					t.Fatal("rejected writer damaged immediate replay", err)
				}
			}
		})
	}
}

func TestSendReplacementCannotAcknowledgeUnreplayedOldExposure(t *testing.T) {
	ledger, _ := newSendLedger(1, 30000)
	for _, size := range []int{16384, 3616} {
		if err := ledger.accept(bytes.Repeat([]byte{42}, size)); err != nil {
			t.Fatal(err)
		}
		_, ticket, err := ledger.beginWrite(wire.MaximumDataBytes, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ledger.finishWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := ledger.replace(2, 100); err != nil {
		t.Fatal(err)
	}
	if err := ledger.acknowledge(2, 20000); !errors.Is(err, ErrIntegrity) {
		t.Fatal("new Attachment acknowledged old exposure before replay")
	}
	if ledger.base != 100 || ledger.next != 100 || ledger.end != 20000 {
		t.Fatal("refused ACK discarded original retained suffix or counters")
	}
	if err := ledger.acknowledge(2, 100); err != nil {
		t.Fatal("exact Continuity-committed ACK refused")
	}
	const replacementDataLimit = wire.MaximumDataBytes - 128
	replayRecord, replay, err := ledger.beginWrite(replacementDataLimit, nil)
	if err != nil || replay == nil || replayRecord.Offset != 100 || len(replayRecord.Payload) != replacementDataLimit {
		t.Fatal("replacement did not immediately expose first ordered suffix")
	}
	if err := ledger.acknowledge(2, 20000); !errors.Is(err, ErrIntegrity) {
		t.Fatal("new Attachment acknowledged beyond its current replay writer")
	}
	exposed := replayRecord.Offset + uint64(len(replayRecord.Payload))
	if err := ledger.acknowledge(2, exposed+1); !errors.Is(err, ErrIntegrity) {
		t.Fatal("unwritten byte crossed the replacement's in-flight range")
	}
	if err := ledger.acknowledge(2, exposed); err != nil {
		t.Fatal("actual in-flight replay ACK refused")
	}
	if _, err := ledger.finishWrite(replay, nil); err != nil {
		t.Fatal(err)
	}
	if ledger.base != exposed || ledger.end != 20000 {
		t.Fatal("current replay ACK changed original total or lost remaining suffix")
	}
}

func TestSendReplayKeepsOneWindowAcrossWraps(t *testing.T) {
	ledger, _ := newSendLedger(1, 1<<20)
	payload := make([]byte, wire.MaximumDataBytes-17)
	var storage *byte
	for i := range 32 {
		for j := range payload {
			payload[j] = byte(i*79 + j*37)
		}
		if err := ledger.accept(payload); err != nil {
			t.Fatal(err)
		}
		if storage == nil {
			storage = &ledger.data[0]
		}
		if &ledger.data[0] != storage || cap(ledger.data) != logicalQueueLimit {
			t.Fatal("writer changed its original bounded allocation")
		}
		record, ticket, err := ledger.beginWrite(wire.MaximumDataBytes, nil)
		if err != nil || ticket == nil {
			t.Fatal("writer unavailable", err)
		}
		if !bytes.Equal(record.Payload, payload) {
			t.Fatal("exposed payload differs")
		}
		if _, err := ledger.finishWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
		if err := ledger.acknowledge(1, ledger.next); err != nil {
			t.Fatal(err)
		}
	}
	if ledger.base != ledger.end {
		t.Fatal("expected fully acknowledged stream")
	}
	suffix := bytes.Repeat([]byte{9}, 4096)
	if err := ledger.accept(suffix); err != nil {
		t.Fatal(err)
	}
	record, ticket, err := ledger.beginWrite(wire.MaximumDataBytes, nil)
	if err != nil || ticket == nil || !bytes.Equal(record.Payload, suffix) {
		t.Fatal("replay after wrapping differs")
	}
}
