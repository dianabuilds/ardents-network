package connection

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// Feed the real reader decision through the deferred Terminal. The fixture
// grants no Operation, Route or physical transport.
func deferredPeerTerminal(t *testing.T) (*Stream, wire.Data) {
	t.Helper()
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
	return stream, head
}

// Terminal fixes the offset immediately, its receipt waits for admission,
// and EOF waits for delivery.
func TestPeerTerminalStaysFinalBehindDeferredBytes(t *testing.T) {
	t.Run("cancel idle writer", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			stream, _ := deferredPeerTerminal(t)
			// The writer must sleep before its authority check. Hold the
			// original reader's return to distinguish cancellation from join.
			go stream.writeRecords(stream.records)
			synctest.Wait()
			select {
			case <-stream.records.writerDone:
				t.Fatal("idle writer entered commit")
			default:
			}
			stream.cancel()
			go stream.retire()
			synctest.Wait()
			select {
			case <-stream.records.writerDone:
			default:
				t.Fatal("canceled writer did not stop")
			}
			select {
			case <-stream.Done():
				t.Fatal("outcome before reader join")
			case <-stream.Joined():
				t.Fatal("joined before reader returned")
			default:
			}
			close(stream.records.readerDone)
			synctest.Wait()
			requireCanceledStreamOutcome(t, stream)
		})
	})
	const blockSize = wire.MaximumContinuousDataBytes
	stream, head := deferredPeerTerminal(t)
	state := stream.transfer
	defer state.Retire()
	closed := uint64(6 * blockSize)
	wait := stream.idleWriterChange(stream.records)
	if wait == nil {
		t.Fatal("deferred Terminal kept the writer awake")
	}
	// The ring has 16 KiB free. Consume just enough to leave one byte deferred.
	body := make([]byte, blockSize)
	prefix := int(closed) - (256 << 10) - 1
	if n, err := stream.readApplicationLocked(body[:prefix]); n != prefix || err != nil || state.ReceiveDeferred() != 1 {
		t.Fatal("partial admission", n, err)
	}
	select {
	case <-wait:
		t.Fatal("partial admission woke the writer")
	default:
	}
	if n, err := stream.readApplicationLocked(body[prefix : prefix+1]); n != 1 || err != nil {
		t.Fatal("last admission", n, err)
	}
	select {
	case <-wait:
	default:
		t.Fatal("last admission did not wake the writer")
	}
	got := bytes.Clone(body[:prefix+1])
	record, ticket, err := state.BeginRecordWrite(blockSize)
	if err != nil || ticket == nil || record.Acknowledgement == nil || !record.Acknowledgement.Terminal || record.Acknowledgement.Offset != closed {
		t.Fatal("peer Terminal did not make its receipt due", err)
	}
	if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}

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

// Once the deferred bytes enter the queue the peer can confirm their
// receipt, but a clean truncation still waits for Application delivery.
func TestCleanTailBehindDeferredBytesWaitsForTheirDelivery(t *testing.T) {
	const blockSize = wire.MaximumContinuousDataBytes
	stream := newDeferredStream(t, true, nil)
	state := stream.transfer
	defer state.Retire()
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
	for _, acknowledgement := range []wire.Acknowledgement{
		{AttachmentGeneration: generation, Offset: local},
		{AttachmentGeneration: generation, Offset: local, Terminal: true},
	} {
		if step := feed(t, stream, wire.Record{Acknowledgement: &acknowledgement}); step.err != nil || step.changed == nil {
			t.Fatal("peer control behind deferred bytes was refused or released the reader", step.err)
		}
	}
	finishTerminalRecord(t, state, true, true)
	if state.RecordWritePending() || state.PeerConfirmedTerminal() || state.ReceiveDeferred() != blockSize {
		t.Fatal("reverse progress acknowledged the deferred tail")
	}
	body := make([]byte, blockSize)
	if n, err := stream.readApplicationLocked(body); n != blockSize || err != nil || state.ReceiveDeferred() != 0 {
		t.Fatal("tail admission", n, err)
	}
	ack, ticket, err := state.BeginRecordWrite(blockSize)
	want := wire.Acknowledgement{AttachmentGeneration: generation, Offset: 6 * blockSize}
	if err != nil || ticket == nil || ack.Acknowledgement == nil || *ack.Acknowledgement != want {
		t.Fatal("missing final cumulative ACK", err)
	}
	if err := state.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	finishTerminalRecord(t, state, true, false)
	confirmation := wire.Acknowledgement{AttachmentGeneration: generation, Offset: 6 * blockSize, Terminal: true, TerminalConfirmation: true}
	if step := feed(t, stream, wire.Record{Acknowledgement: &confirmation}); step.err != nil || step.changed != nil {
		t.Fatal("peer confirmation after admission", step.err)
	}
	if !state.PeerConfirmedTerminal() || state.DeliveryComplete() {
		t.Fatal("fixture did not reach a confirmed Terminal above undelivered bytes")
	}
	stream.mu.Lock()
	tail := stream.readTailLocked(stream.records, io.EOF, 0, nil)
	stream.mu.Unlock()
	if tail.err != nil || tail.finished || tail.retire || tail.changed == nil || stream.recovery != nil {
		t.Fatal("clean tail behind deferred bytes did not wait for delivery", tail.err)
	}

	for remaining := 5 * blockSize; remaining != 0; {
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
