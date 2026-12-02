package transfer

import "github.com/dianabuilds/ardents-network/internal/domain/connection/wire"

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
}

// RecordWritePending reports work for the original writer without acquiring a
// ticket or exposing bytes. Terminal readiness may conservatively wake it.
func (s *State) RecordWritePending() bool {
	terminal := s.terminal
	return s.installationACKPending || s.send.next != s.send.end || s.dataAcknowledgementDue() || terminal.active != nil ||
		terminal.localClosed && !terminal.terminalWritten ||
		terminal.remoteTerminalCurrent && !terminal.receiptWritten ||
		terminal.receiptReceived && !terminal.confirmationWritten
}

func (s *State) dataAcknowledgementDue() bool {
	return s.ackWritten != s.ackSerial &&
		(s.receive.terminal || s.receive.next-s.acknowledged >= s.ackBatchBytes)
}

// BeginRecordWrite chooses the next ACK, Data or Terminal control record.
// An ACK cannot take two consecutive turns ahead of queued Data or Terminal.
// A continuously receiving direction must still let the other direction send.
func (s *State) BeginRecordWrite(dataLimit int) (wire.Record, *RecordWrite, error) {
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
		data, err := s.send.beginWrite(dataLimit)
		if data == nil || err != nil {
			return wire.Record{}, nil, err
		}
		ticket.data = data
		return wire.Record{Data: &data.record}, ticket, nil
	}
	control, err := s.terminal.beginWrite(s.send.next)
	if err != nil {
		return wire.Record{}, nil, err
	}
	if control != nil {
		ticket.control = control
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
		_, err := s.terminal.finishWrite(ticket.control, physicalErr)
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
