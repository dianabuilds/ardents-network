package filetransfer

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

type publisherEvent struct {
	stream  *publisherStream
	kind    byte // request=1, terminal=2, write=3, joined close=4
	body    []byte
	outcome endpointstream.Outcome
	eof     bool
	err     error
}

type publisherWrite struct {
	body []byte
	eof  bool
}

type publisherConnections struct {
	ctx            context.Context
	cancel         context.CancelFunc
	attachment     io.ReadWriteCloser
	attachmentOnce sync.Once
	attachmentErr  error
	echoes         *snapshotBuffers
	frames         chan workerReadResult
	workerDone     chan struct{}
	events         chan publisherEvent
	streams        []*publisherStream
	byID           map[uint32]*publisherStream
	lastID         uint32
	active         int
	source         io.ReaderAt
	sourceSize     int64
	sourceReads    chan snapshotRead
	sourceReaders  sync.WaitGroup
	closers        sync.WaitGroup
}

func newPublisherConnections(parent context.Context, attachment io.ReadWriteCloser, snapshot bool) *publisherConnections {
	ctx, cancel := context.WithCancel(parent)
	owner := &publisherConnections{ctx: ctx, cancel: cancel, attachment: attachment,
		frames: make(chan workerReadResult, 1), events: make(chan publisherEvent), workerDone: make(chan struct{}),
		byID: make(map[uint32]*publisherStream)}
	if snapshot {
		// One verified tail per active stream, one event being processed,
		// the buffered event and the next read.
		owner.echoes = &snapshotBuffers{free: make(chan []byte, publisherActiveLimit+cap(owner.frames)+2)}
	}
	go func() {
		defer close(owner.workerDone)
		for {
			frame, err := readWorkerOutput(attachment, owner.echoes)
			select {
			case owner.frames <- workerReadResult{frame: frame, err: err}:
			case <-ctx.Done():
				if owner.echoes != nil && frame.kind == 2 {
					owner.echoes.release(frame.body)
				}
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return owner
}

func (owner *publisherConnections) closeAttachment() error {
	owner.attachmentOnce.Do(func() { owner.attachmentErr = owner.attachment.Close() })
	return owner.attachmentErr
}

func (owner *publisherConnections) close() (attachmentErr, serviceErr, readErr error) {
	owner.cancel()
	for _, stream := range owner.streams {
		stream.io.close()
	}
	attachmentErr = owner.closeAttachment()
	for _, stream := range owner.streams {
		<-stream.io.closed
		serviceErr = errors.Join(serviceErr, stream.io.cleanupErr)
		clear(stream.queue)
		if owner.echoes != nil {
			owner.echoes.release(stream.tail)
		}
	}
	owner.closers.Wait()
	<-owner.workerDone
	if owner.echoes != nil {
		close(owner.frames)
		for event := range owner.frames {
			if event.frame.kind == 2 {
				owner.echoes.release(event.frame.body)
			}
		}
	}
	if owner.sourceReads != nil {
		// A read may still be writing into its stream's buffer.
		owner.sourceReaders.Wait()
		close(owner.sourceReads)
		for read := range owner.sourceReads {
			if read.err != nil {
				readErr = errors.Join(readErr, read.err)
			}
		}
		for _, stream := range owner.streams {
			clear(stream.sourceBuffer)
			stream.sourceBuffer, stream.sourcePending = nil, nil
		}
	}
	return attachmentErr, serviceErr, readErr
}

type publisherStreamIO struct {
	ctx        context.Context
	cancel     context.CancelFunc
	owner      *publisherConnections
	state      *publisherStream
	service    endpointstream.Stream
	writes     chan publisherWrite
	workers    sync.WaitGroup
	closeOnce  sync.Once
	closed     chan struct{}
	closeErr   error // Retained complete Service result, including logical refusal.
	cleanupErr error // Joined physical result reported to worker cleanup.
}

func (owner *publisherConnections) startStream(service endpointstream.Stream) *publisherStream {
	ctx, cancel := context.WithCancel(owner.ctx)
	state := &publisherStream{}
	stream := &publisherStreamIO{ctx: ctx, cancel: cancel, owner: owner, state: state, service: service,
		writes: make(chan publisherWrite, 1), closed: make(chan struct{})}
	state.io = stream
	stream.workers.Add(2)
	go stream.read()
	go stream.write()
	return state
}

func (stream *publisherStreamIO) send(event publisherEvent) bool {
	event.stream = stream.state
	select {
	case stream.owner.events <- event:
		return true
	case <-stream.ctx.Done():
		return false
	}
}

func (stream *publisherStreamIO) read() {
	defer stream.workers.Done()
	// One extra byte distinguishes an oversized request without reading or
	// queuing arbitrary Service input. Idle Connections hold no response queue.
	var request [1]byte
	n, err := io.ReadFull(stream.service, request[:])
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		err = nil
	}
	if !stream.send(publisherEvent{kind: 1, body: request[:n], err: err}) || err != nil {
		return
	}
	select {
	case outcome, ok := <-stream.service.Done():
		if !ok {
			stream.send(publisherEvent{kind: 2, err: errors.New("document Publisher Service terminal is absent")})
			return
		}
		stream.send(publisherEvent{kind: 2, outcome: outcome})
	case <-stream.ctx.Done():
	}
}

func (stream *publisherStreamIO) write() {
	defer stream.workers.Done()
	for {
		select {
		case output := <-stream.writes:
			var err error
			if output.eof {
				err = stream.service.CloseInput()
			} else {
				err = writeWorkerBytes(stream.service, output.body)
			}
			if !stream.send(publisherEvent{kind: 3, eof: output.eof, err: err}) || err != nil || output.eof {
				return
			}
		case <-stream.ctx.Done():
			return
		}
	}
}

func (stream *publisherStreamIO) close() {
	// Refusal and owner cancellation interrupt even a completed stream already
	// waiting for its original control tail. Waiting never delays revoke.
	stream.cancel()
	stream.startClose(false)
}

func (stream *publisherStreamIO) finish() {
	stream.startClose(true)
}

func (stream *publisherStreamIO) startClose(completed bool) {
	stream.closeOnce.Do(func() {
		stream.owner.closers.Go(func() {
			if completed {
				// Application Done is distinct from original physical completion.
				// A recovery-enabled Service retains its final control proofs until
				// the same peer closes or its original bound ends. Keep this borrow
				// and worker cleanup capacity; a notification grants no authority.
				if tail, ok := stream.service.(interface{ Joined() <-chan struct{} }); ok {
					select {
					case <-tail.Joined():
					case <-stream.ctx.Done():
					}
				}
			}
			stream.cancel()
			stream.closeErr = stream.service.Close()
			stream.workers.Wait()
			stream.cleanupErr = stream.closeErr
			if joined, ok := stream.service.(interface {
				Joined() <-chan struct{}
				JoinedCleanup() error
			}); ok {
				// Close has joined the same original Service. Its logical result
				// remains retained above; worker cleanup receives only actual
				// physical failure, not ordinary control-tail cancellation.
				stream.cleanupErr = joined.JoinedCleanup()
			}
			// Publish cleanup before notification; the owner joins this channel
			// during global cancellation, when no actor receives events anymore.
			close(stream.closed)
			select {
			case stream.owner.events <- publisherEvent{stream: stream.state, kind: 4, err: stream.cleanupErr}:
			case <-stream.owner.ctx.Done():
			}
		})
	})
}
