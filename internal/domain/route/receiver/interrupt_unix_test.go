//go:build linux || darwin

package receiver

import (
	"errors"
	"net"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

type interruptListener struct {
	transport.ClosedSharedCarrierListener
	closed chan struct{}
}

func (listener *interruptListener) Close() error {
	close(listener.closed)
	return nil
}

type interruptConn struct {
	net.Conn
	started chan<- struct{}
	hold    <-chan struct{}
}

func (conn *interruptConn) Close() error {
	conn.started <- struct{}{}
	if conn.hold != nil {
		<-conn.hold
	}
	return conn.Conn.Close()
}

func TestReceiverInterruptJoinsIndependentConnectionsBeforeListener(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const count = 8
		started := make(chan struct{}, 2*count)
		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		defer release()
		listener := &interruptListener{closed: make(chan struct{})}
		receiver := &Receiver{listener: listener, connections: make(map[net.Conn]struct{}, count)}
		for i := range count {
			conn, peer := net.Pipe()
			t.Cleanup(func() { _ = peer.Close() })
			accepted := &interruptConn{Conn: conn, started: started}
			if i == 0 {
				accepted.hold = hold
			}
			receiver.connections[accepted] = struct{}{}
		}

		finished := make(chan struct{}, 2)
		interrupt := func() {
			receiver.interrupt()
			finished <- struct{}{}
		}
		go interrupt()
		synctest.Wait()
		if got := len(started); got != count {
			t.Errorf("held Close delayed other accepted connections: %d/%d started", got, count)
		}
		if !receiver.mu.TryLock() {
			t.Fatal("held Close prevented recording an independent result")
		}
		receiver.mu.Unlock()
		independent := errors.New("original independent retirement failure")
		receiver.record(independent)
		select {
		case <-listener.closed:
			t.Fatal("listener retired before the held connection")
		case <-finished:
			t.Fatal("interruption did not join the held connection")
		default:
		}

		go interrupt()
		release()
		<-finished
		<-finished
		<-listener.closed
		if got := len(started); got != count {
			t.Errorf("concurrent interruption started %d closes, want %d", got, count)
		}
		if !errors.Is(receiver.err, independent) {
			t.Fatalf("lost independent retirement failure: %v", receiver.err)
		}
	})
}
