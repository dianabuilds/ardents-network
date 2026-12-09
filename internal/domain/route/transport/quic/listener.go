package quic

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/quic-go/quic-go"
)

// ListenShared opens the exact UDP listener with one ordered stream per peer,
// shared authentication and bounded arrival-owned handshake reservations.
func ListenShared(endpoint string, certificate tls.Certificate, verify transport.ClosedSharedPeerVerifier, handshakeLimit uint16) (transport.ClosedSharedCarrierListener, error) {
	if err := transport.ValidateSharedListener(endpoint, certificate, verify, handshakeLimit); err != nil {
		return nil, err
	}
	socket, err := net.ListenPacket("udp", endpoint)
	if err != nil {
		return nil, err
	}
	return serveShared(socket, certificate, verify, handshakeLimit)
}

// serveShared serves the shared listener on one already bound UDP socket. The
// caller of ListenShared binds the literal endpoint; a test can supply a
// socket that stands in front of a network address translation.
func serveShared(socket net.PacketConn, certificate tls.Certificate, verify transport.ClosedSharedPeerVerifier, handshakeLimit uint16) (transport.ClosedSharedCarrierListener, error) {
	handshakes := make(chan struct{}, handshakeLimit)
	physical := &quic.Transport{Conn: socket, ConnContext: handshakeContext(handshakes)}
	listener, err := physical.Listen(transport.SharedServerTLS(certificate), serverConfig())
	if err != nil {
		return nil, errors.Join(err, physical.Close(), socket.Close())
	}
	lifetime, stop := context.WithCancel(context.Background())
	return &sharedListener{
		listener: listener, transport: physical, socket: socket, verify: verify,
		lifetime: lifetime, stop: stop, results: make(chan handshakeResult, handshakeLimit),
	}, nil
}

type handshakeContextKey struct{}

type handshakeReservation struct {
	slots    chan struct{}
	arrived  time.Time
	stop     func() bool
	released chan struct{}
}

func handshakeContext(slots chan struct{}) func(context.Context, *quic.ClientInfo) (context.Context, error) {
	return func(ctx context.Context, _ *quic.ClientInfo) (context.Context, error) {
		select {
		case slots <- struct{}{}:
			reservation := &handshakeReservation{slots: slots, arrived: time.Now(), released: make(chan struct{})}
			reservation.stop = context.AfterFunc(ctx, reservation.releaseSlot)
			return context.WithValue(ctx, handshakeContextKey{}, reservation), nil
		default:
			return nil, errors.New("closed shared carrier handshake capacity is unavailable")
		}
	}
}

// take transfers the existing reservation from the QUIC connection context
// to the dispatch worker. A disconnected peer cannot free an in-flight slot
// while classification or cleanup still uses it.
func (reservation *handshakeReservation) take() bool {
	if reservation.stop() {
		return true
	}
	<-reservation.released
	return false
}

func (reservation *handshakeReservation) releaseSlot() {
	<-reservation.slots
	close(reservation.released)
}

type handshakeResult struct {
	carrier     transport.ClosedSharedCarrier
	err         error
	reservation *handshakeReservation
}

type sharedListener struct {
	listener  *quic.Listener
	transport *quic.Transport
	socket    net.PacketConn
	verify    transport.ClosedSharedPeerVerifier

	lifetime context.Context
	stop     context.CancelFunc
	results  chan handshakeResult

	mu         sync.Mutex
	started    bool
	closed     bool
	timeout    time.Duration
	acceptErr  error
	cleanupErr error
	pump       sync.WaitGroup
	workers    sync.WaitGroup
	waiters    sync.WaitGroup
	closeOnce  sync.Once
	closeErr   error
}

// Accept transfers the next completed carrier. The first valid call fixes
// the per-arrival budget. Individual caller cancellation ends only its wait.
func (listener *sharedListener) Accept(ctx context.Context, handshakeTimeout time.Duration) (transport.ClosedSharedCarrier, error) {
	if err := transport.ValidateSharedAcceptance(ctx, handshakeTimeout); err != nil {
		return transport.ClosedSharedCarrier{}, err
	}
	listener.mu.Lock()
	err := listener.acceptFailureLocked(ctx)
	if err == nil && listener.started && listener.timeout != handshakeTimeout {
		err = errors.New("closed shared carrier acceptance timeout differs")
	}
	if err == nil {
		if !listener.started {
			listener.started, listener.timeout = true, handshakeTimeout
			listener.pump.Add(1)
			go listener.dispatch(handshakeTimeout)
		}
		listener.waiters.Add(1)
	}
	listener.mu.Unlock()
	if err != nil {
		return transport.ClosedSharedCarrier{}, err
	}
	defer listener.waiters.Done()

	select {
	case result := <-listener.results:
		defer result.reservation.releaseSlot()
		listener.mu.Lock()
		err := listener.acceptFailureLocked(ctx)
		listener.mu.Unlock()
		if err != nil && result.carrier.Connection != nil {
			if closeErr := listener.closeOwned(result.carrier.Connection.Close()); closeErr != nil {
				return transport.ClosedSharedCarrier{}, errors.Join(err, closeErr)
			}
			return transport.ClosedSharedCarrier{}, err
		}
		if err != nil {
			return transport.ClosedSharedCarrier{}, err
		}
		return result.carrier, result.err
	case <-ctx.Done():
	case <-listener.lifetime.Done():
	}
	listener.mu.Lock()
	defer listener.mu.Unlock()
	return transport.ClosedSharedCarrier{}, listener.acceptFailureLocked(ctx)
}

func (listener *sharedListener) acceptFailureLocked(ctx context.Context) error {
	if err := errors.Join(listener.acceptErr, listener.cleanupErr); err != nil {
		return err
	}
	if listener.closed {
		return net.ErrClosed
	}
	return ctx.Err()
}

func (listener *sharedListener) dispatch(timeout time.Duration) {
	defer listener.pump.Done()
	for listener.lifetime.Err() == nil {
		connection, err := listener.listener.Accept(listener.lifetime)
		if err != nil {
			listener.mu.Lock()
			if listener.lifetime.Err() == nil || !transport.IsSharedListenerStop(err) {
				listener.acceptErr = err
			}
			listener.mu.Unlock()
			listener.stop()
			return
		}
		reservation, _ := connection.Context().Value(handshakeContextKey{}).(*handshakeReservation)
		if reservation == nil || !reservation.take() {
			_ = listener.closeOwned(connection.CloseWithError(1, "handshake-capacity-unavailable"))
			continue
		}
		listener.workers.Add(1)
		go listener.complete(connection, reservation, timeout)
	}
}

func (listener *sharedListener) complete(connection *quic.Conn, reservation *handshakeReservation, timeout time.Duration) {
	defer listener.workers.Done()
	carrier, err := listener.finishCarrier(connection, reservation.arrived.Add(timeout))
	// The queued result still owns one of the original reservations. Its
	// capacity is returned only on handoff or joined disposal.
	select {
	case listener.results <- handshakeResult{carrier: carrier, err: err, reservation: reservation}:
	case <-listener.lifetime.Done():
		if carrier.Connection != nil {
			_ = listener.closeOwned(carrier.Connection.Close())
		}
		reservation.releaseSlot()
	}
}

func (listener *sharedListener) closeOwned(err error) error {
	if err != nil {
		listener.mu.Lock()
		listener.cleanupErr = errors.Join(listener.cleanupErr, err)
		listener.mu.Unlock()
		listener.stop()
	}
	return err
}

func (listener *sharedListener) finishCarrier(connection *quic.Conn, deadline time.Time) (transport.ClosedSharedCarrier, error) {
	if !time.Now().Before(deadline) {
		return transport.ClosedSharedCarrier{}, errors.Join(transport.MarkSharedPeerFailure(context.DeadlineExceeded),
			listener.closeOwned(connection.CloseWithError(1, "carrier-handshake-expired")))
	}
	classified, err := transport.ClassifySharedTLS(connection.ConnectionState().TLS, listener.verify)
	if err != nil {
		return transport.ClosedSharedCarrier{}, errors.Join(transport.MarkSharedPeerFailure(err),
			listener.closeOwned(connection.CloseWithError(1, "carrier-peer-invalid")))
	}
	attempt, cancel := context.WithDeadline(listener.lifetime, deadline)
	defer cancel()
	stream, err := connection.AcceptStream(attempt)
	if err = errors.Join(err, attempt.Err()); err != nil {
		return transport.ClosedSharedCarrier{}, errors.Join(transport.MarkSharedPeerFailure(err),
			listener.closeOwned(connection.CloseWithError(1, "carrier-stream-invalid")))
	}
	var carrier net.Conn = &roleCarrier{stream: stream, connection: connection}
	if classified.Kind == transport.ClosedSharedNode {
		// Preserve the original accepted-side close reason while retaining a
		// Node type with no role-exporter capability. Close still interrupts
		// the original connection; it never calls concurrent Stream.Close.
		carrier = &nodeCarrier{stream: stream, connection: connection, closeReason: "role-close"}
	}
	if err := carrier.SetDeadline(deadline); err != nil {
		return transport.ClosedSharedCarrier{}, errors.Join(transport.MarkSharedPeerFailure(err), listener.closeOwned(carrier.Close()))
	}
	if err := carrier.SetDeadline(time.Time{}); err != nil {
		return transport.ClosedSharedCarrier{}, errors.Join(transport.MarkSharedPeerFailure(err), listener.closeOwned(carrier.Close()))
	}
	classified.Connection = carrier
	return classified, nil
}

func (listener *sharedListener) Close() error {
	listener.closeOnce.Do(func() {
		listener.mu.Lock()
		listener.closed = true
		listener.mu.Unlock()
		listener.stop()
		listenErr := listener.listener.Close()
		listener.pump.Wait()
		listener.workers.Wait()
		listener.waiters.Wait()
		close(listener.results)
		for result := range listener.results {
			if result.carrier.Connection != nil {
				_ = listener.closeOwned(result.carrier.Connection.Close())
			}
			result.reservation.releaseSlot()
		}
		// Close never-dispatched arrivals before stopping the transport so their
		// original peers are notified and their context-owned slots return.
		var drainErr error
		for {
			connection, err := listener.listener.Accept(context.Background())
			if err != nil {
				if !transport.IsSharedListenerStop(err) && !errors.Is(listener.acceptErr, err) {
					drainErr = err
				}
				break
			}
			_ = listener.closeOwned(connection.CloseWithError(1, "carrier-listener-closed"))
			if reservation, _ := connection.Context().Value(handshakeContextKey{}).(*handshakeReservation); reservation != nil {
				<-reservation.released
			}
		}
		listener.closeErr = errors.Join(listenErr, listener.transport.Close(), listener.socket.Close(), listener.cleanupErr, listener.acceptErr, drainErr)
	})
	return listener.closeErr
}

var _ transport.ClosedSharedCarrierListener = (*sharedListener)(nil)
