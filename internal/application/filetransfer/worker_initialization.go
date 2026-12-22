package filetransfer

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
)

const workerFrameLimit = 16 << 10
const workerHeaderSize = 9

const (
	snapshotWorkerInit = "ARDSRC01"
	sourceRequestFrame = 7
	sourceBlockFrame   = 8
)

// workerInitialization is volatile, destination-free input. Its nonce is a
// job correlation guard, never evidence that a launch is confined.
type workerInitialization struct {
	mode     WorkerMode
	nonce    [32]byte
	digest   [32]byte
	snapshot []byte
	sourced  bool
}

func readWorkerInitialization(input io.Reader, expected WorkerMode) (workerInitialization, error) {
	var header [77]byte
	if input == nil || (expected != ReaderWorker && expected != PublisherWorker && expected != ByteStreamWorker) {
		return workerInitialization{}, errors.New("document worker initialization is invalid")
	}
	if _, err := io.ReadFull(input, header[:]); err != nil {
		return workerInitialization{}, err
	}
	length := binary.BigEndian.Uint32(header[41:45])
	mode := WorkerMode(header[8])
	switch string(header[:8]) {
	case "ARDTWP01":
		if mode != expected || mode == ByteStreamWorker || length > MaximumBytes || (mode != PublisherWorker && length != 0) {
			return workerInitialization{}, errors.New("document worker initialization is invalid")
		}
	case snapshotWorkerInit:
		if mode != PublisherWorker || expected != PublisherWorker || length != 0 {
			return workerInitialization{}, errors.New("snapshot source worker initialization is invalid")
		}
	case "ARDSWP01":
		if mode != ByteStreamWorker || length != 0 {
			return workerInitialization{}, errors.New("byte-stream worker initialization is invalid")
		}
	default:
		return workerInitialization{}, errors.New("worker initialization is invalid")
	}
	initial := workerInitialization{mode: mode, sourced: string(header[:8]) == snapshotWorkerInit}
	copy(initial.nonce[:], header[9:41])
	copy(initial.digest[:], header[45:77])
	if initial.nonce == [32]byte{} {
		return workerInitialization{}, errors.New("document worker identity is invalid")
	}
	initial.snapshot = make([]byte, length)
	if _, err := io.ReadFull(input, initial.snapshot); err != nil {
		return workerInitialization{}, err
	}
	if sha256.Sum256(initial.snapshot) != initial.digest {
		return workerInitialization{}, errors.New("document worker snapshot is invalid")
	}
	return initial, nil
}

func writeWorkerReadiness(output io.Writer, initial workerInitialization) error {
	var ready [72]byte
	copy(ready[:], "ARDTWR01")
	copy(ready[8:40], initial.nonce[:])
	copy(ready[40:], initial.digest[:])
	return writeWorkerBytes(output, ready[:])
}

type workerFrame struct {
	current *workerStream
	kind    byte
	id      uint32
	body    []byte
}

func readWorkerFrame(input io.Reader) (workerFrame, error) {
	frame, size, err := readWorkerFrameHeader(input)
	if err != nil {
		return workerFrame{}, err
	}
	frame.body = make([]byte, size)
	if _, err := io.ReadFull(input, frame.body); err != nil {
		return workerFrame{}, err
	}
	return frame, nil
}

func (owner *workerMultiplexer) readFrame(input io.Reader) (workerFrame, error) {
	if !owner.initial.sourced {
		return readWorkerFrame(input)
	}
	frame, size, err := readWorkerFrameHeader(input)
	if err != nil {
		return workerFrame{}, err
	}
	if frame.kind == sourceBlockFrame && size > 0 {
		frame.body, err = owner.blocks.read(input, size)
	} else {
		frame.body = make([]byte, size)
		_, err = io.ReadFull(input, frame.body)
	}
	return frame, err
}

func readWorkerFrameHeader(input io.Reader) (workerFrame, uint32, error) {
	var header [workerHeaderSize]byte
	return readWorkerHeaderInto(input, header[:])
}

func readWorkerHeaderInto(input io.Reader, header []byte) (workerFrame, uint32, error) {
	if _, err := io.ReadFull(input, header); err != nil {
		return workerFrame{}, 0, err
	}
	kind, id, size := header[0], binary.BigEndian.Uint32(header[1:5]), binary.BigEndian.Uint32(header[5:])
	valid := id != 0 && ((kind == 1 || kind == 4) && size == 0 || kind == 2 && size > 0 && size <= workerFrameLimit || kind == 3 && size == 4 || kind == 5 && size == 1 || kind == sourceBlockFrame && size <= workerFrameLimit)
	if !valid {
		return workerFrame{}, 0, errors.New("document worker frame is invalid")
	}
	return workerFrame{kind: kind, id: id}, size, nil
}

func putWorkerHeader(header []byte, kind byte, id uint32, size int) {
	header[0] = kind
	binary.BigEndian.PutUint32(header[1:5], id)
	binary.BigEndian.PutUint32(header[5:9], uint32(size))
}

func writeWorkerFrame(output io.Writer, frame workerFrame) error {
	var header [workerHeaderSize]byte
	putWorkerHeader(header[:], frame.kind, frame.id, len(frame.body))
	if err := writeWorkerBytes(output, header[:]); err != nil {
		return err
	}
	return writeWorkerBytes(output, frame.body)
}

func writeWorkerBytes(output io.Writer, body []byte) error {
	for len(body) > 0 {
		n, err := output.Write(body)
		if n < 0 || n > len(body) {
			return io.ErrShortWrite
		}
		body = body[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}
