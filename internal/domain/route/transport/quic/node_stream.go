package quic

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/quic-go/quic-go"
)

// nodeCarrier is the authenticated QUIC byte lane used by the current
// closed Node dial.
type nodeCarrier struct {
	stream       *quic.Stream
	connection   *quic.Conn
	closeOnce    sync.Once
	closeErr     error
	closed       atomic.Bool
	closeReason  string
	closeStarted chan struct{}
	writeMu      sync.Mutex
	writing      int
	writeFailed  bool
	peerRead     error
}

func (carrier *nodeCarrier) Read(buffer []byte) (int, error) {
	if carrier.closed.Load() {
		return 0, closedIOError(carrier.connection)
	}
	n, err := carrier.stream.Read(buffer)
	err = classifyIOError(err)
	if transport.IsPeerRetirementCause(err) {
		carrier.writeMu.Lock()
		if carrier.peerRead == nil {
			carrier.peerRead = err
		}
		carrier.writeMu.Unlock()
	}
	return n, err
}

func (carrier *nodeCarrier) Write(buffer []byte) (int, error) {
	carrier.writeMu.Lock()
	if err := carrier.writeRefusalLocked(); err != nil {
		if carrier.writing == 0 && !carrier.writeFailed {
			err = transport.MarkUnstartedWrite(err)
		}
		carrier.writeMu.Unlock()
		return 0, err
	}
	carrier.writing++
	carrier.writeMu.Unlock()
	n, err := carrier.stream.Write(buffer)
	carrier.writeMu.Lock()
	carrier.writing--
	carrier.writeFailed = carrier.writeFailed || err != nil
	carrier.writeMu.Unlock()
	return n, classifyIOError(err)
}

// Check the native stream owner before calling Write. Its send shutdown can
// be visible while the Route reader is still processing the remote close.
// A write admitted earlier keeps its original result even if QUIC returns zero.
func (carrier *nodeCarrier) writeRefusalLocked() error {
	if carrier.peerRead != nil {
		return carrier.peerRead
	}
	if ctx := carrier.stream.Context(); ctx.Err() != nil {
		if cause := context.Cause(ctx); errors.Is(cause, net.ErrClosed) {
			return classifyIOError(cause)
		}
	}
	if carrier.closed.Load() {
		return closedIOError(carrier.connection)
	}
	return nil
}

func (carrier *nodeCarrier) SetDeadline(deadline time.Time) error {
	return classifyIOError(carrier.stream.SetDeadline(quicDeadline(deadline)))
}

func (carrier *nodeCarrier) Close() error {
	carrier.closeOnce.Do(func() {
		carrier.writeMu.Lock()
		carrier.closed.Store(true)
		carrier.writeMu.Unlock()
		if carrier.closeStarted != nil {
			close(carrier.closeStarted)
		}
		// Physical retirement interrupts outstanding Read/Write. Stream.Close
		// is a directional FIN and forbids concurrent Write; it is not needed
		// before aborting this original connection. Borrowers still join I/O.
		reason := carrier.closeReason
		if reason == "" {
			reason = "carrier-close"
		}
		carrier.closeErr = classifyIOError(carrier.connection.CloseWithError(0, reason))
	})
	return carrier.closeErr
}

var _ transport.Carrier = (*nodeCarrier)(nil)
var _ net.Conn = (*nodeCarrier)(nil)

func (carrier *nodeCarrier) LocalAddr() net.Addr  { return carrier.connection.LocalAddr() }
func (carrier *nodeCarrier) RemoteAddr() net.Addr { return carrier.connection.RemoteAddr() }
func (carrier *nodeCarrier) SetReadDeadline(deadline time.Time) error {
	return classifyIOError(carrier.stream.SetReadDeadline(quicDeadline(deadline)))
}

func (carrier *nodeCarrier) SetWriteDeadline(deadline time.Time) error {
	return classifyIOError(carrier.stream.SetWriteDeadline(quicDeadline(deadline)))
}
