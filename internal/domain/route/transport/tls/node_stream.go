package tls

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// nodeCarrier owns physical Node-Carrier retirement. Carrier Close
// aborts all multiplexed lanes; it is not a directional EOF or Service success.
// Closing the actual socket interrupts I/O without attempting another TLS
// notification after a peer reset. Lane owners still join all their workers.
type nodeCarrier struct {
	*tls.Conn
	closed  atomic.Bool
	once    sync.Once
	failure error
	socket  *nativeSocket
}

func (carrier *nodeCarrier) Close() error {
	carrier.once.Do(func() {
		carrier.closed.Store(true)
		carrier.failure = carrier.Conn.NetConn().Close()
	})
	return carrier.failure
}

func (carrier *nodeCarrier) Read(value []byte) (int, error) {
	if carrier.closed.Load() {
		return 0, net.ErrClosed
	}
	n, err := carrier.Conn.Read(value)
	if carrier.socket != nil && (err == io.EOF || err == io.ErrUnexpectedEOF || transport.IsPeerRetirementCause(err)) {
		carrier.socket.sealPeerRead(err)
	}
	return n, err
}

// A read terminal closes Node Carrier write admission. This cause can only
// describe a refused write. The original read error remains available.
type peerReadRefusal struct{ cause error }

func (err *peerReadRefusal) Error() string        { return err.cause.Error() }
func (err *peerReadRefusal) Unwrap() error        { return err.cause }
func (err *peerReadRefusal) Is(target error) bool { return target == net.ErrClosed }

func (carrier *nodeCarrier) Write(value []byte) (int, error) {
	if carrier.closed.Load() {
		if carrier.socket != nil {
			observed := carrier.socket.observe()
			if observed.closed && !observed.failed && observed.active == 0 {
				return 0, transport.MarkUnstartedWrite(net.ErrClosed)
			}
		}
		return 0, net.ErrClosed
	}
	if carrier.socket == nil {
		return carrier.Conn.Write(value)
	}
	before := carrier.socket.observe()
	if before.peerRead != nil {
		var err error = &peerReadRefusal{cause: before.peerRead}
		if before.active == 0 && !before.failed {
			err = transport.MarkUnstartedWrite(err)
		}
		return 0, err
	}
	n, err := carrier.Conn.Write(value)
	after := carrier.socket.observe()
	var refusal *socketWriteRefusal
	if n == 0 && errors.As(err, &refusal) && !before.failed && !after.failed &&
		before.active == 0 && after.active == 0 && before.attempts == after.attempts {
		if after.peerRead != nil {
			err = transport.MarkUnstartedWrite(&peerReadRefusal{cause: after.peerRead})
		} else if after.closed {
			err = transport.MarkUnstartedWrite(err)
		}
	}
	return n, err
}
