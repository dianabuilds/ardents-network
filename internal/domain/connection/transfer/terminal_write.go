package transfer

import (
	"context"
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// TerminalBarrier belongs to the original physical owner. It can stop work
// or delay the terminal tail. It receives no bytes, offsets or peer identity.
type TerminalBarrier interface {
	Context() context.Context
	PrepareTerminalContext(context.Context) error
}

// NewManagedContinuous binds the one-use line before either actor starts.
// A replacement cannot inherit this physical permission.
func NewManagedContinuous(generation, sendLimit, receiveLimit uint64, line TerminalBarrier) (*State, error) {
	if generation != 1 || line == nil || line.Context() == nil || line.Context().Err() != nil {
		return nil, ErrIntegrity
	}
	s, err := NewContinuous(generation, sendLimit, receiveLimit)
	if err != nil {
		return nil, err
	}
	s.line = line
	return s, nil
}

// WriteContinuous uses only the ticket snapshot outside the Stream lock.
// A directional EOF can be needed to elicit a reply. Keep it on work until
// both local Data and the current peer direction have ended. If the two
// EOFs crossed, the next control is a receipt instead of another EOF.
func (t *RecordWrite) WriteContinuous(ctx context.Context, dst io.Writer, record wire.Record) error {
	if t == nil || t.self != t || t.consumed || t.started || dst == nil || ctx == nil {
		return ErrIntegrity
	}
	t.started = true
	if err := ctx.Err(); err != nil {
		return err
	}
	if line := t.owner.line; line != nil && line.Context().Err() != nil {
		return ErrIntegrity
	}
	if t.control == nil {
		if record.Terminal != nil || record.Acknowledgement != nil && record.Acknowledgement.Terminal {
			return ErrIntegrity
		}
		return wire.WriteContinuousRecord(dst, record)
	}
	c := t.control
	if record != (wire.Record{Terminal: c.record.Terminal, Acknowledgement: c.record.Acknowledgement}) {
		return ErrIntegrity
	}
	if rec := record.Terminal; rec != nil {
		if *rec != (wire.Terminal{AttachmentGeneration: t.generation, Offset: c.offset}) {
			return ErrIntegrity
		}
		value := *rec
		record.Terminal = &value
	} else {
		ack := record.Acknowledgement
		if ack == nil || *ack != (wire.Acknowledgement{AttachmentGeneration: t.generation, Offset: c.offset, Terminal: true, TerminalConfirmation: c.confirmation}) {
			return ErrIntegrity
		}
		value := *ack
		record.Acknowledgement = &value
	}
	if c.barrier != nil {
		if err := c.barrier.PrepareTerminalContext(ctx); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.barrier.Context().Err(); err != nil {
			return err
		}
	}
	err := wire.WriteContinuousRecord(dst, record)
	c.written = err == nil
	return err
}
