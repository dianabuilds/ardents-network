package recordio

import (
	"errors"
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// One reader actor owns the prefetch and lazily acquired body scratch.
// Every prefetched record still crosses the Stream's original-owner commit
// barrier. The receive/replay ledger keeps its separate 256 KiB bound.
type StreamReader struct {
	reader     io.Reader
	buffer     [16 << 10]byte // One full TLS plaintext record.
	body       []byte
	start, end int
	received   int
	failure    error
	continuous bool
}

// NewStreamReader binds one record reader to the actor's physical input.
func NewStreamReader(reader io.Reader) *StreamReader {
	return &StreamReader{reader: reader}
}

// NewContinuousStreamReader selects ordinary byte-stream framing.
func NewContinuousStreamReader(reader io.Reader) *StreamReader {
	return &StreamReader{reader: reader, continuous: true}
}

// Read supplies plaintext to the wire decoder.
func (input *StreamReader) Read(body []byte) (int, error) {
	// Count bytes delivered to the decoder, excluding prefetched successors.
	n, err := input.read(body)
	input.received += n
	return n, err
}

func (input *StreamReader) read(body []byte) (int, error) {
	if input.failure != nil {
		return 0, input.failure
	}
	if len(body) == 0 {
		return 0, nil
	}
	if input.start < input.end {
		return input.consume(body), nil
	}
	if len(body) >= len(input.buffer) {
		n, err := input.reader.Read(body)
		input.failure = err
		return n, err
	}
	n, err := input.reader.Read(input.buffer[:])
	input.start, input.end, input.failure = 0, n, err
	return input.consume(body), err
}

func (input *StreamReader) consume(body []byte) int {
	n := copy(body, input.buffer[input.start:input.end])
	clear(input.buffer[input.start : input.start+n])
	input.start += n
	return n
}

// ReadRecord reads one Stream record and reports the plaintext bytes consumed.
// Data.Payload belongs to this reader until the next ReadRecord or Discard.
func (input *StreamReader) ReadRecord() (wire.StreamRecord, int, error) {
	// Only an empty TLS tail can qualify for the truncation exception.
	input.received = 0
	record, err := wire.ReadBorrowedStream(input, &input.body, input.continuous)
	if input.failure != nil {
		// ReadFull can hide an error accompanying enough bytes. A complete
		// buffered record must not hide that original transport/owner failure.
		return wire.StreamRecord{}, input.received, errors.Join(err, input.failure)
	}
	return record, input.received, err
}

// Discard clears the reader scratch space and drops its transport reference.
func (input *StreamReader) Discard() {
	clear(input.body)
	input.body = nil
	clear(input.buffer[:])
	input.start, input.end = 0, 0
	input.reader = nil
}
