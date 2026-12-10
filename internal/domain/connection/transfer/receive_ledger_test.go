package transfer

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestReceiveAllocatesWindowOnFirstAcceptedData(t *testing.T) {
	flow, err := NewContinuous(1, 16, 16)
	if err != nil {
		t.Fatal(err)
	}
	body := make([]byte, 1)
	if n, err := flow.Read(body); n != 0 || err != nil || flow.ReadReady() {
		t.Fatal("empty active stream supplied bytes or EOF", n, err)
	}
	peer := wire.Continuity{AttachmentGeneration: 2, SendEnd: 1}
	replacement, err := flow.PrepareReplacement(2, peer)
	if err != nil {
		t.Fatal(err)
	}
	replacement.Commit()
	stale := wire.Data{AttachmentGeneration: 1, Payload: []byte("x")}
	if err := flow.AcceptRecord(wire.Record{Data: &stale}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("replaced Attachment admitted Data", err)
	}
	if flow.receive.data != nil {
		t.Fatal("receive window allocated before first accepted Data")
	}
	data := wire.Data{AttachmentGeneration: 2, Payload: []byte("x")}
	if err := flow.AcceptRecord(wire.Record{Data: &data}); err != nil {
		t.Fatal(err)
	}
	if len(flow.receive.data) != logicalQueueLimit {
		t.Fatal("first Data did not allocate the full receive window")
	}
	if n, err := flow.Read(body); n != 1 || err != nil || body[0] != 'x' {
		t.Fatal("first accepted byte was not delivered", n, err, body)
	}
}

func TestEmptyReceiveTerminalDoesNotAllocateWindow(t *testing.T) {
	flow, err := NewContinuous(1, 16, 16)
	if err != nil {
		t.Fatal(err)
	}
	terminal := wire.Terminal{AttachmentGeneration: 1}
	if err := flow.AcceptRecord(wire.Record{Terminal: &terminal}); err != nil {
		t.Fatal(err)
	}
	if n, err := flow.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatal("authenticated empty Terminal did not yield EOF", n, err)
	}
	record, ticket, err := flow.BeginRecordWrite(wire.MaximumContinuousDataBytes)
	want := wire.Acknowledgement{AttachmentGeneration: 1, Terminal: true}
	if err != nil || ticket == nil || record.Acknowledgement == nil || *record.Acknowledgement != want {
		t.Fatal("empty Terminal did not yield its receipt", record, err)
	}
	if err := flow.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	data := wire.Data{AttachmentGeneration: 1, Payload: []byte("x")}
	if err := flow.AcceptRecord(wire.Record{Data: &data}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("stream admitted Data after empty Terminal", err)
	}
	if flow.receive.data != nil {
		t.Fatal("empty Terminal path allocated the receive window")
	}
}

func TestReceiveReplayAcrossReplacementHasOneApplicationEffect(t *testing.T) {
	ledger, err := newReceiveLedger(1, 12)
	if err != nil {
		t.Fatal(err)
	}
	if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Payload: []byte("abcdef")}); err != nil {
		t.Fatal(err)
	}
	first := make([]byte, 3)
	if n, err := ledger.read(first); n != 3 || err != nil || string(first) != "abc" {
		t.Fatal(n, err, string(first))
	}
	if err := ledger.replace(2, 0, 9); err != nil {
		t.Fatal(err)
	}
	if err := ledger.accept(wire.Data{AttachmentGeneration: 2, Offset: 3, Payload: []byte("defghi")}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.accept(wire.Data{AttachmentGeneration: 2, Payload: []byte("abcdefghi")}); err != nil {
		t.Fatal(err)
	}
	rest := make([]byte, 20)
	if n, err := ledger.read(rest); n != 6 || err != nil || string(rest[:n]) != "defghi" {
		t.Fatal("replacement repeated or lost Application bytes", n, err, string(rest[:n]))
	}
	if n, err := ledger.read(rest); n != 0 || err != nil {
		t.Fatal("empty active queue supplied EOF", n, err)
	}
	if err := ledger.closeInput(wire.Terminal{AttachmentGeneration: 2, Offset: 9}); err != nil {
		t.Fatal(err)
	}
	if n, err := ledger.read(rest); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatal("authenticated Terminal did not close its direction", n, err)
	}
	if err := ledger.accept(wire.Data{AttachmentGeneration: 2, Offset: 9, Payload: []byte("j")}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("fresh Data accepted after Terminal", err)
	}
}

func TestReceiveContradictionHasNoQueueOrCounterEffect(t *testing.T) {
	for _, test := range []struct {
		name  string
		value wire.Data
	}{
		{"gap", wire.Data{AttachmentGeneration: 1, Offset: 4, Payload: []byte("e")}},
		{"conflicting replay", wire.Data{AttachmentGeneration: 1, Offset: 1, Payload: []byte("xd")}},
		{"foreign generation", wire.Data{AttachmentGeneration: 2, Offset: 3, Payload: []byte("d")}},
		{"overflow", wire.Data{AttachmentGeneration: 1, Offset: ^uint64(0), Payload: []byte("d")}},
		{"workload bound", wire.Data{AttachmentGeneration: 1, Offset: 3, Payload: []byte("def")}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ledger, _ := newReceiveLedger(1, 5)
			if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Payload: []byte("abc")}); err != nil {
				t.Fatal(err)
			}
			if err := ledger.accept(test.value); !errors.Is(err, ErrIntegrity) {
				t.Fatal("contradiction accepted", err)
			}
			if ledger.next != 3 || ledger.readAt != 0 || string(ledger.data[:3]) != "abc" {
				t.Fatal("refusal changed accepted bytes")
			}
		})
	}
}

func TestReceiveCapacityRetainsUnreadBytesAndBoundedReplay(t *testing.T) {
	ledger, _ := newReceiveLedger(1, logicalQueueLimit+2*wire.MaximumDataBytes)
	chunk := bytes.Repeat([]byte{42}, wire.MaximumDataBytes)
	for offset := uint64(0); offset < logicalQueueLimit; offset += uint64(len(chunk)) {
		if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Offset: offset, Payload: chunk}); err != nil {
			t.Fatal(err)
		}
	}
	fresh := wire.Data{AttachmentGeneration: 1, Offset: logicalQueueLimit, Payload: []byte{7}}
	if err := ledger.accept(fresh); !errors.Is(err, ErrBackpressure) {
		t.Fatal("full unread queue accepted bytes", err)
	}
	if ledger.next != logicalQueueLimit || ledger.base != 0 || len(ledger.data) != logicalQueueLimit || cap(ledger.data) > logicalQueueLimit {
		t.Fatal("capacity refusal changed bounded state")
	}
	consumed := make([]byte, wire.MaximumDataBytes)
	if n, err := ledger.read(consumed); n != len(consumed) || err != nil || !bytes.Equal(consumed, chunk) {
		t.Fatal("capacity evicted unread bytes", n, err)
	}
	if err := ledger.accept(fresh); err != nil {
		t.Fatal("consumption did not allow bounded progress", err)
	}
	if ledger.base != 1 || ledger.readAt != wire.MaximumDataBytes || len(ledger.data) != logicalQueueLimit || cap(ledger.data) > logicalQueueLimit {
		t.Fatal("recent history and pending bytes exceed one bounded buffer")
	}
	if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Payload: []byte{42}}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("unverifiable aged replay accepted", err)
	}
	if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Offset: 1, Payload: chunk}); err != nil {
		t.Fatal("retained matching replay refused", err)
	}
}

func TestReceiveReplacementCannotResetWorkOrHideMissingRange(t *testing.T) {
	ledger, _ := newReceiveLedger(1, 3)
	if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Payload: []byte("abc")}); err != nil {
		t.Fatal(err)
	}
	for _, replacement := range [][3]uint64{{2, 4, 4}, {2, 0, 2}, {5, 0, 3}, {2, 0, 4}} {
		if err := ledger.replace(replacement[0], replacement[1], replacement[2]); !errors.Is(err, ErrIntegrity) || ledger.generation != 1 {
			t.Fatal("replacement lost original range or work bound", replacement, err)
		}
	}
	if err := ledger.closeInput(wire.Terminal{AttachmentGeneration: 1, Offset: 4}); !errors.Is(err, ErrIntegrity) || ledger.terminal {
		t.Fatal("Terminal hid a missing range", err)
	}
	if err := ledger.replace(2, 0, 3); err != nil {
		t.Fatal(err)
	}
	if err := ledger.accept(wire.Data{AttachmentGeneration: 2, Offset: 3, Payload: []byte("d")}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("replacement reset workload counter", err)
	}
}

func TestReplaySpanningBufferEndChecksBothSidesBeforeAppending(t *testing.T) {
	const size = logicalQueueLimit + 7
	data := make([]byte, size+3)
	for i := range data {
		data[i] = byte(i % 251)
	}
	ledger, _ := newReceiveLedger(1, uint64(len(data)))
	buf := make([]byte, wire.MaximumDataBytes)
	for i := 0; i < logicalQueueLimit-3; {
		n := min(len(buf), logicalQueueLimit-3-i)
		if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Offset: uint64(i), Payload: data[i : i+n]}); err != nil {
			t.Fatal(err)
		}
		if got, err := ledger.read(buf[:n]); got != n || err != nil || !bytes.Equal(buf[:n], data[i:i+n]) {
			t.Fatal("initial delivery differs", got, err)
		}
		i += n
	}
	const offset = logicalQueueLimit - 3
	if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Offset: offset, Payload: data[offset:size]}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.replace(2, offset, size+3); err != nil {
		t.Fatal(err)
	}
	for _, pos := range []int{1, 5} {
		bad := bytes.Clone(data[offset:])
		bad[pos] ^= 0xff
		if err := ledger.accept(wire.Data{AttachmentGeneration: 2, Offset: offset, Payload: bad}); !errors.Is(err, ErrIntegrity) || ledger.next != size {
			t.Fatal("conflicting replay appended a suffix", pos, err)
		}
	}
	if err := ledger.accept(wire.Data{AttachmentGeneration: 2, Offset: offset, Payload: data[offset:]}); err != nil {
		t.Fatal(err)
	}
	if n, err := ledger.read(buf); err != nil || !bytes.Equal(buf[:n], data[offset:]) {
		t.Fatal("wrapped Application delivery differs", n, err)
	}
}

func TestReceiveReplacementPreservesAuthenticatedTerminal(t *testing.T) {
	ledger, _ := newReceiveLedger(1, 10)
	if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Payload: []byte("abc")}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.closeInput(wire.Terminal{AttachmentGeneration: 1, Offset: 3}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.replace(2, 0, 4); !errors.Is(err, ErrIntegrity) || ledger.generation != 1 {
		t.Fatal("replacement admitted bytes beyond authenticated Terminal", err)
	}
	if err := ledger.replace(2, 0, 3); err != nil {
		t.Fatal(err)
	}
	if err := ledger.accept(wire.Data{AttachmentGeneration: 2, Payload: []byte("abc")}); err != nil {
		t.Fatal("matching Terminal-prefix replay refused", err)
	}
	output := make([]byte, 10)
	if n, err := ledger.read(output); n != 3 || err != nil || string(output[:n]) != "abc" {
		t.Fatal("Terminal lost previously unread bytes", n, err)
	}
	if n, err := ledger.read(output); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatal("replacement reopened closed direction", n, err)
	}
}

// A full unread queue retains the refused suffix beyond next instead of
// leaving the record to its caller. Consumption admits it at once and in wire
// order, every retained byte must still match its repeat, and the peer's EOF
// follows its last byte.
func TestReceiveFullQueueDefersBytesUntilTheyCanBeAdmitted(t *testing.T) {
	ledger, _ := newReceiveLedger(1, logicalQueueLimit+2*wire.MaximumDataBytes)
	chunk := bytes.Repeat([]byte{42}, wire.MaximumDataBytes)
	for offset := uint64(0); offset < logicalQueueLimit; offset += uint64(len(chunk)) {
		if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Offset: offset, Payload: chunk}); err != nil {
			t.Fatal(err)
		}
	}
	first := wire.Data{AttachmentGeneration: 1, Offset: logicalQueueLimit, Payload: bytes.Repeat([]byte{7}, wire.MaximumDataBytes)}
	second := wire.Data{AttachmentGeneration: 1, Offset: logicalQueueLimit + uint64(len(first.Payload)), Payload: bytes.Repeat([]byte{9}, 3)}
	closed := second.Offset + uint64(len(second.Payload))
	for _, value := range []wire.Data{first, second} {
		if err := ledger.accept(value); !errors.Is(err, ErrBackpressure) {
			t.Fatal("full unread queue did not defer a record", err)
		}
	}
	if ledger.next != logicalQueueLimit || ledger.base != 0 || ledger.terminal {
		t.Fatal("deferral changed the accepted cursor or supplied EOF", ledger.next, ledger.base)
	}
	conflict := first
	conflict.Payload = bytes.Clone(first.Payload)
	conflict.Payload[0] ^= 0xff
	for name, value := range map[string]wire.Data{
		"gap ahead of deferred bytes":        {AttachmentGeneration: 1, Offset: closed + 1, Payload: []byte{1}},
		"conflicting repeat of deferral":     conflict,
		"foreign generation behind deferral": {AttachmentGeneration: 2, Offset: closed, Payload: []byte{1}},
	} {
		if err := ledger.accept(value); !errors.Is(err, ErrIntegrity) {
			t.Fatal("contradiction behind deferred bytes accepted", name, err)
		}
	}
	if err := ledger.closeInput(wire.Terminal{AttachmentGeneration: 1, Offset: closed - 1}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("Terminal hid a deferred range", err)
	}
	if err := ledger.closeInput(wire.Terminal{AttachmentGeneration: 1, Offset: closed}); err != nil {
		t.Fatal("Terminal behind deferred bytes refused", err)
	}
	if ledger.terminal {
		t.Fatal("peer Terminal supplied EOF ahead of its deferred bytes")
	}
	if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Offset: closed, Payload: []byte{1}}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("fresh Data accepted after the peer's Terminal", err)
	}

	buffer := make([]byte, wire.MaximumDataBytes)
	if n, err := ledger.read(buffer); n != len(buffer) || err != nil || !bytes.Equal(buffer, chunk) {
		t.Fatal("deferral evicted unread bytes", n, err)
	}
	if ledger.next != first.Offset+uint64(len(first.Payload)) || ledger.base != uint64(len(buffer)) {
		t.Fatal("consumption did not admit the first deferred record at once", ledger.next, ledger.base)
	}
	if err := ledger.accept(first); err != nil {
		t.Fatal("repeat of an admitted deferred record refused", err)
	}
	expected := append(bytes.Repeat(chunk, 15), first.Payload...)
	expected = append(expected, second.Payload...)
	var got []byte
	for {
		n, err := ledger.read(buffer)
		got = append(got, buffer[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil || n == 0 {
			t.Fatal("deferred bytes stalled behind consumption", n, err)
		}
	}
	if !bytes.Equal(got, expected) || !ledger.terminal || len(ledger.pending) != 0 {
		t.Fatal("deferred bytes were repeated, lost or reordered", len(got), len(expected))
	}
}

// Deferred bytes are acknowledged only once they enter the unread queue. The
// peer's Terminal is final for its direction at once, while the EOF of the
// bytes before it waits for their delivery.
func TestDeferredBytesAreAcknowledgedOnlyWhenAdmitted(t *testing.T) {
	flow, err := New(1, 8<<20, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	block := bytes.Repeat([]byte{5}, wire.MaximumDataBytes)
	expectRecord := func(want func(wire.Record) bool) {
		t.Helper()
		record, ticket, err := flow.BeginRecordWrite(wire.MaximumDataBytes)
		if err != nil || ticket == nil || !want(record) {
			t.Fatal("missing expected record", err)
		}
		if err := flow.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
	}
	expectNothing := func(cause string) {
		t.Helper()
		if _, ticket, err := flow.BeginRecordWrite(wire.MaximumDataBytes); err != nil || ticket != nil {
			t.Fatal(cause, err)
		}
	}
	for offset := uint64(0); offset < logicalQueueLimit; offset += uint64(len(block)) {
		value := wire.Data{AttachmentGeneration: 1, Offset: offset, Payload: block}
		if err := flow.AcceptRecord(wire.Record{Data: &value}); err != nil {
			t.Fatal(err)
		}
		expectRecord(func(record wire.Record) bool {
			return record.Acknowledgement != nil && record.Acknowledgement.Offset == offset+uint64(len(block))
		})
	}
	deferred := wire.Data{AttachmentGeneration: 1, Offset: logicalQueueLimit, Payload: block}
	if err := flow.AcceptRecord(wire.Record{Data: &deferred}); !errors.Is(err, ErrBackpressure) {
		t.Fatal("full unread queue did not defer the record", err)
	}
	expectNothing("deferred bytes were acknowledged before admission")
	closed := logicalQueueLimit + uint64(len(block))
	if err := flow.AcceptRecord(wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 1, Offset: closed + 1}}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("Terminal hid a deferred range", err)
	}
	expectNothing("refused Terminal changed the deferred state")
	if err := flow.AcceptRecord(wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 1, Offset: closed}}); err != nil {
		t.Fatal("Terminal behind deferred bytes refused", err)
	}
	if err := flow.AcceptRecord(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Offset: closed, Payload: []byte{1}}}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("fresh Data accepted after the peer's Terminal", err)
	}
	if flow.ReceiveDeferred() != len(block) || flow.DeliveryComplete() {
		t.Fatal("deferral was lost or completed delivery", flow.ReceiveDeferred())
	}

	body := make([]byte, logicalQueueLimit)
	if n, err := flow.Read(body); n != len(body) || err != nil || !bytes.Equal(body, bytes.Repeat(block, logicalQueueLimit/len(block))) {
		t.Fatal("queued bytes changed", n, err)
	}
	if flow.ReceiveDeferred() != 0 {
		t.Fatal("consumption did not admit the deferred record")
	}
	expectRecord(func(record wire.Record) bool {
		return record.Acknowledgement != nil && record.Acknowledgement.Terminal && record.Acknowledgement.Offset == closed
	})
	// The receipt took the turn after the last data ACK; the deferred bytes'
	// own acknowledgement follows it.
	expectRecord(func(record wire.Record) bool {
		return record.Acknowledgement != nil && !record.Acknowledgement.Terminal && record.Acknowledgement.Offset == closed
	})
	if n, err := flow.Read(body[:len(block)]); n != len(block) || err != nil || !bytes.Equal(body[:len(block)], block) {
		t.Fatal("deferred bytes were not delivered", n, err)
	}
	expectNothing("delivered bytes were acknowledged twice")
	if n, err := flow.Read(body); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatal("EOF did not follow the last deferred byte", n, err)
	}
}

// Recovery forgets a range that was never acknowledged: the peer replays it
// together with its Terminal on the next Attachment.
func TestDroppedDeferredBytesReturnToThePeerReplay(t *testing.T) {
	flow, err := New(1, 8<<20, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	block := bytes.Repeat([]byte{5}, wire.MaximumDataBytes)
	for offset := uint64(0); offset < logicalQueueLimit; offset += uint64(len(block)) {
		value := wire.Data{AttachmentGeneration: 1, Offset: offset, Payload: block}
		if err := flow.AcceptRecord(wire.Record{Data: &value}); err != nil {
			t.Fatal(err)
		}
		if _, ticket, err := flow.BeginRecordWrite(wire.MaximumDataBytes); err != nil || ticket == nil {
			t.Fatal("missing acknowledgement", err)
		} else if err := flow.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
	}
	deferred := wire.Data{AttachmentGeneration: 1, Offset: logicalQueueLimit, Payload: block}
	terminal := wire.Terminal{AttachmentGeneration: 1, Offset: logicalQueueLimit + uint64(len(block))}
	replay := wire.Continuity{AttachmentGeneration: 2, SendBase: 0, SendEnd: logicalQueueLimit + uint64(len(block)), ReceiveNext: 0}
	if err := flow.AcceptRecord(wire.Record{Terminal: &terminal}); !errors.Is(err, ErrIntegrity) {
		t.Fatal("Terminal skipped an undelivered range", err)
	}
	if err := flow.AcceptRecord(wire.Record{Data: &deferred}); !errors.Is(err, ErrBackpressure) {
		t.Fatal("full unread queue did not defer the record", err)
	}
	if err := flow.AcceptRecord(wire.Record{Terminal: &terminal}); err != nil {
		t.Fatal(err)
	}
	if err := flow.CheckReplacement(2, replay); !errors.Is(err, ErrIntegrity) {
		t.Fatal("replacement was prepared above deferred bytes", err)
	}

	flow.DropReceivePending()
	if flow.ReceiveDeferred() != 0 {
		t.Fatal("recovery retained the undelivered range")
	}
	if err := flow.CheckReplacement(2, replay); err != nil {
		t.Fatal("dropped range still blocked replacement", err)
	}
	body := make([]byte, logicalQueueLimit+len(block))
	for total := 0; total < logicalQueueLimit; {
		n, err := flow.Read(body[total:])
		if n == 0 || err != nil {
			t.Fatal("original queued bytes stalled", n, err)
		}
		total += n
	}
	if n, err := flow.Read(body); n != 0 || err != nil {
		t.Fatal("dropped Terminal still closed the direction", n, err)
	}
	if err := flow.AcceptRecord(wire.Record{Data: &deferred}); err != nil {
		t.Fatal("replayed deferred record refused", err)
	}
	if err := flow.AcceptRecord(wire.Record{Terminal: &terminal}); err != nil {
		t.Fatal("replayed Terminal refused", err)
	}
	flow.DropReceivePending() // Nothing is deferred: the authenticated close stays.
	if n, err := flow.Read(body); n != len(block) || err != nil || !bytes.Equal(body[:len(block)], block) {
		t.Fatal("replayed bytes were not delivered", n, err)
	}
	if n, err := flow.Read(body); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatal("second drop changed the delivered Terminal", n, err)
	}
}

func TestReceiveReadAheadBoundsOnePeerReplayWindow(t *testing.T) {
	if got := ReceiveReadAhead(false, wire.MaximumContinuousDataBytes); got != logicalQueueLimit+wire.MaximumContinuousDataBytes {
		t.Fatal("base read-ahead is not one window plus one record", got)
	}
	if got := ReceiveReadAhead(true, wire.MaximumContinuousDataBytes); got != expandedReplayBytes+wire.MaximumContinuousDataBytes {
		t.Fatal("expanded read-ahead is not one window plus one record", got)
	}
}
