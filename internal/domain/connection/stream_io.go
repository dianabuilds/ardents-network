package connection

import (
	"errors"
	"io"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func (stream *Stream) Read(destination []byte) (int, error) {
	defer measurement.Begin(runtimeevent.ConnectionRead).End()

	if stream == nil || stream.self != stream {
		return 0, errIntegrity
	}
	if service := stream.currentLimitedService(); service != nil {
		return service.readApplication(destination)
	}
	limit := wire.MaximumDataBytes
	if stream.continuous {
		limit = wire.MaximumContinuousDataBytes
	}
	destination = destination[:min(len(destination), limit)]
	for {
		if changed := stream.idleReadChange(len(destination)); changed != nil {
			stream.waitChange(changed)
			continue
		}
		var n int
		var readErr error
		var changed <-chan struct{}
		err := stream.commitHandoff(nil, func() {
			n, readErr = stream.readApplicationLocked(destination)
			if n != 0 || readErr != nil || len(destination) == 0 {
				return
			}
			changed = stream.changeLocked(applicationReadReady)
		})
		if err != nil {
			return 0, err
		}
		if changed == nil {
			return n, readErr
		}
		stream.waitChange(changed)
	}
}

func (stream *Stream) readApplicationLocked(destination []byte) (n int, readErr error) {
	before := stream.transfer.Progress()
	deferred := stream.transfer.ReceiveDeferred()
	n, readErr = stream.transfer.Read(destination)
	if readErr == io.EOF {
		stream.readEOF = true
	}
	// Only admitted deferred bytes change byte state and renew progress.
	stream.noteRecordProgressLocked(before)
	// Without ACK demand the reader cannot decode past any remaining
	// deferred bytes. With demand even a partial drain may reopen the window.
	if readErr != nil || n != 0 && (stream.writeAwaitsACK || stream.transfer.ReceiveDeferred() == 0) {
		stream.notifyLocked(recordReadReady)
	}
	if deferred > 0 && stream.transfer.RecordWritePending() {
		// Freed capacity admitted deferred bytes: their ACK, or the
		// Terminal behind them, is now due from the record writer.
		stream.notifyLocked(recordWriteReady)
	}
	return n, readErr
}

func (stream *Stream) Write(body []byte) (int, error) {
	defer measurement.Begin(runtimeevent.ConnectionWrite).End()

	if stream == nil || stream.self != stream {
		return 0, errIntegrity
	}
	if service := stream.currentLimitedService(); service != nil {
		return service.writeApplication(body)
	}
	stream.writeMu.Lock()
	defer stream.writeMu.Unlock()
	defer stream.acknowledgementDemandEnded()

	limit := wire.MaximumDataBytes
	if stream.continuous {
		limit = wire.MaximumContinuousDataBytes
	}
	accepted := 0
	for {
		size := min(len(body)-accepted, limit)
		if changed, replay := stream.blockedWriteChange(size); changed != nil {
			stream.waitChangeOrReplay(changed, replay)
			continue
		}
		var writeErr error
		err := stream.commitHandoff(nil, func() {
			if stream.settled || stream.transfer.InputClosed() {
				writeErr = io.ErrClosedPipe
				return
			}
			if size == 0 {
				return
			}
			writeErr = stream.writeApplicationLocked(body[accepted : accepted+size])
			if writeErr == nil {
				stream.withdrawReplayLocked()
			}
			if errors.Is(writeErr, transfer.ErrBackpressure) {
				// Recheck readiness under the original locks before retrying.
				writeErr = nil
				return
			}
			if writeErr != nil {
				stream.sealRetirementLocked(writeErr)
				return
			}
			accepted += size
			stream.notifyLocked(recordWriteReady)
		})
		if err = errors.Join(err, writeErr); err != nil || accepted == len(body) {
			return accepted, err
		}
	}
}

func (stream *Stream) writeApplicationLocked(payload []byte) error {
	if err := stream.transfer.Write(payload); err != transfer.ErrBackpressure || !stream.expandReplayLocked(len(payload)) {
		return err
	}
	return stream.transfer.Write(payload)
}

// Wait registration and the readiness decision share the notifier's lock.
// Resumed Application effects still enter the original owner handoff.
func (stream *Stream) idleReadChange(size int) <-chan struct{} {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if size == 0 || stream.closing || stream.ctx == nil || stream.ctx.Err() != nil || stream.transfer.ReadReady() {
		return nil
	}
	return stream.changeLocked(applicationReadReady)
}

func (stream *Stream) blockedWriteChange(size int) (<-chan struct{}, <-chan struct{}) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if size == 0 || stream.closing || stream.ctx == nil || stream.ctx.Err() != nil || stream.settled ||
		stream.transfer.CheckWrite(size) != transfer.ErrBackpressure {
		return nil, nil
	}
	if _, space := stream.transfer.SendSpace(); space < uint64(size) {
		// An exhausted replay window needs the peer's acknowledgements, with
		// or without a pending window reservation. The record reader then
		// decodes behind deferred bytes; one already waiting there must hear
		// the new demand.
		stream.writeAwaitsACK = true
		stream.notifyLocked(recordReadReady)
	}
	var replay <-chan struct{}
	if stream.replayBudget != nil && !stream.replayReserved && stream.transfer.CanExpandSendReplay(size) {
		replay = stream.replayWaitLocked(size)
		if replay == nil {
			return nil, nil
		}
	}
	return stream.changeLocked(applicationWriteReady), replay
}

// The demand ends before writeMu is released, so a later Write never inherits it.
func (stream *Stream) acknowledgementDemandEnded() {
	stream.mu.Lock()
	stream.writeAwaitsACK = false
	stream.withdrawReplayLocked()
	stream.mu.Unlock()
}

func (stream *Stream) CloseInput() error {
	if stream == nil || stream.self != stream {
		return errIntegrity
	}
	if service := stream.currentLimitedService(); service != nil {
		return service.closeInput()
	}
	stream.writeMu.Lock()
	defer stream.writeMu.Unlock()
	return stream.commit(func() error {
		if err := stream.transfer.CloseInput(); err != nil {
			stream.sealRetirementLocked(err)
			return err
		}
		stream.notifyLocked(recordWriteReady)
		return nil
	})
}
