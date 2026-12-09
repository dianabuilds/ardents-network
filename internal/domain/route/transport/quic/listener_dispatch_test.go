package quic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

type failingPacketRead struct {
	net.PacketConn
	started, release chan struct{}
	once             sync.Once
	cause            error
}

func (c *failingPacketRead) ReadFrom([]byte) (int, net.Addr, error) {
	c.once.Do(func() { close(c.started) })
	<-c.release
	return 0, nil, c.cause
}

func TestSharedListenerDrainRetainsNativeAcceptFailure(t *testing.T) {
	for _, dispatchRecorded := range []bool{false, true} {
		t.Run(fmt.Sprintf("dispatch-recorded-%v", dispatchRecorded), func(t *testing.T) {
			failure := errors.New("independent packet reader failure")
			socket, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			physical := &failingPacketRead{PacketConn: socket, started: make(chan struct{}), release: make(chan struct{}), cause: failure}
			cert, _ := transportCertificate(t, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
			owned, err := serveShared(physical, cert, func([32]byte) bool { return true }, 1)
			if err != nil {
				t.Fatal(err)
			}
			listener := owned.(*sharedListener)
			<-physical.started
			close(physical.release)
			// No dispatch waiter consumes the native terminal result; this models the
			// canceled Accept branch winning before the owner's joined drain.
			_, observed := listener.listener.Accept(context.Background())
			if !errors.Is(observed, failure) {
				t.Fatalf("native accept result = %v", observed)
			}
			if dispatchRecorded {
				listener.acceptErr = observed
			}
			result := listener.Close()
			if !errors.Is(result, failure) {
				t.Fatalf("joined close lost native failure: %v", result)
			}
			var count func(error) int
			count = func(err error) int {
				if err == observed {
					return 1
				}
				if multi, ok := err.(interface{ Unwrap() []error }); ok {
					n := 0
					for _, child := range multi.Unwrap() {
						n += count(child)
					}
					return n
				}
				if single, ok := err.(interface{ Unwrap() error }); ok {
					return count(single.Unwrap())
				}
				return 0
			}
			if got := count(result); got != 1 {
				t.Fatalf("native failure retained %d times: %v", got, result)
			}
		})
	}
}

func TestSharedListenerDeliversReadyCarrierWhileAnotherIsClassifying(t *testing.T) {
	now := time.Now()
	serverCert, serverKey := transportCertificate(t, now.Add(-time.Hour), now.Add(time.Hour))
	slowCert, slowKey := transportCertificate(t, now.Add(-time.Hour), now.Add(time.Hour))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	end, _ := ctx.Deadline()
	entered, resume := make(chan struct{}), make(chan struct{})
	var resumeOnce sync.Once
	release := func() { resumeOnce.Do(func() { close(resume) }) }

	endpoint := transportEndpoint(t, transport.ClosedCarrierQUIC)
	listener, err := ListenShared(endpoint, serverCert, func(key [32]byte) bool {
		if key != slowKey {
			return false
		}
		close(entered)
		<-resume
		return true
	}, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		release()
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	}()

	type acceptance struct {
		carrier transport.ClosedSharedCarrier
		err     error
	}
	firstWait, leave := context.WithCancel(ctx)
	defer leave()
	ready := make(chan acceptance, 1)
	go func() {
		carrier, err := listener.Accept(firstWait, 5*time.Second)
		ready <- acceptance{carrier, err}
	}()

	slow, err := OpenNode(ctx, transport.ClosedNodeCarrierRequest{
		CarrierProfile: transport.ClosedCarrierQUIC, Endpoint: endpoint,
		Certificate: slowCert, ExpectedPeerKey: serverKey, Deadline: end,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Close()
	slowBytes := slow.(net.Conn)
	if err := slowBytes.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	if _, err := slowBytes.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("original carrier did not enter classification", ctx.Err())
	}

	fast, err := OpenEndpoint(ctx, transport.ClosedRoleCarrierRequest{
		CarrierProfile: transport.ClosedCarrierQUIC, Endpoint: endpoint, ExpectedServer: serverKey, Deadline: end,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer fast.Close()
	if err := fast.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	if _, err := fast.Write([]byte{2}); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-ready:
		if result.err != nil {
			t.Fatal(result.err)
		}
		defer result.carrier.Connection.Close()
		if result.carrier.Kind != transport.ClosedSharedDirect {
			t.Fatal("ready direct carrier did not complete first")
		}
		checkAcceptedByte(t, result.carrier.Connection, end, 2)
	case <-ctx.Done():
		t.Fatal("ready direct carrier waited for the other classification", ctx.Err())
	}

	// The completed call's cancellation cannot cancel work for the next call.
	leave()
	release()
	next, err := listener.Accept(ctx, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Connection.Close()
	if next.Kind != transport.ClosedSharedNode || next.NodeKey != slowKey {
		t.Fatal("earlier Node carrier lost its classification")
	}
	checkAcceptedByte(t, next.Connection, end, 1)
}

func checkAcceptedByte(t *testing.T, conn net.Conn, end time.Time, want byte) {
	t.Helper()
	if err := conn.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	var raw [1]byte
	if _, err := io.ReadFull(conn, raw[:]); err != nil || raw[0] != want {
		t.Fatalf("accepted byte = %d, want %d, error = %v", raw[0], want, err)
	}
}
