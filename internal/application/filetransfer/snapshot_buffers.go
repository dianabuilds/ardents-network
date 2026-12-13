package filetransfer

import (
	"errors"
	"io"
)

// Each attachment has one reader and its own free list. Only that reader
// allocates. The writer and the event loop can independently return blocks.
type snapshotBuffers struct {
	free      chan []byte
	allocated int
}

func (buffers *snapshotBuffers) read(input io.Reader, size uint32) ([]byte, error) {
	var block []byte
	select {
	case block = <-buffers.free:
	default:
		if buffers.allocated == cap(buffers.free) {
			return nil, errors.New("snapshot frame storage exhausted")
		}
		buffers.allocated++
		block = make([]byte, workerFrameLimit)
	}
	block = block[:size]
	if _, err := io.ReadFull(input, block); err != nil {
		buffers.release(block)
		return nil, err
	}
	return block, nil
}

func (buffers *snapshotBuffers) release(block []byte) {
	if len(block) != 0 {
		clear(block)
		buffers.free <- block
	}
}
