//go:build connection_limits

package connection

import (
	"context"
	"errors"
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

type limitedRecordInput interface {
	ReadRecord() (wire.StreamRecord, int, error)
	Discard()
}

// limitedActors owns the two serialized physical record actors of one
// limited Attachment. They use the real v4 codec and bounded record framing;
// the Attachment owner still interrupts physical I/O and retains authority.
type limitedActors struct {
	stream                     *limitedStream
	generation                 uint64
	continuous                 bool
	input                      limitedRecordInput
	output                     io.Writer
	readerDone, writerDone     chan struct{}
	readerResult, writerResult error
}

func startLimitedActors(ctx context.Context, stream *limitedStream, generation uint64, physical io.ReadWriter) (*limitedActors, error) {
	if ctx == nil || stream == nil || stream.flow == nil || physical == nil || generation == 0 ||
		stream.flow.Generation() != generation {
		return nil, transfer.ErrIntegrity
	}
	actors := &limitedActors{
		stream: stream, generation: generation, continuous: stream.continuous,
		input: recordSource(stream.continuous, physical), output: physical,
		readerDone: make(chan struct{}), writerDone: make(chan struct{}),
	}
	go actors.readLoop(ctx)
	go actors.writeLoop(ctx)
	return actors, nil
}

func (a *limitedActors) ReaderDone() <-chan struct{} { return a.readerDone }
func (a *limitedActors) WriterDone() <-chan struct{} { return a.writerDone }

// Join waits for both original actors and retains their independent errors.
func (a *limitedActors) Join() error {
	if a == nil {
		return transfer.ErrIntegrity
	}
	<-a.readerDone
	<-a.writerDone
	return errors.Join(a.readerResult, a.writerResult)
}

func (a *limitedActors) readLoop(ctx context.Context) {
	defer func() {
		a.input.Discard()
		close(a.readerDone)
	}()
	for {
		if ctx.Err() != nil {
			return
		}
		ticket, err := a.stream.BeginRecord(a.generation)
		if err != nil {
			a.readerResult = err
			return
		}
		decoded, _, readErr := a.input.ReadRecord()
		if readErr != nil {
			if errors.Is(readErr, wire.ErrInvalidRecord) {
				a.readerResult = a.stream.FailRecord(ticket, readErr)
			} else {
				a.readerResult = a.stream.EndRecord(ticket, transfer.LimitedRecord{}, readErr)
			}
			if ctx.Err() != nil {
				a.readerResult = nil
			}
			return
		}
		record, err := limitedRecordForWire(decoded)
		if err != nil {
			a.readerResult = a.stream.FailRecord(ticket, err)
			return
		}
		if err := a.stream.EndRecord(ticket, record, nil); err != nil {
			a.readerResult = a.stream.Fail(errors.Join(transfer.ErrIntegrity, err))
			return
		}
	}
}

func (a *limitedActors) writeLoop(ctx context.Context) {
	var envelope []byte
	defer func() {
		clear(envelope)
		close(a.writerDone)
	}()
	dataLimit := wire.MaximumDataBytes
	if a.continuous {
		dataLimit = wire.MaximumContinuousDataBytes
	}
	for {
		if ctx.Err() != nil {
			return
		}
		w, err := a.stream.Admit(ctx, a.generation)
		if err != nil {
			if ctx.Err() != nil && errors.Is(err, context.Canceled) {
				return
			}
			a.writerResult = err
			return
		}
		record, convErr := limitedWireRecord(w.Record)
		var writeErr error
		if convErr != nil {
			writeErr = convErr
		} else if record.Data != nil {
			writeErr = wire.WriteDataRecord(a.output, record, dataLimit, &envelope)
		} else if a.continuous {
			writeErr = wire.WriteContinuousRecord(a.output, record)
		} else {
			writeErr = wire.Write(a.output, record)
		}
		finishErr := a.stream.Finish(w, writeErr)
		if writeErr != nil || finishErr != nil {
			if ctx.Err() == nil {
				a.writerResult = errors.Join(writeErr, finishErr)
			}
			return
		}
	}
}
