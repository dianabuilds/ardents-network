package tls

import (
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

type observedSocket struct {
	net.Conn
	writes  atomic.Int32
	entered chan struct{}
}

func (socket *observedSocket) Write(value []byte) (int, error) {
	socket.writes.Add(1)
	if socket.entered != nil {
		close(socket.entered)
	}
	return socket.Conn.Write(value)
}

func TestNativeSocketClosedBeforeRecordStartsNoSocketWrite(t *testing.T) {
	local, peer := net.Pipe()
	t.Cleanup(func() { _ = local.Close(); _ = peer.Close() })
	observed := &observedSocket{Conn: local}
	socket := &nativeSocket{Conn: observed}
	if err := socket.Close(); err != nil {
		t.Fatal(err)
	}
	n, err := socket.Write([]byte("record"))
	if n != 0 || err == nil {
		t.Fatalf("closed record outcome: %d %v", n, err)
	}
	if calls := observed.writes.Load(); calls != 0 {
		t.Fatalf("record selected before retirement entered native output after close: %d calls", calls)
	}
	observedState := socket.observe()
	if !observedState.closed || observedState.attempts != 0 || observedState.active != 0 || observedState.failed {
		t.Fatalf("closed socket has no unchanged native-write witness: %+v", observedState)
	}
}

func TestNativeSocketCloseJoinsAlreadyStartedRecordFailure(t *testing.T) {
	local, peer := net.Pipe()
	t.Cleanup(func() { _ = local.Close(); _ = peer.Close() })
	observed := &observedSocket{Conn: local, entered: make(chan struct{})}
	socket := &nativeSocket{Conn: observed}
	result := make(chan error, 1)
	go func() { _, err := socket.Write([]byte("record")); result <- err }()
	<-observed.entered
	if err := socket.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("started native output lost its failure: %v", err)
	}
	if calls := observed.writes.Load(); calls != 1 {
		t.Fatalf("native output attempts changed: %d", calls)
	}
	observedState := socket.observe()
	if !observedState.closed || observedState.attempts != 1 || observedState.active != 0 || !observedState.failed {
		t.Fatalf("started native failure was not retained: %+v", observedState)
	}
}

type heldSocketClose struct {
	net.Conn
	entered chan struct{}
	release chan struct{}
}

func TestNativeSocketPeerReadSealsNewRecordButRetainsStartedFailure(t *testing.T) {
	local, peer := net.Pipe()
	t.Cleanup(func() { _ = local.Close(); _ = peer.Close() })
	observed := &observedSocket{Conn: local, entered: make(chan struct{})}
	socket := &nativeSocket{Conn: observed}
	started := make(chan error, 1)
	go func() { _, err := socket.Write([]byte("started")); started <- err }()
	<-observed.entered

	socket.sealPeerRead(io.EOF)
	carrier := &nodeCarrier{socket: socket}
	assertRefused := func() {
		t.Helper()
		n, err := carrier.Write([]byte("refused"))
		if n != 0 || !errors.Is(err, io.EOF) || transport.IsUnstartedWrite(err) {
			t.Fatalf("late frame cannot prove the absence of an active or failed record: %d %v", n, err)
		}
	}
	assertRefused()
	n, err := socket.Write([]byte("refused"))
	if n != 0 || !errors.Is(err, net.ErrClosed) {
		t.Fatalf("late write: %d %v", n, err)
	}
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-started; !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("started write lost its actual failure: %v", err)
	}
	assertRefused()
	state := socket.observe()
	if state.attempts != 1 || state.active != 0 || !state.failed || state.peerRead != io.EOF {
		t.Fatalf("incorrect native witness after join: %+v", state)
	}
}

func (c *heldSocketClose) Close() error { close(c.entered); <-c.release; return c.Conn.Close() }

func TestNativeSocketCloseWitnessPrecedesPhysicalJoin(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	raw := &heldSocketClose{Conn: local, entered: make(chan struct{}), release: make(chan struct{})}
	socket := &nativeSocket{Conn: raw, closeStarted: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- socket.Close() }()
	<-socket.closeStarted
	if !socket.observe().closed {
		t.Fatal("witness preceded write admission closure")
	}
	<-raw.entered
	select {
	case <-done:
		t.Fatal("witness waited for physical completion")
	default:
	}
	close(raw.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := socket.Close(); err != nil {
		t.Fatal(err)
	}
}
