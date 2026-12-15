package transfer

import (
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// TerminalBarrier belongs to the local physical transport owner. It may
// refuse a prepared terminal. It has no access to any record or peer offset.
type TerminalBarrier interface{ PrepareTerminal() error }

// WriteContinuous binds the terminal transition to the original write ticket.
// Call outside the stream lock, on the sole writer. The caller still has to
// finish the ticket with the exact physical outcome and join on failure.
func (t *RecordWrite) WriteContinuous(dst io.Writer, record wire.Record, barrier TerminalBarrier) error {
	if t == nil || t.self != t || t.consumed || t.started || dst == nil {
		return ErrIntegrity
	}
	t.started = true
	if t.control == nil || t.control.record.Terminal == nil {
		if record.Terminal != nil {
			return ErrIntegrity
		}
		return wire.WriteContinuousRecord(dst, record)
	}
	if record.Terminal != t.control.record.Terminal || record.Terminal.AttachmentGeneration != t.generation || record.Terminal.Offset != t.terminalOffset || record.Acknowledgement != nil || record.Data != nil {
		return ErrIntegrity
	}
	value := *record.Terminal
	if barrier != nil {
		if err := barrier.PrepareTerminal(); err != nil {
			return err
		}
	}
	return wire.WriteContinuousRecord(dst, wire.Record{Terminal: &value})
}
