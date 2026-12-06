package transport

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"sync"
)

// tlsRecordBatch collects the ciphertext emitted by one explicit application
// write. TLS still owns record construction and sequence numbers. The caller
// lends the buffer for this write and owns its joined retirement.
type tlsRecordBatch struct {
	net.Conn
	limit   int
	retain  func() ([]byte, func(), error)
	writer  sync.Mutex
	mu      sync.Mutex
	staged  []byte
	failure error
}

// BatchTLSRecords wraps an original lower stream with a fixed reserved limit.
// Handshake and ordinary TLS output pass directly through the original owner.
// Retain lends at least limit bytes of capacity until the returned release.
func BatchTLSRecords(raw net.Conn, limit int, retain func() ([]byte, func(), error)) net.Conn {
	return &tlsRecordBatch{Conn: raw, limit: min(limit, 64<<10), retain: retain}
}

func (batch *tlsRecordBatch) Write(body []byte) (int, error) {
	batch.mu.Lock()
	defer batch.mu.Unlock()
	if batch.failure != nil {
		return 0, batch.failure
	}
	if batch.staged == nil {
		return batch.Conn.Write(body)
	}
	if len(body) > cap(batch.staged)-len(batch.staged) {
		batch.failure = errors.New("TLS ciphertext exceeds its reserved frame capacity")
		return 0, batch.failure
	}
	batch.staged = append(batch.staged, body...)
	return len(body), nil
}

// WriteTLSBatch writes one bounded plaintext message. On failure the same
// attachment cannot write again: TLS may already have advanced its ciphertext
// sequence numbers. A partial lower write grants no plaintext completion.
func WriteTLSBatch(secured *tls.Conn, body []byte) (int, error) {
	if secured == nil {
		return 0, errors.New("TLS record writer is unavailable")
	}
	batch, ok := secured.NetConn().(*tlsRecordBatch)
	if !ok {
		if len(body) > 16<<10 {
			return 0, errors.New("TLS record batch has no retained transport")
		}
		return secured.Write(body)
	}
	batch.writer.Lock()
	defer batch.writer.Unlock()
	if len(body) <= 16<<10 {
		return secured.Write(body)
	}
	if batch.retain == nil {
		return 0, errors.New("TLS record batch has no original reservation")
	}
	state := secured.ConnectionState()
	if !state.HandshakeComplete || state.Version != tls.VersionTLS13 {
		return 0, errors.New("TLS record batch requires an established TLS 1.3 connection")
	}
	if len(body) >= batch.limit {
		return 0, errors.New("TLS plaintext exceeds its reserved frame capacity")
	}
	buffer, release, err := batch.retain()
	if err != nil {
		return 0, err
	}
	defer release()
	if cap(buffer) < batch.limit {
		return 0, errors.New("TLS ciphertext exceeds its reserved frame capacity")
	}
	batch.mu.Lock()
	if batch.failure != nil {
		err := batch.failure
		batch.mu.Unlock()
		return 0, err
	}
	batch.staged = buffer[:0:batch.limit]
	batch.mu.Unlock()
	accepted, err := secured.Write(body)
	batch.mu.Lock()
	defer batch.mu.Unlock()
	encoded := batch.staged
	batch.staged = nil
	defer clear(encoded)
	if err = errors.Join(err, batch.failure); err == nil && accepted != len(body) {
		err = io.ErrShortWrite
	}
	if err == nil {
		written, writeErr := batch.Conn.Write(encoded)
		err = writeErr
		if err == nil && written != len(encoded) {
			err = io.ErrShortWrite
		}
	}
	batch.failure = err
	if err != nil {
		return 0, err
	}
	return accepted, nil
}
