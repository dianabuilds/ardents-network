package connection

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestIdleWriterDistinguishesReadinessFromRetirement(t *testing.T) {
	state, err := transfer.NewContinuous(1, 1<<20, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	original := &attachmentRecords{generation: 1}
	stream := &Stream{ctx: t.Context(), transfer: state, records: original}
	waiting := stream.idleWriterChange(original)
	if waiting == nil {
		t.Fatal("idle writer requested a full observation")
	}
	if err := state.Write([]byte("output")); err != nil {
		t.Fatal(err)
	}
	stream.notifyLocked(recordWriteReady)
	select {
	case <-waiting:
	default:
		t.Fatal("new output did not notify the idle writer")
	}
	if stream.idleWriterChange(original) != nil {
		t.Fatal("eligible output waited instead of reaching the original fence")
	}
	if stream.idleWriterChange(&attachmentRecords{generation: 1}) != nil {
		t.Fatal("a foreign actor waited instead of reaching stale-owner refusal")
	}
}

// Local cancellation precedes the interrupted actor's return, even if the
// lifetime watcher has not yet acquired Stream state. Raw actor results and
// lower physical cleanup remain independently retained; this grants no success.
func TestCanceledStreamRetainsCauseBeforeLateRecordFailure(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		stream := &Stream{ctx: ctx, cancel: cancel}
		records := &attachmentRecords{}
		stream.records = records
		late := errors.New("original interrupted record result")
		if canceled {
			cancel()
		}
		stream.failRecord(records, late)
		if canceled {
			if stream.failure != context.Canceled {
				t.Fatal("late record replaced original cancellation", stream.failure)
			}
		} else if stream.failure != late {
			t.Fatal("live original record failure was discarded", stream.failure)
		}
		stream.failRecord(records, errors.New("later actor failure"))
		if canceled && stream.failure != context.Canceled || !canceled && stream.failure != late {
			t.Fatal("later actor replaced retained first cause", stream.failure)
		}
		cancel()
	}
}

// These physical actor fixtures grant no Operation, Service or authenticated
// stream. They isolate joining and stale-generation refusal before any I/O.
func TestAttachmentRecordsJoinBothOriginalActors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		records := &attachmentRecords{readerDone: make(chan struct{}), writerDone: make(chan struct{})}
		sibling := &attachmentRecords{readerDone: make(chan struct{}), writerDone: make(chan struct{})}
		joined := make(chan struct{})
		readerFailure, writerFailure := errors.New("original reader failure"), errors.New("late original writer failure")
		var result error
		go func() { result = records.join(); close(joined) }()
		records.readerResult = readerFailure
		close(records.readerDone)
		close(sibling.readerDone)
		close(sibling.writerDone)
		synctest.Wait()
		select {
		case <-joined:
			t.Fatal("sibling retirement substituted for original writer join")
		default:
		}
		records.writerResult = writerFailure
		close(records.writerDone)
		synctest.Wait()
		select {
		case <-joined:
			if !errors.Is(result, readerFailure) || !errors.Is(result, writerFailure) {
				t.Fatal("original actor join lost reader or late writer result", result)
			}
		default:
			t.Fatal("both original actors finished without releasing join")
		}
	})
}

func TestStaleAttachmentWriterCannotChangeCurrentLedgers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	flow, err := transfer.New(2, 7, 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := flow.Write([]byte("pending")); err != nil {
		t.Fatal(err)
	}
	before := flow.Progress()
	stream := &Stream{ctx: ctx, cancel: cancel, transfer: flow}
	current := &attachmentRecords{generation: 2}
	stream.records = current
	stale := &attachmentRecords{generation: 1, writerDone: make(chan struct{})}
	stream.writeRecords(stale)
	if !errors.Is(stream.failure, errIntegrity) || flow.ReplayOffsets().SendEnd != 7 || flow.Progress() != before || flow.Generation() != 2 || stream.records != current {
		t.Fatal("stale physical writer changed replacement state", stream.failure)
	}
	select {
	case <-stale.writerDone:
		if !errors.Is(stale.writerResult, errIntegrity) {
			t.Fatal("stale writer discarded its own refusal", stale.writerResult)
		}
	default:
		t.Fatal("stale writer did not finish its original actor")
	}
}

// A joined replacement has already sealed its previous actors. Their late
// return cannot turn the current logical stream into an integrity failure.
func TestRetiringAttachmentWriterCannotFailReplacement(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	flow, err := transfer.New(2, 7, 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := flow.Write([]byte("pending")); err != nil {
		t.Fatal(err)
	}
	before := flow.Progress()
	stream := &Stream{ctx: ctx, cancel: cancel, transfer: flow}
	current := &attachmentRecords{generation: 2}
	stream.records = current
	previous := &attachmentRecords{generation: 1, retiring: true, writerDone: make(chan struct{})}
	stream.writeRecords(previous)
	if stream.failure != nil || ctx.Err() != nil || flow.ReplayOffsets().SendEnd != 7 || flow.Progress() != before || stream.records != current {
		t.Fatal("retiring original actor failed or changed its replacement", stream.failure)
	}
	select {
	case <-previous.writerDone:
		if !errors.Is(previous.writerResult, errIntegrity) {
			t.Fatal("retired writer discarded its own refusal", previous.writerResult)
		}
	default:
		t.Fatal("retiring writer did not join its original actor")
	}
}

// An incomplete original physical owner must refuse before transport I/O.
// Retirement suppresses its effect on a replacement, not its retained result.
func TestRetiringAttachmentReaderRetainsOriginalRefusal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := &attachmentRecords{generation: 2}
	stream := &Stream{ctx: ctx, cancel: cancel, records: current}
	previous := &attachmentRecords{generation: 1, retiring: true, readerDone: make(chan struct{})}
	stream.readRecords(previous)
	<-previous.readerDone
	if !errors.Is(previous.readerResult, errIntegrity) {
		t.Fatal("retired reader discarded its own refusal", previous.readerResult)
	}
	if stream.failure != nil || ctx.Err() != nil || stream.records != current {
		t.Fatal("retired reader failed or replaced the current stream", stream.failure)
	}
}

// Waiting happens after the original state/Route barriers have been released.
// Capturing a notification before unlock must not lose an intervening effect;
// cancellation must release a waiter even without another byte/control effect.
func TestStreamChangeWaitRetainsWakeupAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		stream := &Stream{ctx: ctx, cancel: cancel}
		stream.mu.Lock()
		before := stream.changeLocked(applicationReadReady)
		stream.signalLocked()
		after := stream.changeLocked(applicationReadReady)
		stream.mu.Unlock()
		stream.waitChange(before)
		returned := make(chan struct{})
		go func() { stream.waitChange(after); close(returned) }()
		synctest.Wait()
		select {
		case <-returned:
			t.Fatal("new notification inherited the preceding effect")
		default:
		}
		cancel()
		synctest.Wait()
		select {
		case <-returned:
		default:
			t.Fatal("cancellation left the original change waiter blocked")
		}
	})
}

func TestAcceptedRecordsWakeOnlyRelevantWaiters(t *testing.T) {
	flow, err := transfer.New(1, 64, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err := flow.Write([]byte("send")); err != nil {
		t.Fatal(err)
	}
	_, written, err := flow.BeginRecordWrite(wire.MaximumDataBytes)
	if err != nil || written == nil {
		t.Fatal("original writer did not select its data", err)
	}
	if err := flow.FinishRecordWrite(written, nil); err != nil {
		t.Fatal(err)
	}
	stream := &Stream{transfer: flow}
	read := stream.changeLocked(applicationReadReady)
	write := stream.changeLocked(applicationWriteReady)
	recordRead := stream.changeLocked(recordReadReady)
	recordWrite := stream.changeLocked(recordWriteReady)
	woke := func(event <-chan struct{}) bool {
		select {
		case <-event:
			return true
		default:
			return false
		}
	}
	if err := stream.acceptRecordLocked(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Payload: []byte("received")}}); err != nil {
		t.Fatal(err)
	}
	if !woke(read) || !woke(recordWrite) || woke(write) || woke(recordRead) {
		t.Fatal("inbound Data woke a waiter unrelated to delivery or acknowledgement")
	}
	read = stream.changeLocked(applicationReadReady)
	ack := wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1, Offset: 4}}
	if err := stream.acceptRecordLocked(ack); err != nil {
		t.Fatal(err)
	}
	if !woke(write) || woke(read) || woke(recordRead) {
		t.Fatal("an acknowledgement woke a waiter unrelated to replay capacity")
	}
	write = stream.changeLocked(applicationWriteReady)
	if err := stream.acceptRecordLocked(ack); err != nil {
		t.Fatal(err)
	}
	if woke(write) {
		t.Fatal("a repeated acknowledgement invented replay capacity")
	}
	stream.signalLocked()
	if !woke(read) || !woke(write) || !woke(recordRead) {
		t.Fatal("retirement failed to wake an original waiter")
	}
}
