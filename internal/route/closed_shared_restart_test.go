//go:build linux

package route

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestClosedSharedQUICCloseReleasesPortWithAcceptedCarrier(t *testing.T) {
	certificate := entryBindingCertificate(t, 181)
	key := identifierFromKey(certificate.Leaf.PublicKey.(ed25519.PublicKey))
	listener, err := ListenClosedSharedCarrier(ClosedCarrierQUIC, closedRoleCarrierTestEndpoint(t, ClosedCarrierQUIC), certificate, func([32]byte) bool { return false }, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	endpoint := closedSharedCarrierEndpoint(t, listener)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready := make(chan error, 1)
	go func() {
		carrier, err := listener.Accept(ctx, time.Second)
		if err == nil {
			var first [1]byte
			_, err = io.ReadFull(carrier.Connection, first[:])
			err = errors.Join(err, carrier.Connection.Close())
		}
		ready <- err
	}()
	client, err := OpenClosedRoleCarrier(ctx, ClosedRoleCarrierRequest{CarrierProfile: ClosedCarrierQUIC, Endpoint: endpoint, ExpectedServer: key, Deadline: time.Now().Add(5 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	rebound, err := net.ListenPacket("udp", endpoint)
	if err != nil {
		t.Fatalf("closed shared listener retained its UDP socket: %v", err)
	}
	if err := rebound.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestClosedSharedQUICCloseJoinsWaiterAndQueuedResult(t *testing.T) {
	certificate := entryBindingCertificate(t, 186)
	key := identifierFromKey(certificate.Leaf.PublicKey.(ed25519.PublicKey))
	listener, err := ListenClosedSharedCarrier(ClosedCarrierQUIC, closedRoleCarrierTestEndpoint(t, ClosedCarrierQUIC), certificate, func([32]byte) bool { return false }, 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	concrete := listener.(*closedSharedQUICListener)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	accepted := make(chan closedSharedQUICAcceptResult, 1)
	go func() {
		carrier, acceptErr := listener.Accept(ctx, 10*time.Second)
		accepted <- closedSharedQUICAcceptResult{carrier: carrier, err: acceptErr}
	}()
	request := ClosedRoleCarrierRequest{CarrierProfile: ClosedCarrierQUIC, Endpoint: closedSharedCarrierEndpoint(t, listener), ExpectedServer: key, Deadline: time.Now().Add(10 * time.Second)}
	streamless, err := OpenClosedRoleCarrier(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	defer streamless.Close()
	firstReady, err := OpenClosedRoleCarrier(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	defer firstReady.Close()
	secondReady, err := OpenClosedRoleCarrier(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	defer secondReady.Close()
	if _, err := firstReady.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := secondReady.Write([]byte{2}); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-accepted:
		if result.err != nil {
			t.Fatal(result.err)
		}
		if err := result.carrier.Connection.Close(); err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("ready carrier was not accepted")
	}
	var queued closedSharedQUICAcceptResult
	select {
	case queued = <-concrete.results:
		if queued.err != nil || queued.carrier.Connection == nil {
			t.Fatalf("queued carrier result = %#v", queued)
		}
	case <-time.After(time.Second):
		t.Fatal("second ready carrier result was not queued")
	}
	concrete.results <- queued
	closed := make(chan error, 1)
	go func() { closed <- listener.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shared listener did not join stream waiter and queued carrier")
	}
	if len(concrete.connections) != 0 || len(concrete.results) != 0 {
		t.Fatal("shared listener retained a queued connection or result")
	}
}
