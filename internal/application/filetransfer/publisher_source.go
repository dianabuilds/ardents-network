package filetransfer

import (
	"errors"
	"fmt"
	"io"
)

type snapshotRead struct {
	id    uint32
	block []byte
	err   error
}

func (owner *publisherConnections) supplySnapshotBlock(stream *publisherStream) error {
	if owner.source == nil || stream.sourceReading || stream.sourceEOF || len(stream.sourcePending) != 0 || stream.receiveCredit == 0 {
		return errors.New("publisher worker requested an unsolicited snapshot block")
	}
	remaining := owner.sourceSize - stream.sourceOffset
	if stream.failed || remaining == 0 {
		return owner.endSnapshot(stream)
	}
	if stream.sourceBuffer == nil {
		stream.sourceBuffer = make([]byte, min(owner.sourceSize, workerFrameLimit))
	}
	size := min(remaining, workerFrameLimit, int64(stream.receiveCredit))
	block := stream.sourceBuffer[:size:size]
	id, offset := stream.id, stream.sourceOffset
	source, completed := owner.source, owner.sourceReads
	stream.sourceReading = true
	owner.sourceReaders.Go(func() {
		n, err := source.ReadAt(block, offset)
		read := snapshotRead{id: id, block: block}
		if n != len(block) && err == nil {
			err = io.ErrUnexpectedEOF
		}
		if err != nil && (n != len(block) || !errors.Is(err, io.EOF)) {
			read.err = fmt.Errorf("retained Publisher snapshot read failed: %w", err)
		}
		completed <- read
	})
	return nil
}

func (owner *publisherConnections) finishSnapshotRead(read snapshotRead) error {
	if read.err != nil {
		clear(read.block)
		return read.err
	}
	stream := owner.byID[read.id]
	if stream == nil || !stream.sourceReading {
		clear(read.block)
		return errors.New("publisher snapshot read has no active stream")
	}
	stream.sourceReading = false
	if stream.workerEOF {
		clear(read.block)
		return nil
	}
	if stream.failed {
		// The Service has stopped but its worker still awaits this reply.
		clear(read.block)
		return owner.endSnapshot(stream)
	}
	stream.sourcePending = read.block
	stream.sourceOffset += int64(len(read.block))
	return owner.frame(workerFrame{kind: sourceBlockFrame, id: stream.id, body: read.block})
}

func (owner *publisherConnections) endSnapshot(stream *publisherStream) error {
	stream.sourceEOF = true
	return owner.frame(workerFrame{kind: sourceBlockFrame, id: stream.id})
}
