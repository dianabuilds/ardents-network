package quic

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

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
