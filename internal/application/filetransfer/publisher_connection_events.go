package filetransfer

import (
	"bytes"
	"encoding/binary"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

func (owner *publisherConnections) fromService(event publisherEvent) error {
	stream := event.stream
	switch event.kind {
	case 1:
		if event.err != nil {
			return owner.failStream(stream)
		}
		stream.request, stream.requestReady = event.body, true
	case 2:
		if event.err != nil || event.outcome.Class != endpointstream.CleanClose {
			return owner.failStream(stream)
		}
		stream.remoteClean = true
	case 3:
		if !stream.writePending {
			return errors.New("document Publisher write completion is unsolicited")
		}
		released := owner.finishWrite(stream)
		if err := owner.releaseCredit(stream, released); err != nil {
			return err
		}
		if event.err != nil {
			return owner.failStream(stream)
		}
		if event.eof && !stream.failed {
			stream.responseEOF = true
		}
	case 4:
		stream.ioClosed = true
		if event.err != nil {
			return errors.New("document Publisher Service cleanup failed")
		}
		if stream.writePending {
			return owner.releaseCredit(stream, owner.finishWrite(stream))
		}
	default:
		return errors.New("document Publisher Service event is invalid")
	}
	return nil
}

func (owner *publisherConnections) finishWrite(stream *publisherStream) uint32 {
	released := stream.writeSize
	if owner.source != nil && released != 0 {
		clear(stream.queue[:released])
		copy(stream.queue, stream.tail)
		owner.echoes.release(stream.tail)
		stream.tail = nil
	}
	stream.writePending, stream.writeSize = false, 0
	return released
}

func (owner *publisherConnections) failStream(stream *publisherStream) error {
	stream.failed = true
	stream.request = nil
	stream.io.close()
	released := uint32(stream.queued)
	stream.queued = 0
	if owner.source != nil {
		// Cancellation interrupts the asynchronous writer. Its prefix must
		// remain untouched until its own completion or joined close.
		clear(stream.queue[stream.writeSize:])
		owner.echoes.release(stream.tail)
		stream.tail = nil
	} else {
		clear(stream.queue)
	}
	return owner.releaseCredit(stream, released)
}

func (owner *publisherConnections) fromWorker(frame workerFrame) error {
	if owner.echoes != nil && frame.kind == 2 {
		defer func() { owner.echoes.release(frame.body) }()
	}
	stream := owner.byID[frame.id]
	if stream == nil || stream.workerEOF || stream.workerClosed {
		return errors.New("document Publisher worker emitted an unsolicited stream")
	}
	switch frame.kind {
	case sourceRequestFrame:
		return owner.supplySnapshotBlock(stream)
	case 2:
		if owner.source != nil {
			if len(frame.body) != len(stream.sourcePending) || !bytes.Equal(frame.body, stream.sourcePending) {
				return errors.New("publisher worker output differs from the selected source block")
			}
			clear(stream.sourcePending)
			stream.sourcePending = nil
		}
		size := uint32(len(frame.body))
		if size > stream.receiveCredit || owner.source == nil && size > MaximumBytes-stream.responseBytes {
			return errors.New("document Publisher response exceeds its bound")
		}
		stream.receiveCredit -= size
		if owner.source == nil {
			stream.responseBytes += size
		}
		if stream.failed {
			// The failed Service no longer consumes output. Drain only this
			// already-authorized bounded response to its worker terminal barrier.
			return owner.releaseCredit(stream, size)
		}
		if owner.source != nil && stream.writePending {
			// A non-final write is exactly 48 KiB. The remaining 16 KiB
			// permits one block, possibly a short final block.
			if stream.tail != nil || len(frame.body) > workerCredit-int(stream.writeSize) {
				return errors.New("document Publisher response queue exceeds its bound")
			}
			stream.tail = frame.body
			stream.queued = len(frame.body)
			frame.body = nil
			return nil
		}
		held := stream.queued
		if len(frame.body) > len(stream.queue)-held {
			return errors.New("document Publisher response queue exceeds its bound")
		}
		tail := (stream.head + held) % len(stream.queue)
		first := copy(stream.queue[tail:], frame.body)
		copy(stream.queue, frame.body[first:])
		stream.queued += len(frame.body)
	case 3:
		credit := binary.BigEndian.Uint32(frame.body)
		if credit == 0 || credit > workerCredit || stream.sendCredit > workerCredit-credit {
			return errors.New("document Publisher request credit is invalid")
		}
		stream.sendCredit += credit
	case 4:
		if owner.source != nil && (!stream.sourceEOF || len(stream.sourcePending) != 0) {
			return errors.New("publisher worker ended before its selected source")
		}
		stream.workerEOF = true
	case 5:
		if frame.body[0] > 6 {
			return errors.New("document Publisher worker terminal is invalid")
		}
		// Worker CLOSE is a per-stream refusal, never semantic success. It is
		// an ordered barrier after earlier output; no CLOSE acknowledgement or
		// new wire authority is invented for cancellation.
		stream.workerEOF = true
		return owner.failStream(stream)
	default:
		return errors.New("document Publisher worker frame direction is invalid")
	}
	return nil
}

func (owner *publisherConnections) releaseCredit(stream *publisherStream, released uint32) error {
	if released == 0 || stream.id == 0 || stream.workerEOF || stream.workerClosed {
		return nil
	}
	if released > workerCredit || stream.receiveCredit > workerCredit-released {
		return errors.New("document Publisher released credit exceeds its bound")
	}
	stream.receiveCredit += released
	var body [4]byte
	binary.BigEndian.PutUint32(body[:], released)
	return owner.frame(workerFrame{kind: 3, id: stream.id, body: body[:]})
}
