package filetransfer

import (
	"context"
	"errors"
	"io"
	"math"
	"slices"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

const publisherOpenLimit = 256
const publisherActiveLimit = 64

const publisherSnapshotWriteLimit = 3 * workerFrameLimit

// PublisherWorkerResult reports the completed exchange, retained source read
// failure, and original physical Service cleanup. The exchange includes read
// failures. The source receipt also survives an externally stopped exchange.
type PublisherWorkerResult struct {
	Exchange       error
	SnapshotRead   error
	ServiceCleanup error
}

// ServeWorkerConnections transfers already-admitted Service Connections to one
// initialized Publisher worker. It never opens a Route or selects a destination.
// Ownership of a stream transfers only when it is received from incoming; the
// sender retains streams still waiting there. Closing incoming drains received
// streams. Cancellation interrupts and joins all received stream I/O.
// Endpoint still owns current-job/Grant validation and joined cgroup cleanup.
func ServeWorkerConnections(ctx context.Context, attachment io.ReadWriteCloser, incoming <-chan endpointstream.Stream) PublisherWorkerResult {
	return serveWorkerConnections(ctx, attachment, incoming, nil, 0)
}

// ServeWorkerSnapshot supplies an already retained immutable source to the
// qualified worker. Each admitted Connection starts at its own position.
func ServeWorkerSnapshot(ctx context.Context, attachment io.ReadWriteCloser, incoming <-chan endpointstream.Stream, source io.ReaderAt, size int64) PublisherWorkerResult {
	if source == nil || size < 0 {
		return PublisherWorkerResult{Exchange: errors.New("publisher snapshot source is unavailable")}
	}
	return serveWorkerConnections(ctx, attachment, incoming, source, size)
}

func serveWorkerConnections(ctx context.Context, attachment io.ReadWriteCloser, incoming <-chan endpointstream.Stream, source io.ReaderAt, size int64) (result PublisherWorkerResult) {
	if ctx == nil || attachment == nil || incoming == nil {
		return PublisherWorkerResult{Exchange: errors.New("document Publisher Connections are unavailable")}
	}
	if ctx.Err() != nil {
		return PublisherWorkerResult{Exchange: errors.Join(ctx.Err(), attachment.Close())}
	}
	owner := newPublisherConnections(ctx, attachment, source != nil)
	owner.source, owner.sourceSize = source, size
	if source != nil {
		// Each active stream reserves at most one result. Readers can always
		// finish, including after cancellation stops the receiving loop.
		owner.sourceReads = make(chan snapshotRead, publisherActiveLimit)
	}
	callbackDone := make(chan struct{})
	stop := context.AfterFunc(owner.ctx, func() { defer close(callbackDone); _ = owner.closeAttachment() })
	defer func() {
		attachmentErr, serviceErr, lateReadErr := owner.close()
		if !stop() {
			<-callbackDone
		}
		result.Exchange = errors.Join(result.Exchange, attachmentErr, lateReadErr, ctx.Err())
		result.SnapshotRead = errors.Join(result.SnapshotRead, lateReadErr)
		result.ServiceCleanup = serviceErr
	}()
	for {
		if err := owner.ctx.Err(); err != nil {
			return PublisherWorkerResult{Exchange: err}
		}
		if incoming == nil && len(owner.streams) == 0 {
			return PublisherWorkerResult{}
		}
		var admissions <-chan endpointstream.Stream
		if len(owner.streams) < publisherOpenLimit {
			admissions = incoming
		}
		var changed *publisherStream
		select {
		case <-ctx.Done():
			return PublisherWorkerResult{Exchange: ctx.Err()}
		case read := <-owner.sourceReads:
			if err := owner.finishSnapshotRead(read); err != nil {
				return PublisherWorkerResult{Exchange: err, SnapshotRead: read.err}
			}
			changed = owner.byID[read.id]
		case stream, ok := <-admissions:
			if !ok {
				incoming = nil
				continue
			}
			if stream == nil {
				return PublisherWorkerResult{Exchange: errors.New("document Publisher received an absent Connection")}
			}
			owner.streams = append(owner.streams, owner.startStream(stream))
			continue
		case event := <-owner.events:
			if err := owner.fromService(event); err != nil {
				return PublisherWorkerResult{Exchange: err}
			}
			changed = event.stream
		case event := <-owner.frames:
			if event.err != nil {
				return PublisherWorkerResult{Exchange: errors.New("document Publisher worker exchange was interrupted")}
			}
			if err := owner.fromWorker(event.frame); err != nil {
				return PublisherWorkerResult{Exchange: err}
			}
			changed = owner.byID[event.frame.id]
		}
		if err := owner.advance(changed); err != nil {
			return PublisherWorkerResult{Exchange: err}
		}
	}
}

type publisherStream struct {
	io            *publisherStreamIO
	id            uint32
	request       []byte
	requestReady  bool
	failed        bool
	ioClosed      bool
	workerClosed  bool
	workerEOF     bool
	remoteClean   bool
	responseEOF   bool
	writePending  bool
	writeSize     uint32
	receiveCredit uint32
	sendCredit    uint32
	responseBytes uint32
	sourceOffset  int64
	sourceReading bool
	sourceBuffer  []byte
	sourcePending []byte
	sourceEOF     bool
	tail          []byte
	queue         []byte
	head          int
	queued        int
}

func (owner *publisherConnections) advance(stream *publisherStream) error {
	if owner.ctx.Err() != nil {
		return owner.ctx.Err()
	}
	minimumWrite := 1
	if owner.source != nil {
		minimumWrite = publisherSnapshotWriteLimit
	}
	if stream.id != 0 && !stream.failed && !stream.writePending && !stream.responseEOF {
		if stream.queued >= minimumWrite || (stream.queued > 0 && stream.workerEOF) {
			var body []byte
			if owner.source != nil {
				// A full write leaves credit for just one verified echo.
				// Keep that echo separately until this borrow ends.
				size := min(stream.queued, publisherSnapshotWriteLimit)
				body = stream.queue[:size:size]
			} else {
				size := min(stream.queued, workerFrameLimit)
				body = make([]byte, size)
				first := copy(body, stream.queue[stream.head:min(stream.head+size, len(stream.queue))])
				copy(body[first:], stream.queue[:size-first])
				stream.head = (stream.head + size) % len(stream.queue)
			}
			stream.queued -= len(body)
			stream.writePending, stream.writeSize = true, uint32(len(body))
			stream.io.writes <- publisherWrite{body: body}
		} else if stream.queued == 0 && stream.workerEOF {
			stream.writePending = true
			stream.io.writes <- publisherWrite{eof: true}
		}
	}
	if stream.workerEOF && !stream.workerClosed && (stream.failed || stream.responseEOF && stream.remoteClean) {
		terminal := byte(0)
		if stream.failed {
			terminal = 1
		}
		if err := owner.frame(workerFrame{kind: 5, id: stream.id, body: []byte{terminal}}); err != nil {
			return err
		}
		stream.workerClosed = true
		if stream.failed {
			stream.io.close()
		} else {
			stream.io.finish()
		}
	}
	if stream.ioClosed && !stream.sourceReading && (stream.id == 0 || stream.workerClosed) {
		if stream.id != 0 {
			delete(owner.byID, stream.id)
			owner.active--
		}
		clear(stream.queue)
		clear(stream.sourceBuffer)
		stream.sourceBuffer, stream.sourcePending = nil, nil
		index := slices.Index(owner.streams, stream)
		owner.streams = slices.Delete(owner.streams, index, index+1)
		// One event can free at most one active slot. Only a full
		// worker could have ready requests waiting before this event.
		if stream.id == 0 || owner.active != publisherActiveLimit-1 {
			return nil
		}
		stream = nil
		for _, waiting := range owner.streams {
			if waiting.id == 0 && waiting.requestReady && !waiting.failed {
				stream = waiting
				break
			}
		}
		if stream == nil {
			return nil
		}
	} else if stream.id != 0 || !stream.requestReady || stream.failed || owner.active >= publisherActiveLimit {
		return nil
	}

	// With spare capacity every earlier ready request already has an ID.
	if owner.lastID > math.MaxUint32-2 {
		return errors.New("document Publisher stream IDs are exhausted")
	}
	if owner.lastID == 0 {
		owner.lastID = 1
	} else {
		owner.lastID += 2
	}
	stream.id = owner.lastID
	stream.receiveCredit, stream.sendCredit = workerCredit, workerCredit-uint32(len(stream.request))
	queueSize := workerCredit
	if owner.source != nil {
		queueSize = publisherSnapshotWriteLimit
	}
	stream.queue = make([]byte, queueSize)
	owner.byID[stream.id] = stream
	owner.active++
	if err := owner.frame(workerFrame{kind: 1, id: stream.id}); err != nil {
		return err
	}
	if len(stream.request) > 0 {
		if err := owner.frame(workerFrame{kind: 2, id: stream.id, body: stream.request}); err != nil {
			return err
		}
	}
	stream.request = nil
	return owner.frame(workerFrame{kind: 4, id: stream.id})
}

func (owner *publisherConnections) frame(frame workerFrame) error {
	if owner.ctx.Err() != nil {
		return owner.ctx.Err()
	}
	if err := writeWorkerFrame(owner.attachment, frame); err != nil {
		return errors.New("document Publisher worker forwarding was interrupted")
	}
	return nil
}
