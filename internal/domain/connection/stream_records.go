package connection

import (
	"errors"
	"io"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/recordio"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// attachmentRecords retains the two exact physical record actors together.
// A later Attachment needs its own actors and completion channels; waiting on
// this owner cannot accidentally include a replacement or omit the old writer.
// Only OpenStream constructs the initial owner from sealed authentication.
type attachmentRecords struct {
	generation                 uint64
	physical                   attachmentIO
	readerDone, writerDone     chan struct{}
	retiring                   bool // Stream.mu seals both actors before interruption.
	retired, replaced          chan struct{}
	recoveryCause              error // First trigger, assigned under Stream.mu.
	readerResult, writerResult error // Each actor publishes before its done channel.
}

// Each physical generation has one owner for both actors, their actual
// results and their completion barriers. Never copy it into a new service.
func newAttachmentRecords(generation uint64, physical attachmentIO) *attachmentRecords {
	return &attachmentRecords{generation: generation, physical: physical,
		readerDone: make(chan struct{}), writerDone: make(chan struct{}),
		retired: make(chan struct{}), replaced: make(chan struct{})}
}

func (records *attachmentRecords) join() error {
	if records != nil {
		<-records.readerDone
		<-records.writerDone
		return errors.Join(records.readerResult, records.writerResult)
	}
	return nil
}

// recordSource selects the framing of one Attachment's physical input.
func recordSource(continuous bool, physical io.Reader) *recordio.StreamReader {
	if continuous {
		return recordio.NewContinuousStreamReader(physical)
	}
	return recordio.NewStreamReader(physical)
}

// One parser retains the current Attachment. A full unread queue keeps the
// record's fresh bytes as its deferred range. The inner loop then waits, or
// decodes further only while an Application write awaits acknowledgements and
// that range stays within one peer replay window. Every effect and every wait
// cross commit, the Stream's original-owner barrier.
func (stream *Stream) readRecords(records *attachmentRecords, input *recordio.StreamReader, commit func(func() error, func()) error) {
	var result error
	defer func() { records.readerResult = result; close(records.readerDone) }()
	defer input.Discard()
	for {
		decoded, received, readErr := input.ReadRecord()
		record := wire.Record{Data: decoded.Data, Acknowledgement: decoded.Acknowledgement, Terminal: decoded.Terminal}
		result = readErr
		// The decoded clean CLOSE is an immutable fact of this exact child,
		// not logical authority. Observe it outside the consumer state lock;
		// commit still matches the same records and complete Terminal state.
		peerCloseErr := errIntegrity
		if terminalTruncation(readErr, received) {
			peerCloseErr = records.physical.decodedPeerClose()
		}
		handled := false
		for {
			var step readStep
			err := commit(func() error {
				if records.retiring {
					step.finished = true
					return nil
				}
				if stream.records != records || stream.transfer.Generation() != records.generation {
					return errIntegrity
				}
				if readErr != nil {
					step = stream.readTailLocked(records, readErr, received, peerCloseErr)
					return step.err
				}
				if handled {
					step = stream.readBehindLocked()
					return nil
				}
				handled = true
				step = stream.readRecordLocked(record)
				return step.err
			}, func() {
				if step.retire {
					stream.sealRetirementLocked(nil)
				}
			})
			if err != nil {
				result = errors.Join(readErr, err)
				stream.failRecord(records, result)
				return
			}
			if step.retire {
				result = nil // The authenticated Terminal authorized retirement.
			}
			if step.finished {
				return
			}
			if step.changed == nil {
				break
			}
			stream.waitChange(step.changed)
		}
	}
}

func (stream *Stream) failRecord(records *attachmentRecords, cause error) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.closing || records.retiring {
		return
	}
	if stream.records != records {
		cause = errors.Join(errIntegrity, cause)
	}
	stream.sealRetirementLocked(cause)
}

func (stream *Stream) acceptRecordLocked(record wire.Record) error {
	if stream.settled && record.Data != nil {
		return errIntegrity
	}
	before := stream.transfer.ReplayOffsets()
	unsent, replay := stream.transfer.SendSpace()
	if err := stream.transfer.AcceptRecord(record); err != nil {
		return err
	}
	after := stream.transfer.ReplayOffsets()
	if after.ReceiveNext != before.ReceiveNext || record.Terminal != nil {
		stream.notifyLocked(applicationReadReady)
	}
	stream.notifySendSpaceLocked(unsent, replay)
	if stream.transfer.RecordWritePending() {
		stream.notifyLocked(recordWriteReady)
	}
	return nil
}

// attachmentRecordWriter owns the two private Data buffers for one physical
// actor. The buffers never follow the logical Stream to a replacement.
type attachmentRecordWriter struct {
	snapshot   transfer.DataSnapshot
	envelope   []byte
	dataLimit  int
	continuous bool
}

func (writer *attachmentRecordWriter) write(physical io.Writer, record wire.Record) error {
	if record.Data != nil {
		return wire.WriteDataRecord(physical, record, writer.dataLimit, &writer.envelope)
	}
	if writer.continuous {
		return wire.WriteContinuousRecord(physical, record)
	}
	return wire.Write(physical, record)
}

func (writer *attachmentRecordWriter) finish(records *attachmentRecords, result error) {
	writer.snapshot.Discard()
	clear(writer.envelope)
	writer.envelope = nil
	records.writerResult = result
	close(records.writerDone)
}

// One serialized writer sends accepted Data before its Terminal. ACK serials
// retain acknowledgements queued while another physical write is in flight.
func (stream *Stream) writeRecords(records *attachmentRecords) {
	var result error
	writer := attachmentRecordWriter{continuous: stream.continuous}
	defer func() { writer.finish(records, result) }()
	writer.dataLimit = records.physical.dataWriteLimit()
	if stream.continuous {
		writer.dataLimit = wire.MaximumContinuousDataBytes
	}
	for {
		if changed := stream.idleWriterChange(records); changed != nil {
			stream.waitChange(changed)
			continue
		}
		var record wire.Record
		var ticket *transfer.RecordWrite
		var changed <-chan struct{}
		finished := false
		err := stream.commit(func() error {
			if records.retiring {
				finished = true
				return nil
			}
			if stream.records != records || stream.transfer.Generation() != records.generation {
				return errIntegrity
			}
			var err error
			record, ticket, err = stream.transfer.BeginRecordWriteInto(writer.dataLimit, &writer.snapshot)
			if ticket == nil && err == nil {
				changed = stream.changeLocked(recordWriteReady)
			}
			return err
		})
		if err != nil {
			result = err
			stream.failRecord(records, err)
			return
		}
		if finished {
			return
		}
		if changed != nil {
			stream.waitChange(changed)
			continue
		}
		var writeErr error
		if writer.continuous && (record.Terminal != nil || record.Acknowledgement != nil && record.Acknowledgement.Terminal) {
			writeErr = ticket.WriteContinuous(stream.ctx, records.physical, record)
		} else {
			writeErr = writer.write(records.physical, record)
		}
		result = writeErr
		err = stream.commit(func() error {
			var finishErr error
			finished, finishErr = stream.finishRecordWriteLocked(records, ticket, record, writeErr)
			return finishErr
		})
		if err != nil {
			result = errors.Join(writeErr, err)
			stream.failRecord(records, result)
			return
		}
		if finished {
			return
		}
	}
}

func (stream *Stream) finishRecordWriteLocked(records *attachmentRecords, ticket *transfer.RecordWrite, record wire.Record, writeErr error) (bool, error) {
	if stream.records != records || stream.transfer.Generation() != records.generation {
		return false, errors.Join(errIntegrity, writeErr)
	}
	before := stream.transfer.Progress()
	unsent, replay := stream.transfer.SendSpace()
	err := stream.transfer.FinishRecordWrite(ticket, writeErr)
	if records.retiring {
		return true, nil
	}
	if err != nil {
		if !errors.Is(err, wire.ErrInvalidRecord) && (stream.publisherRoute != nil || stream.initiatorRoute != nil) {
			if recoveryErr := stream.startRecoveryLocked(records, err); recoveryErr != nil {
				return false, errors.Join(err, recoveryErr)
			}
			return true, nil
		}
		return false, err
	}
	stream.notifySendSpaceLocked(unsent, replay)
	stream.noteRecordProgressLocked(before)
	if record.Terminal != nil || record.Acknowledgement != nil && record.Acknowledgement.Terminal {
		stream.notifyLocked(recordReadReady)
	}
	return false, nil
}

func (stream *Stream) notifySendSpaceLocked(unsent, replay uint64) {
	nextUnsent, nextReplay := stream.transfer.SendSpace()
	// An ACK can make the base sufficient even while the writer is still
	// checking authority. Pass on any unused grant as soon as that happens.
	if r := stream.request; r != nil && nextReplay >= r.size {
		stream.withdrawReplayLocked()
	}
	if nextUnsent > unsent || nextReplay > replay {
		stream.notifyLocked(applicationWriteReady)
	}
}

// Merely waiting for work has no byte or control effect. Check readiness under
// the same lock as notification, then observe authority at the original write
// boundary. Retirement and generation changes still enter that path.
func (stream *Stream) idleWriterChange(records *attachmentRecords) <-chan struct{} {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if records.retiring || stream.records != records ||
		stream.ctx.Err() != nil || stream.transfer.Generation() != records.generation || stream.transfer.RecordWritePending() {
		return nil
	}
	return stream.changeLocked(recordWriteReady)
}

// Matching replay and repeated ACKs cannot renew the progress anchor. Only
// changed authenticated byte/control facts do; an active episode stays fixed.
func (stream *Stream) noteRecordProgressLocked(before transfer.Progress) {
	if before == stream.transfer.Progress() || stream.checkLocked() != nil {
		return
	}
	at := time.Now()
	stream.lastProgress = at
	if stream.recovery != nil {
		stream.recovery.Progress(at)
	}
}
