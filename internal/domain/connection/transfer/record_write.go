package transfer

import (
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// RecordWrite is the state retained while the original actor writes one record.
type RecordWrite struct {
	self       *RecordWrite
	owner      *State
	data       *dataWrite
	control    *terminalWrite
	ackSerial  uint64
	ackOffset  uint64
	generation uint64
	consumed   bool
	started    bool
}

// DataSnapshot belongs to one physical writer. Its borrowed Data is valid
// until that writer begins another Data record or discards the snapshot.
// The snapshot stores Data in the payload span of its private wire envelope.
type DataSnapshot struct {
	record wire.Data
	buffer []byte
}

// Discard clears the complete buffer after the last original write returns.
func (snapshot *DataSnapshot) Discard() {
	clear(snapshot.buffer)
	*snapshot = DataSnapshot{}
}

// WriteData uses the original snapshot through synchronous physical output.
func (snapshot *DataSnapshot) WriteData(physical io.Writer, record wire.Record, dataLimit int) error {
	return wire.WriteDataRecord(physical, record, dataLimit, &snapshot.buffer)
}

func (snapshot *DataSnapshot) copyData(generation, offset uint64, dataLimit int, first, second []byte) *wire.Data {
	size := len(first) + len(second)
	var record *wire.Data
	var payload []byte
	if snapshot == nil {
		record = new(wire.Data)
		payload = make([]byte, size)
	} else {
		envelopeSize := wire.DataEnvelopeOverhead + dataLimit
		if len(snapshot.buffer) != envelopeSize {
			snapshot.buffer = make([]byte, envelopeSize)
		}
		record = &snapshot.record
		body := snapshot.buffer[wire.DataEnvelopeOverhead:]
		payload = body[:size:size]
	}
	copy(payload, first)
	copy(payload[len(first):], second)
	*record = wire.Data{AttachmentGeneration: generation, Offset: offset, Payload: payload}
	return record
}

// DataDrained reports local Data completion on the current Attachment.
// The caller serializes the writer and handles I/O failure and replacement.
// This does not prove a peer receipt, settlement or physical retirement.
func (s *State) DataDrained() bool {
	return s.InputClosed() && s.send.active == nil && s.send.next == s.send.end
}

// RecordWritePending reports work for the original writer without acquiring a
// ticket or exposing bytes. Match terminalExchange.beginWrite so a deferred
// receipt alone cannot wake the writer or suppress a reverse confirmation.
func (s *State) RecordWritePending() bool {
	terminal := s.terminal
	return s.installationACKPending || s.send.next != s.send.end || s.dataAcknowledgementDue() || terminal.active != nil ||
		terminal.localClosed && !terminal.terminalWritten ||
		terminal.remoteTerminalCurrent && !terminal.receiptWritten && s.receive.pendingSize == 0 && s.receive.next == terminal.remoteOffset ||
		terminal.receiptReceived && !terminal.confirmationWritten
}

func (s *State) dataAcknowledgementDue() bool {
	return s.ackWritten != s.ackSerial &&
		(s.receive.terminal || s.receive.next-s.acknowledged >= s.ackBatchBytes)
}

// BeginRecordWrite chooses the next ACK, Data or Terminal control record.
// The returned Data owns its payload.
func (s *State) BeginRecordWrite(dataLimit int) (wire.Record, *RecordWrite, error) {
	return s.beginRecordWrite(dataLimit, nil)
}

// BeginRecordWriteInto copies Data into the writer's snapshot under the
// caller's Stream lock. The caller finishes the original write before reusing
// the snapshot and discards it when the actor exits. A nil snapshot gives Data
// its own payload.
//
// An ACK cannot take two consecutive turns ahead of queued Data or Terminal.
// A continuously receiving direction must still let the other direction send.
func (s *State) BeginRecordWriteInto(dataLimit int, snapshot *DataSnapshot) (wire.Record, *RecordWrite, error) {
	if s.send.next == s.send.end {
		return s.BeginRecordWrite(dataLimit)
	}
	return s.beginRecordWrite(dataLimit, snapshot)
}

func (s *State) beginRecordWrite(dataLimit int, snapshot *DataSnapshot) (wire.Record, *RecordWrite, error) {
	ticket := &RecordWrite{owner: s, generation: s.Generation()}
	ticket.self = ticket
	if s.installationACKPending {
		// Echo exactly the offset in Continuity, even if more Data has arrived.
		ticket.ackSerial, ticket.ackOffset = s.ackWritten, s.acknowledged
		return wire.Record{Acknowledgement: &wire.Acknowledgement{
			AttachmentGeneration: ticket.generation, Offset: ticket.ackOffset,
		}}, ticket, nil
	}
	ackPending := s.dataAcknowledgementDue()
	if ackPending && !s.lastWasDataACK {
		return s.beginAcknowledgement(ticket), ticket, nil
	}
	if s.send.next != s.send.end {
		record, data, err := s.send.beginWrite(dataLimit, snapshot)
		if data == nil || err != nil {
			return wire.Record{}, nil, err
		}
		ticket.data = data
		return wire.Record{Data: record}, ticket, nil
	}
	// A cumulative ACK can advance next to end while the physical
	// writer still owns its Data ticket. It cannot join that writer.
	if s.InputClosed() && !s.DataDrained() {
		return wire.Record{}, nil, ErrIntegrity
	}
	control, err := s.terminal.beginWrite(s.send.next, s.receive.next, s.receive.pendingSize)
	if err != nil {
		return wire.Record{}, nil, err
	}
	if control != nil {
		ticket.control = control
		// Snapshot both directions under the same lock as the write ticket.
		if !s.lineArmed && s.terminal.remoteTerminalCurrent && s.DataDrained() {
			control.barrier = s.line
		}
		return wire.Record{Terminal: control.record.Terminal, Acknowledgement: control.record.Acknowledgement}, ticket, nil
	}
	if ackPending {
		return s.beginAcknowledgement(ticket), ticket, nil
	}
	return wire.Record{}, nil, nil
}

func (s *State) beginAcknowledgement(ticket *RecordWrite) wire.Record {
	ticket.ackSerial = s.ackSerial
	ticket.ackOffset = s.receive.next
	return wire.Record{Acknowledgement: &wire.Acknowledgement{
		AttachmentGeneration: s.receive.generation, Offset: ticket.ackOffset,
	}}
}

// FinishRecordWrite retains the result of the same original physical writer.
func (s *State) FinishRecordWrite(ticket *RecordWrite, physicalErr error) error {
	if ticket == nil || ticket.self != ticket || ticket.owner != s || ticket.generation != s.Generation() || ticket.consumed {
		return ErrIntegrity
	}
	ticket.consumed = true
	if ticket.data != nil {
		_, err := s.send.finishWrite(ticket.data, physicalErr)
		if err == nil {
			s.lastWasDataACK = false
		}
		return err
	}
	if ticket.control != nil {
		if s.line != nil && !ticket.control.written && physicalErr == nil {
			physicalErr = ErrIntegrity
		}
		_, err := s.terminal.finishWrite(ticket.control, physicalErr)
		if err == nil && ticket.control.barrier != nil {
			s.lineArmed = true
		}
		if err == nil {
			s.lastWasDataACK = false
		}
		return err
	}
	if physicalErr == nil {
		s.installationACKPending = false
		s.ackWritten = ticket.ackSerial
		s.acknowledged = ticket.ackOffset
		s.lastWasDataACK = true
	}
	return physicalErr
}
