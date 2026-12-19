package transfer

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// terminalExchange is the two-direction control ledger. Its caller holds the
// logical stream lock and supplies checked current-generation offsets. It
// admits no transport, permission, peer identity or replacement by itself.
type terminalExchange struct {
	generation                               uint64
	localClosed, remoteClosed                bool
	remoteTerminalCurrent                    bool
	localOffset, remoteOffset                uint64
	terminalWriting, terminalWritten         bool
	receiptWriting, receiptWritten           bool
	receiptReceived, receiptConfirmed        bool
	confirmationWriting, confirmationWritten bool
	writeSerial                              uint64
	active                                   *terminalWrite
}

// terminalWrite is a private single-use ticket pinned to the original
// generation and exact control fields before physical I/O begins.
type terminalWrite struct {
	self               *terminalWrite
	owner              *terminalExchange
	generation, serial uint64
	record             wire.StreamRecord
	offset             uint64
	confirmation       bool
	written            bool
	barrier            TerminalBarrier
	consumed           bool
}

func newTerminalExchange(generation uint64) (*terminalExchange, error) {
	if generation == 0 {
		return nil, ErrIntegrity
	}
	return &terminalExchange{generation: generation}, nil
}

func (x *terminalExchange) closeLocal(offset uint64) error {
	if x.localClosed && x.localOffset != offset {
		return ErrIntegrity
	}
	x.localClosed, x.localOffset = true, offset
	return nil
}

func (x *terminalExchange) receiveTerminal(value wire.Terminal, receiveNext uint64, pending bool) (firstEOF bool, err error) {
	if value.AttachmentGeneration != x.generation || value.Offset != receiveNext || pending ||
		x.remoteClosed && x.remoteOffset != value.Offset {
		return false, ErrIntegrity
	}
	firstEOF = !x.remoteClosed
	x.remoteClosed, x.remoteOffset = true, value.Offset
	x.remoteTerminalCurrent = true
	return firstEOF, nil
}

func (x *terminalExchange) receiveAcknowledgement(value wire.Acknowledgement) error {
	if value.AttachmentGeneration != x.generation || !value.Terminal {
		return ErrIntegrity
	}
	if value.TerminalConfirmation {
		if !x.remoteClosed || value.Offset != x.remoteOffset || !x.receiptWritten && !x.receiptWriting {
			return ErrIntegrity
		}
		x.receiptConfirmed = true
		return nil
	}
	if !x.localClosed || value.Offset != x.localOffset || !x.terminalWritten && !x.terminalWriting {
		return ErrIntegrity
	}
	x.receiptReceived = true
	return nil
}

// beginWrite chooses the next causally permitted control after the caller has
// serialized all accepted Data. There is at most one active physical writer.
// Receipt and confirmation may arrive while its matching write is in progress.
func (x *terminalExchange) beginWrite(sentNext, receiveNext uint64, pendingSize int) (*terminalWrite, error) {
	// Preserve the original all-DATA gate for the serving writer.
	if x.active == nil && x.localClosed && !x.terminalWritten && sentNext != x.localOffset {
		return nil, nil
	}
	return x.beginReadyControl(sentNext, receiveNext, pendingSize)
}

// A blocked local final offset does not make an independently retained
// peer Terminal ineligible for its receipt.
func (x *terminalExchange) beginReadyControl(sentNext, receiveNext uint64, pendingSize int) (*terminalWrite, error) {
	if x.active != nil {
		return nil, errors.New("terminal control writer already retained")
	}
	var record wire.StreamRecord
	switch {
	case x.localClosed && !x.terminalWritten && sentNext == x.localOffset:
		record.Terminal = &wire.Terminal{AttachmentGeneration: x.generation, Offset: x.localOffset}
	case x.remoteTerminalCurrent && !x.receiptWritten && pendingSize == 0 && receiveNext == x.remoteOffset:
		// The receipt advances the peer's replay base. Deferred bytes
		// can disappear on loss even though their final offset is fixed.
		record.Acknowledgement = &wire.Acknowledgement{AttachmentGeneration: x.generation, Offset: x.remoteOffset, Terminal: true, TerminalConfirmation: false}
	case x.receiptReceived && !x.confirmationWritten:
		record.Acknowledgement = &wire.Acknowledgement{AttachmentGeneration: x.generation, Offset: x.localOffset, Terminal: true, TerminalConfirmation: true}
	default:
		return nil, nil
	}
	if x.writeSerial == ^uint64(0) {
		return nil, ErrIntegrity
	}
	x.writeSerial++
	ticket := &terminalWrite{owner: x, generation: x.generation, serial: x.writeSerial, record: record}
	ticket.self = ticket
	if record.Terminal != nil {
		ticket.offset = record.Terminal.Offset
	} else {
		ticket.offset = record.Acknowledgement.Offset
		ticket.confirmation = record.Acknowledgement.TerminalConfirmation
	}
	x.active = ticket
	if record.Terminal != nil {
		x.terminalWriting = true
	} else if record.Acknowledgement.TerminalConfirmation {
		x.confirmationWriting = true
	} else {
		x.receiptWriting = true
	}
	return ticket, nil
}

// finishWrite refuses reused/foreign tickets and ignores a stale completion
// after replacement. A physical failure remains the stream owner's failure;
// it cannot become a successfully written control fact.
func (x *terminalExchange) finishWrite(ticket *terminalWrite, physicalErr error) (current bool, err error) {
	if ticket == nil || ticket.self != ticket || ticket.owner != x || ticket.consumed {
		return false, ErrIntegrity
	}
	if ticket.generation != x.generation {
		ticket.consumed = true
		return false, physicalErr
	}
	if x.active != ticket || ticket.serial != x.writeSerial {
		return false, ErrIntegrity
	}
	ticket.consumed = true
	x.active = nil
	if ticket.record.Terminal != nil {
		x.terminalWriting = false
		if physicalErr == nil {
			x.terminalWritten = true
		}
	} else if ticket.record.Acknowledgement.TerminalConfirmation {
		x.confirmationWriting = false
		if physicalErr == nil {
			x.confirmationWritten = true
		}
	} else {
		x.receiptWriting = false
		if physicalErr == nil {
			x.receiptWritten = true
		}
	}
	return true, physicalErr
}

// replace is called only after authenticated Continuity and live authority
// commit at the surrounding owner. It renews control proofs, never Application
// EOF or accepted byte counters. An unused proposal number has no byte state.
func (x *terminalExchange) replace(generation uint64) error {
	if !ReplacementGenerationAllowed(x.generation, generation) {
		return ErrIntegrity
	}
	x.generation = generation
	x.active = nil
	x.remoteTerminalCurrent = false
	x.terminalWriting, x.terminalWritten = false, false
	x.receiptWriting, x.receiptWritten = false, false
	x.receiptReceived, x.receiptConfirmed = false, false
	x.confirmationWriting, x.confirmationWritten = false, false
	return nil
}

func (x *terminalExchange) peerConfirmed(sendAcknowledged uint64) bool {
	return x.localClosed && x.remoteClosed && x.remoteTerminalCurrent && sendAcknowledged == x.localOffset &&
		x.receiptReceived && x.receiptConfirmed
}

func (x *terminalExchange) complete(sendAcknowledged uint64) bool {
	return x.peerConfirmed(sendAcknowledged) && x.terminalWritten && x.receiptWritten && x.confirmationWritten && x.active == nil
}
