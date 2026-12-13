package wire

import (
	"encoding/binary"
	"errors"
	"io"
)

// Read-ahead stops at the fixed envelope header. The original reader retains
// the whole body and following records; body allocation follows validation.
// A partial read can already reveal an invalid prefix, without waiting for
// the length bytes that a malicious peer might never send.
func readRecordHeader(reader io.Reader, maximumBodySize int) (int, error) {
	const prefixSize = len(connectionPrefix)
	var header [prefixSize + 2]byte
	var failure error
	for used := 0; used < len(header); {
		n, err := reader.Read(header[used:])
		if used < prefixSize && used+n >= prefixSize && string(header[:prefixSize]) != connectionPrefix {
			return 0, errors.Join(ErrInvalidRecord, errors.New("native connection record prefix is invalid"), err)
		}
		used += n
		if err != nil {
			if used == len(header) {
				failure = err
				break
			}
			// Preserve ReadFull's per-field truncation and the original cause.
			fieldErr := err
			if err == io.EOF && used != 0 && used != prefixSize {
				fieldErr = io.ErrUnexpectedEOF
			}
			return 0, errors.Join(fieldErr, err)
		}
	}
	size := int(binary.BigEndian.Uint16(header[prefixSize:]))
	if size < commonHeaderSize || size > maximumBodySize {
		return 0, errors.Join(ErrInvalidRecord, errors.New("native connection record body is outside its bound"), failure)
	}
	return size, failure
}
