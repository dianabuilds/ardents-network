package connection

import (
	"bytes"
	"context"
	"errors"
	"io"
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
	stream.readRecords(previous, recordSource(false, previous.physical), stream.commitHandoff)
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

// The genuine record reader actor runs over a scripted physical input. Its
// commit checks local cancellation under the Stream lock. It grants no Operation, Route
// or TLS and isolates the loop's decode, commit and wait sequencing.
type recordReaderFixture struct {
	stream   *Stream
	records  *attachmentRecords
	locked   func(action func())
	offer    func(wire.Record)
	consumed func() int
	commits  func() int
	end      func()
}

func (fixture recordReaderFixture) recordsWait() bool {
	select {
	case <-fixture.records.readerDone:
		return false
	default:
		return true
	}
}

func newRecordReader(t *testing.T) recordReaderFixture {
	t.Helper()
	state, err := transfer.NewContinuous(initialAttachmentGeneration, 16<<20, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	// The owner's windows are reserved: both directions keep their base replay
	// window, where a peer's acknowledgements queue behind deferred Data.
	budget := &ReplayBudget{}
	for range replayWindowsPerOwner {
		budget.reserve()
	}
	stream := &Stream{transfer: state, ctx: ctx, cancel: cancel, continuous: true, replayBudget: budget}
	stream.self = stream
	records := &attachmentRecords{generation: initialAttachmentGeneration, readerDone: make(chan struct{}), writerDone: make(chan struct{})}
	stream.records = records
	return startRecordReader(t, stream)
}

func startRecordReader(t *testing.T, stream *Stream) recordReaderFixture {
	t.Helper()
	records := stream.records
	reader, writer := io.Pipe()
	committed := make(chan struct{}, 64)
	commits := 0
	commit := func(action func() error, delivery func()) error {
		stream.mu.Lock()
		commits++
		defer stream.mu.Unlock()
		if err := stream.ctx.Err(); err != nil {
			return err
		}
		if err := action(); err != nil {
			return err
		}
		delivery()
		return nil
	}
	go stream.readRecords(records, recordSource(true, reader), commit)
	// One peer writes its records in order; a record is consumed once the
	// actor's reader took its last byte off the wire.
	offered := make(chan []byte, 64)
	go func() {
		for encoded := range offered {
			if _, err := writer.Write(encoded); err != nil {
				return
			}
			committed <- struct{}{}
		}
	}()
	ended := false
	end := func() {
		if ended {
			return
		}
		ended = true
		close(offered)
		writer.Close()
	}
	// A failed assertion must not leave the bubble's actors blocked.
	t.Cleanup(func() {
		stream.mu.Lock()
		records.retiring = true
		stream.notifyLocked(recordReadReady)
		stream.mu.Unlock()
		end()
	})
	return recordReaderFixture{
		stream:  stream,
		records: records,
		locked: func(action func()) {
			stream.mu.Lock()
			defer stream.mu.Unlock()
			action()
		},
		offer: func(record wire.Record) {
			var encoded bytes.Buffer
			if err := wire.WriteContinuousRecord(&encoded, record); err != nil {
				t.Fatal(err)
			}
			offered <- encoded.Bytes()
		},
		commits: func() int {
			synctest.Wait()
			return commits
		},
		// Every record the actor consumed left the scripted wire.
		consumed: func() int {
			synctest.Wait()
			return len(committed)
		},
		end: end,
	}
}

// A full unread queue defers one Data record and the reader then leaves the
// wire untouched, as it always held the waiting record. Only a reverse write
// that lacks replay space makes it decode the acknowledgements behind that
// record.
func TestRecordReaderDecodesBehindDeferredDataOnlyForAcknowledgementDemand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newRecordReader(t)
		stream := fixture.stream
		const blockSize = wire.MaximumContinuousDataBytes
		block := uniformBlock(blockSize)
		data := func(n int) wire.Record {
			return wire.Record{Data: &wire.Data{AttachmentGeneration: initialAttachmentGeneration, Offset: uint64(n * blockSize), Payload: block}}
		}
		ack := func(blocks int) wire.Record {
			return wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: initialAttachmentGeneration, Offset: uint64(blocks * blockSize)}}
		}
		for n := range 5 {
			fixture.offer(data(n))
		}
		if got := fixture.consumed(); got != 5 {
			t.Fatal("the reader did not decode the queued Data records", got)
		}
		fixture.offer(data(5))
		if got := fixture.consumed(); got != 6 {
			t.Fatal("the reader did not decode the record the full queue deferred", got)
		}
		// One acknowledgement is owed for the five admitted records.
		fixture.locked(func() {
			if stream.transfer.ReceiveDeferred() != blockSize {
				t.Fatal("the full unread queue did not defer the sixth Data record")
			}
			record, ticket, err := stream.transfer.BeginRecordWrite(blockSize)
			if err != nil || ticket == nil || record.Acknowledgement == nil || record.Acknowledgement.Offset != 5*blockSize {
				t.Fatal("missing acknowledgement of the admitted Data", err)
			}
			if err := stream.transfer.FinishRecordWrite(ticket, nil); err != nil {
				t.Fatal(err)
			}
		})

		// Without a waiting reverse write nothing behind the record is read.
		fixture.offer(ack(2))
		if got := fixture.consumed(); got != 6 {
			t.Fatal("the reader decoded past the deferred Data record without acknowledgement demand", got)
		}

		// Five sent blocks exhaust the reverse direction's replay window.
		fixture.locked(func() {
			for range 5 {
				if err := stream.transfer.Write(block); err != nil {
					t.Fatal(err)
				}
				_, ticket, err := stream.transfer.BeginRecordWrite(blockSize)
				if err != nil || ticket == nil {
					t.Fatal("begin physical Data write", err)
				}
				if err := stream.transfer.FinishRecordWrite(ticket, nil); err != nil {
					t.Fatal(err)
				}
			}
		})
		wait, _ := stream.blockedWriteChange(blockSize)
		if wait == nil {
			t.Fatal("expected the exhausted replay window to block the reverse write")
		}
		if got := fixture.consumed(); got != 7 {
			t.Fatal("acknowledgement demand did not make the reader decode the peer's ACK", got)
		}
		select {
		case <-wait:
		default:
			t.Fatal("the peer's acknowledgement behind the deferred Data record did not release the reverse write")
		}
		fixture.locked(func() {
			// Two of the five sent blocks were acknowledged behind the
			// deferred Data record, without a local Application read.
			if _, replay := stream.transfer.SendSpace(); replay != 256<<10-3*blockSize {
				t.Fatal("the acknowledgement behind the deferred Data record was not applied", replay)
			}
			// The bytes admitted before the hold were acknowledged once: the
			// wakeup left no further record for them.
			if _, ticket, err := stream.transfer.BeginRecordWrite(blockSize); err != nil || ticket != nil {
				t.Fatal("the wakeup behind the handled record produced a spurious record", err)
			}
		})

		// The read begun under that demand takes one more record off the wire:
		// an acknowledgement there is never delayed either. The reader then
		// holds again, and the next Data record stays on the wire.
		stream.acknowledgementDemandEnded()
		fixture.offer(ack(2))
		if got := fixture.consumed(); got != 8 {
			t.Fatal("an acknowledgement was delayed behind deferred Data", got)
		}
		fixture.offer(data(6))
		if got := fixture.consumed(); got != 8 {
			t.Fatal("the reader kept decoding after the reverse write returned", got)
		}

		// Application consumption admits the deferred record and wakes the reader.
		body := make([]byte, blockSize)
		fixture.locked(func() {
			for range 5 {
				if n, err := stream.readApplicationLocked(body); n != blockSize || err != nil {
					t.Fatal("queued bytes were not delivered", n, err)
				}
			}
			if stream.transfer.ReceiveDeferred() != 0 {
				t.Fatal("consumption did not admit the deferred Data record")
			}
		})
		if got := fixture.consumed(); got != 9 || !fixture.recordsWait() {
			t.Fatal("the reader did not resume after Application consumption", got)
		}

		// The physical end of this Attachment ends its reader with that cause.
		fixture.end()
		synctest.Wait()
		fixture.locked(func() {
			if !stream.closing {
				t.Fatal("the reader's end did not seal retirement")
			}
		})
		select {
		case <-fixture.records.readerDone:
			if !errors.Is(fixture.records.readerResult, io.EOF) {
				t.Fatal("the reader lost the physical end", fixture.records.readerResult)
			}
		default:
			t.Fatal("the reader actor did not finish")
		}
	})
}

// Let the actual reader finish each wakeup before the next partial read.
// The fixture counts entries into its lock-only commit, including rechecks.
func TestDeferredReadWakeups(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newRecordReader(t)
		stream := f.stream
		const size = wire.MaximumContinuousDataBytes
		const capacity = 256 << 10
		const chunk = 4 << 10
		offer := func(offset, length int) {
			f.offer(wire.Record{Data: &wire.Data{AttachmentGeneration: initialAttachmentGeneration, Offset: uint64(offset), Payload: uniformBlock(length)}})
		}
		// Leave 48 KiB unacknowledged so the next 64 KiB ACK becomes
		// due during the partial reads, before the reader can resume.
		for i := 0; i < capacity-size; i += size {
			offer(i, min(size, capacity-size-i))
		}
		synctest.Wait()
		f.locked(func() {
			record, ticket, err := stream.transfer.BeginRecordWrite(size)
			if err != nil || ticket == nil || record.Acknowledgement == nil || record.Acknowledgement.Offset != capacity-size {
				t.Fatal("initial ACK", err)
			}
			if err := stream.transfer.FinishRecordWrite(ticket, nil); err != nil {
				t.Fatal(err)
			}
		})
		offer(capacity-size, size)
		offer(capacity, size)
		offer(capacity+size, 1)
		if f.consumed() != 7 || stream.transfer.ReceiveDeferred() != size {
			t.Fatal("expected one full record deferred")
		}
		start := f.commits()
		wakes := 0
		body := make([]byte, chunk)
		for i := range size / chunk {
			var reader, writer <-chan struct{}
			f.locked(func() {
				reader = stream.changed[recordReadReady]
				writer = stream.changeLocked(recordWriteReady)
				n, err := stream.readApplicationLocked(body)
				if n != chunk || err != nil {
					t.Fatal(n, err)
				}
			})
			synctest.Wait()
			select {
			case <-reader:
				wakes++
			default:
			}
			if (i+1)*chunk == (64<<10)-size {
				select {
				case <-writer:
				default:
					t.Fatal("partial read lost the writer's ACK notification")
				}
			}
			if i+1 < size/chunk && f.consumed() != 7 {
				t.Fatal("premature decode")
			}
		}
		t.Logf("wakes=%d reader commits=%d consumed=%d", wakes, f.commits()-start, f.consumed())
		if wakes != 1 || f.commits()-start != 2 || f.consumed() != 8 {
			t.Error("expected one wake, one recheck and one new record")
		}
	})
}
