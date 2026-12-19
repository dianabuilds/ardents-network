//go:build join_limits

package transport

import (
	"crypto/tls"
	"errors"
	"net"
)

// RetainedTLSReady requires an established TLS writer with enough room
// for an entire enclosing frame. Inspect outside the framing locks.
func RetainedTLSReady(conn net.Conn, minimum int) bool {
	var c *retainedConn
	switch w := conn.(type) {
	case *retainedConn:
		c = w
	case *retainedHalfClose:
		c = w.retainedConn
	default:
		return false
	}
	secured, ok := c.Conn.(*tls.Conn)
	if !ok || c.closed.Load() || minimum < 1 {
		return false
	}
	state := secured.ConnectionState()
	if !state.HandshakeComplete || state.Version != tls.VersionTLS13 || TLSWriteLimit(secured) < minimum {
		return false
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.writeLimit == 0 || c.writeLimit >= minimum
}

// RetainBoundedTLS uses the normal serialized TLS writer with a stricter
// post-handshake plaintext limit. Never round up a smaller physical limit.
func RetainBoundedTLS(conn *tls.Conn, limit int) (net.Conn, error) {
	if conn == nil || limit < 1 {
		return nil, errors.New("missing nested TLS stream or bound")
	}
	state := conn.ConnectionState()
	if !state.HandshakeComplete || state.Version != tls.VersionTLS13 || limit > TLSWriteLimit(conn) {
		return nil, errors.New("unsupported nested TLS record capacity")
	}
	return &retainedConn{Conn: conn, writeLimit: limit}, nil
}
