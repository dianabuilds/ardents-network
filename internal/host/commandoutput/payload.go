package commandoutput

import "io"

// Cover short reports without reserving more up front than the initial
// ReadAll buffer. Larger declarations are valid but do not predict input.
const maxExactPayloadBytes = 512

// readOutputPayload consumes only the declared body. The next read belongs
// to the owner watcher, which must start only after a complete body.
func readOutputPayload(input io.Reader, size int) ([]byte, error) {
	if size <= maxExactPayloadBytes {
		raw := make([]byte, size)
		_, err := io.ReadFull(input, raw)
		return raw, err
	}
	raw, err := io.ReadAll(io.LimitReader(input, int64(size)))
	if err == nil && len(raw) != size {
		err = io.ErrUnexpectedEOF
	}
	return raw, err
}
