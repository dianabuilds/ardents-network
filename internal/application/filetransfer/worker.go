package filetransfer

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"sync/atomic"
)

const workerStreamLimit = 256
const workerOutgoingLimit = 64
const workerCredit = 64 << 10

type workerStream struct {
	closed        atomic.Bool
	rejected      bool
	closeSent     bool
	id            uint32
	input         []byte
	receiveCredit uint32
	sendCredit    uint32
	receivedEOF   bool
	sentEOF       bool
	output        []byte
	header        []byte
	offset        int
	ready         bool
	sourceWaiting bool
	sourceEnded   bool
}

type workerMultiplexer struct {
	blocks          snapshotBuffers
	initial         workerInitialization
	streams         map[uint32]*workerStream
	order           []uint32
	lastID          uint32
	cursor          int
	readerResult    bool
	resultAnnounced bool
}

// RunWorker implements only the fixed, already launched document worker exchange.
// It cannot select a destination or open a network/file resource. Its caller
// must verify the inherited attachment; readiness never grants local authority.
func RunWorker(ctx context.Context, attachment io.ReadWriteCloser, mode WorkerMode) (resultErr error) {
	if ctx == nil || attachment == nil {
		return errors.New("document worker attachment is unavailable")
	}
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(lifetime, func() { _ = attachment.Close() })
	defer stop()
	defer func() { resultErr = errors.Join(resultErr, attachment.Close()) }()
	initial, err := readWorkerInitialization(attachment, mode)
	if err != nil {
		return err
	}
	defer clear(initial.snapshot)
	if err := writeWorkerReadiness(attachment, initial); err != nil {
		return err
	}
	if initial.mode == ByteStreamWorker {
		return relayWorkerStreams(attachment)
	}
	owner := workerMultiplexer{initial: initial, streams: make(map[uint32]*workerStream)}
	frames := make(chan workerFrame)
	failures := make(chan error, 2)
	outgoing := make(chan workerFrame, workerOutgoingLimit)
	if initial.sourced {
		// One block per stream, the outgoing queue, the writer and the reader.
		owner.blocks.free = make(chan []byte, workerStreamLimit+cap(outgoing)+2)
	}
	var work sync.WaitGroup
	work.Add(2)
	go func() {
		defer work.Done()
		for {
			frame, err := owner.readFrame(attachment)
			if err != nil {
				failures <- err
				return
			}
			select {
			case frames <- frame:
			case <-lifetime.Done():
				if initial.sourced && frame.kind == sourceBlockFrame {
					owner.blocks.release(frame.body)
				}
				return
			}
		}
	}()
	go func() {
		defer work.Done()
		for {
			select {
			case frame := <-outgoing:
				var err error
				if frame.current == nil || !frame.current.closed.Load() {
					err = writeWorkerFrame(attachment, frame)
				}
				owner.releaseOutput(frame)
				if err != nil {
					failures <- err
					return
				}
			case <-lifetime.Done():
				return
			}
		}
	}()
	defer func() {
		cancel()
		_ = attachment.Close()
		work.Wait()
		if initial.sourced {
			close(outgoing)
			for frame := range outgoing {
				owner.releaseOutput(frame)
			}
			for _, stream := range owner.streams {
				owner.blocks.release(stream.output)
			}
		}
	}()
	for {
		// Receiving input can change order. Only the send case commits this selection.
		index, next, available := owner.nextFrame()
		var output chan workerFrame
		if available {
			output = outgoing
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-failures:
			return err
		case frame := <-frames:
			complete, err := owner.receive(frame)
			if err != nil && initial.sourced && frame.kind == sourceBlockFrame {
				owner.blocks.release(frame.body)
			}
			if err != nil || complete {
				return err
			}
		case output <- next:
			owner.sent(next, index)
		}
	}
}

func (owner *workerMultiplexer) receive(frame workerFrame) (bool, error) {
	if frame.kind == 1 {
		if frame.id%2 != 1 || frame.id <= owner.lastID || len(owner.streams) >= workerStreamLimit || (owner.initial.mode == ReaderWorker && frame.id != 1) {
			return false, errors.New("document worker stream admission is invalid")
		}
		stream := &workerStream{id: frame.id, receiveCredit: workerCredit, sendCredit: workerCredit}
		if owner.initial.mode == ReaderWorker {
			stream.output = nil
			stream.ready = true
		}
		owner.streams[frame.id] = stream
		owner.order = append(owner.order, frame.id)
		owner.lastID = frame.id
		return false, nil
	}
	stream := owner.streams[frame.id]
	if stream == nil {
		return false, errors.New("document worker stream is unsolicited")
	}
	switch frame.kind {
	case 2:
		if frame.id == 2 || stream.receivedEOF || uint32(len(frame.body)) > stream.receiveCredit {
			return false, errors.New("document worker input credit is invalid")
		}
		stream.receiveCredit -= uint32(len(frame.body))
		if stream.rejected {
			return false, nil
		}
		maximum := 0
		if owner.initial.mode == ReaderWorker {
			maximum = MaximumBytes
		}
		if len(stream.input)+len(frame.body) > maximum {
			if owner.initial.mode == PublisherWorker {
				stream.rejected = true
				stream.input = nil
				return false, nil
			}
			return false, errors.New("document worker input exceeds its bound")
		}
		stream.input = append(stream.input, frame.body...)
	case 3:
		credit := binary.BigEndian.Uint32(frame.body)
		if credit == 0 || credit > workerCredit || stream.sendCredit > workerCredit-credit {
			return false, errors.New("document worker output credit is invalid")
		}
		stream.sendCredit += credit
	case 4:
		if frame.id == 2 || stream.receivedEOF {
			return false, errors.New("document worker EOF is invalid")
		}
		stream.receivedEOF = true
		if owner.initial.mode == PublisherWorker {
			if stream.rejected || len(stream.input) != 0 {
				stream.rejected = true
				stream.input = nil
				return false, nil
			}
			stream.output = owner.initial.snapshot
			stream.input = nil
			stream.ready = true
		}
	case sourceBlockFrame:
		if !owner.initial.sourced || stream.rejected || !stream.sourceWaiting ||
			stream.sourceEnded || len(stream.output) != 0 || uint32(len(frame.body)) > stream.sendCredit {
			return false, errors.New("snapshot source reply is unsolicited or over credit")
		}
		stream.sourceWaiting = false
		stream.sourceEnded = len(frame.body) == 0
		stream.output = frame.body
	case 5:
		if frame.body[0] > 6 {
			return false, errors.New("document worker terminal class is invalid")
		}
		if owner.initial.mode == ReaderWorker && frame.id == 1 {
			if frame.body[0] != 0 || !stream.receivedEOF || !stream.sentEOF || owner.readerResult {
				return false, errors.New("document reader Connection is interrupted")
			}
			if err := owner.prepareResult(stream.input); err != nil {
				return false, err
			}
			owner.readerResult = true
		} else if owner.initial.mode == ReaderWorker && frame.id == 2 {
			if frame.body[0] != 0 || !stream.sentEOF {
				return false, errors.New("document reader result is interrupted")
			}
			return true, nil
		}
		stream.closed.Store(true)
		if owner.initial.sourced {
			owner.blocks.release(stream.output)
		}
		delete(owner.streams, frame.id)
		for index, id := range owner.order {
			if id == frame.id {
				owner.order = append(owner.order[:index], owner.order[index+1:]...)
				break
			}
		}
	}
	return false, nil
}

func (owner *workerMultiplexer) prepareResult(response []byte) error {
	if len(response) > MaximumBytes {
		return errors.New("file response exceeds its bound")
	}
	length := uint32(len(response))
	body := response
	header := make([]byte, 5)
	header[0] = 0
	binary.BigEndian.PutUint32(header[1:], length)
	owner.streams[2] = &workerStream{id: 2, header: header, output: body, ready: true, sendCredit: workerCredit}
	owner.order = append(owner.order, 2)
	return nil
}
