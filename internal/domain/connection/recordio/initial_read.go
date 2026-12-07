package recordio

import (
	"bufio"
	"errors"
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// NewInitialRequestReader bounds prefetch to the complete initial Reader flight.
func NewInitialRequestReader(reader io.Reader) *InitialReader {
	return newInitialReader(reader, wire.InitialRequestBytes)
}

// NewInitialResponseReader bounds prefetch to the complete initial Publisher flight.
func NewInitialResponseReader(reader io.Reader) *InitialReader {
	return newInitialReader(reader, wire.InitialResponseBytes)
}

// newInitialReader coalesces only one fixed authentication flight. Its
// limit prevents buffering any following Application record that must remain
// with the authenticated Attachment. Record parsing and owner checks still
// run separately, and fragmented transport retains ordinary Read semantics.
func newInitialReader(reader io.Reader, size int) *InitialReader {
	input := &originalRead{reader: reader}
	return &InitialReader{input: input, buffered: bufio.NewReaderSize(io.LimitReader(input, int64(size)), size)}
}

// InitialReader consumes only a fixed initial request or response flight.
type InitialReader struct {
	input    *originalRead
	buffered *bufio.Reader
}

// ReadRecord reads the next record and retains any accompanying transport error.
func (flight *InitialReader) ReadRecord() (wire.Record, error) {
	record, err := wire.Read(flight.buffered)
	return flight.input.result(record, err)
}

// ReadSingleRecord preserves the original read failure without prefetching
// any plaintext beyond this record. Replacement hands the same reader to the
// next setup stage or to the Stream after commit.
func ReadSingleRecord(reader io.Reader) (wire.Record, error) {
	input := originalRead{reader: reader}
	record, err := wire.Read(&input)
	return input.result(record, err)
}

// ReadFull can discard a failure that arrived with enough bytes. Keep that
// first failure and avoid further physical reads after observing it.
type originalRead struct {
	reader  io.Reader
	failure error
}

func (input *originalRead) Read(body []byte) (int, error) {
	if input.failure != nil {
		return 0, input.failure
	}
	n, err := input.reader.Read(body)
	input.failure = err
	return n, err
}

func (input *originalRead) result(record wire.Record, err error) (wire.Record, error) {
	if input.failure != nil {
		return wire.Record{}, errors.Join(err, input.failure)
	}
	return record, err
}
