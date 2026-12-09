package transfer

import (
	"bytes"
	"errors"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestMeasuredReplayAndUnreadQueuesPreserveBytesAcrossReplacement(t *testing.T) {
	capture, err := measurement.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer capture.Stop()
	sender, err := newSendLedger(1, 32)
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := newReceiveLedger(1, 32)
	if err != nil {
		t.Fatal(err)
	}
	current := func(id runtimeevent.Instrument) uint64 { return measuredQueue(t, capture, id) }
	if err := sender.accept([]byte("secret")); err != nil {
		t.Fatal(err)
	}
	if current(runtimeevent.ConnectionUnsentBytes) != 6 {
		t.Fatal("accepted bytes did not enter the Application queue")
	}
	_, ticket, err := sender.beginWrite(wire.MaximumDataBytes, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sender.finishWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	if current(runtimeevent.ConnectionUnsentBytes) != 0 || current(runtimeevent.ConnectionSendBytes) != 6 {
		t.Fatal("sent bytes left Application queue and belong to replay until peer receipt")
	}
	if err := sender.replace(2, 2); err != nil {
		t.Fatal(err)
	}
	if current(runtimeevent.ConnectionSendBytes) != 4 {
		t.Fatal("replacement erased replay queue")
	}
	value := wire.Data{AttachmentGeneration: 1, Offset: 0, Payload: []byte("secret")}
	if err := receiver.accept(value); err != nil {
		t.Fatal(err)
	}
	if err := receiver.accept(value); err != nil {
		t.Fatal("duplicate refused", err)
	}
	if current(runtimeevent.ConnectionReceiveBytes) != 6 {
		t.Fatal("duplicate changed unread bytes")
	}
	data := make([]byte, 2)
	if n, err := receiver.read(data); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	if current(runtimeevent.ConnectionReceiveBytes) != 4 {
		t.Fatal("read cursor not reflected")
	}
}

func TestRejectedReplacementDoesNotTrimMeasuredReplay(t *testing.T) {
	capture, err := measurement.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer capture.Stop()
	state, err := New(1, 8, 8)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	_, ticket, err := state.BeginRecordWrite(wire.MaximumDataBytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	if next, err := state.PrepareReplacement(2, wire.Continuity{ReceiveNext: 2, SendBase: 1, SendEnd: 1}); err == nil || next != nil {
		t.Fatal("invalid peer range passed replacement preparation", err)
	}
	spec, _ := runtimeevent.ConnectionSendBytes.Spec()
	assertReplay := func(want uint64) {
		t.Helper()
		capture.Sample()
		for _, value := range capture.Latest().Values {
			if value.Name == spec.Name && value.Available && value.Current == want {
				return
			}
		}
		t.Fatalf("measured send queue differs from original retained bytes, want %d", want)
	}
	assertReplay(7)
	next, err := state.PrepareReplacement(2, wire.Continuity{ReceiveNext: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertReplay(7)
	next.Commit()
	assertReplay(5)
}

// A deferred byte is receive retention from its deferral. The gauge counts it
// once, whether it is later admitted, consumed, dropped for replay or retired.
func TestMeasuredReceiveQueueCountsDeferredBytesFromDeferral(t *testing.T) {
	capture, err := measurement.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer capture.Stop()
	ledger, err := newReceiveLedger(1, logicalQueueLimit+2*wire.MaximumDataBytes)
	if err != nil {
		t.Fatal(err)
	}
	block := bytes.Repeat([]byte{9}, wire.MaximumDataBytes)
	receive := func() uint64 { return measuredQueue(t, capture, runtimeevent.ConnectionReceiveBytes) }
	for offset := uint64(0); offset < logicalQueueLimit; offset += uint64(len(block)) {
		if err := ledger.accept(wire.Data{AttachmentGeneration: 1, Offset: offset, Payload: block}); err != nil {
			t.Fatal(err)
		}
	}
	if receive() != logicalQueueLimit {
		t.Fatal("queued bytes were not measured", receive())
	}
	deferred := wire.Data{AttachmentGeneration: 1, Offset: logicalQueueLimit, Payload: block}
	if err := ledger.accept(deferred); !errors.Is(err, ErrBackpressure) {
		t.Fatal("full unread queue did not defer the record", err)
	}
	if receive() != logicalQueueLimit+uint64(len(block)) {
		t.Fatal("deferred bytes were not measured as receive retention", receive())
	}
	body := make([]byte, len(block))
	if n, err := ledger.read(body); n != len(body) || err != nil || !bytes.Equal(body, block) {
		t.Fatal("deferred bytes were not delivered", n, err)
	}
	if receive() != logicalQueueLimit {
		t.Fatal("admitted deferred bytes were counted twice, or consumption was not measured", receive())
	}
	second := wire.Data{AttachmentGeneration: 1, Offset: logicalQueueLimit + uint64(len(block)), Payload: block}
	if err := ledger.accept(second); !errors.Is(err, ErrBackpressure) {
		t.Fatal("full unread queue did not defer the second record", err)
	}
	if receive() != logicalQueueLimit+uint64(len(block)) {
		t.Fatal("second deferred record was not measured", receive())
	}
	ledger.dropPending()
	if receive() != logicalQueueLimit {
		t.Fatal("dropped range stayed in the receive gauge", receive())
	}
	ledger.retireObservation()
	if receive() != 0 {
		t.Fatal("retirement left receive retention measured", receive())
	}
}

func measuredQueue(t *testing.T, capture *measurement.Capture, id runtimeevent.Instrument) uint64 {
	t.Helper()
	capture.Sample()
	spec, _ := id.Spec()
	for _, v := range capture.Latest().Values {
		if v.Name == spec.Name {
			if !v.Available {
				t.Fatal(v)
			}
			return v.Current
		}
	}
	t.Fatal("queue unobserved")
	return 0
}
