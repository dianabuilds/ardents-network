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
	limit := wire.MaximumDataBytes
	if stream.contract.Continuous() {
		limit = wire.MaximumContinuousDataBytes
	}
	destination = destination[:min(len(destination), limit)]
	for {
		var n int
		var readErr error
		var changed <-chan struct{}
		err := stream.commitHandoff(nil, func() {
			n, readErr = stream.transfer.Read(destination)
			if readErr == io.EOF {
				stream.readEOF = true
			}
			if n != 0 || readErr != nil {
				stream.notifyLocked(recordReadReady)
			}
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

func (stream *Stream) Write(body []byte) (int, error) {
	defer measurement.Begin(runtimeevent.ConnectionWrite).End()

	if stream == nil || stream.self != stream {
		return 0, errIntegrity
	}
	stream.writeMu.Lock()
	defer stream.writeMu.Unlock()

	limit := wire.MaximumDataBytes
	if stream.contract.Continuous() {
		limit = wire.MaximumContinuousDataBytes
	}
	accepted := 0
	for {
		var changed <-chan struct{}
		var writeErr error
		err := stream.commitHandoff(nil, func() {
			if stream.settled || stream.transfer.InputClosed() {
				writeErr = io.ErrClosedPipe
				return
			}
			if accepted == len(body) {
				return
			}
			size := min(len(body)-accepted, limit)
			payload := body[accepted : accepted+size]
			writeErr = stream.transfer.Write(payload)
			if errors.Is(writeErr, transfer.ErrBackpressure) && stream.expandReplayLocked() {
				writeErr = stream.transfer.Write(payload)
			}
			if errors.Is(writeErr, transfer.ErrBackpressure) {
				changed = stream.changeLocked(applicationWriteReady)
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
		if changed != nil {
			stream.waitChange(changed)
		}
	}
}

func (stream *Stream) CloseInput() error {
	if stream == nil || stream.self != stream {
		return errIntegrity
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
