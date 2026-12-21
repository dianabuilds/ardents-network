//go:build join_limits

package tls_test

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

type alpnRoleResult struct {
	conn *tls.Conn
	err  error
}

func rawRoleClient(ctx context.Context, local net.Conn, expected [32]byte, protocols []string, end time.Time) (*tls.Conn, error) {
	config := transport.RoleClientTLS(expected)
	config.NextProtos = protocols
	secured := tls.Client(local, config)
	if err := secured.SetDeadline(end); err != nil {
		return nil, err
	}
	if err := secured.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	return secured, nil
}

func rawRoleServer(ctx context.Context, peer net.Conn, certificate tls.Certificate, protocols []string, end time.Time) (*tls.Conn, error) {
	config := transport.RoleServerTLS(certificate)
	config.NextProtos = protocols
	secured := tls.Server(peer, config)
	if err := secured.SetDeadline(end); err != nil {
		return nil, err
	}
	if err := secured.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	return secured, nil
}

// Isolated S pins exactly -3 on the inner data JOIN TLS. The rendezvous
// server refuses a missing, old, mixed or incompatible client offer before
// any HELLO or admission byte, and the holder client refuses a server that
// selects nothing or an incompatible edition.
func TestJoinLimitDataJoinALPNPinsBothSides(t *testing.T) {
	old := transport.ClosedRouteProfile + "-data-join-2"
	current := transport.ClosedJoinRoleALPN
	if current != transport.ClosedRouteProfile+"-data-join-3" {
		t.Fatalf("isolated JOIN ALPN = %q", current)
	}
	now := time.Now()
	certificate, key := roleCertificate(t, now.Add(-time.Minute), now.Add(time.Minute))
	end := now.Add(5 * time.Second)

	for _, tc := range []struct {
		name      string
		protocols []string
		accepted  bool
	}{
		{"server-current", []string{current}, true},
		{"server-missing", nil, false},
		{"server-empty", []string{}, false},
		{"server-old", []string{old}, false},
		{"server-ordinary", []string{transport.ClosedRouteALPN}, false},
		{"server-mixed-current-first", []string{current, old}, false},
		{"server-mixed-old-first", []string{old, current}, false},
	} {
		t.Run("rendezvous/"+tc.name, func(t *testing.T) {
			local, peer := net.Pipe()
			defer local.Close()
			defer peer.Close()
			accepted := make(chan alpnRoleResult, 1)
			go func() {
				conn, err := roletls.AcceptJoinRole(t.Context(), peer, certificate, end)
				accepted <- alpnRoleResult{conn, err}
			}()
			client, clientErr := rawRoleClient(t.Context(), local, key, tc.protocols, end)
			server := <-accepted
			if tc.accepted {
				if clientErr != nil || server.err != nil || client == nil || server.conn == nil {
					t.Fatalf("current JOIN ALPN refused: client=%v server=%v", clientErr, server.err)
				}
				if client.ConnectionState().NegotiatedProtocol != current || server.conn.ConnectionState().NegotiatedProtocol != current {
					t.Fatal("rendezvous selected an incompatible JOIN ALPN")
				}
				return
			}
			if clientErr == nil || server.err == nil || server.conn != nil {
				t.Fatalf("invalid client offer published a JOIN stream: client=%v server=%v", clientErr, server.err)
			}
		})
	}

	for _, tc := range []struct {
		name      string
		protocols []string
		accepted  bool
	}{
		{"holder-current", []string{current}, true},
		{"holder-missing", nil, false},
		{"holder-empty", []string{}, false},
		{"holder-old", []string{old}, false},
		{"holder-ordinary", []string{transport.ClosedRouteALPN}, false},
	} {
		t.Run("holder/"+tc.name, func(t *testing.T) {
			local, peer := net.Pipe()
			defer local.Close()
			defer peer.Close()
			result := make(chan alpnRoleResult, 1)
			go func() {
				conn, err := roletls.OpenJoinRole(t.Context(), local, key, end)
				result <- alpnRoleResult{conn, err}
			}()
			server, serverErr := rawRoleServer(t.Context(), peer, certificate, tc.protocols, end)
			holder := <-result
			if tc.accepted {
				if holder.err != nil || serverErr != nil || holder.conn == nil || server == nil {
					t.Fatalf("current JOIN ALPN refused: holder=%v server=%v", holder.err, serverErr)
				}
				if holder.conn.ConnectionState().NegotiatedProtocol != current || server.ConnectionState().NegotiatedProtocol != current {
					t.Fatal("holder accepted an incompatible JOIN ALPN")
				}
				return
			}
			if holder.err == nil || holder.conn != nil {
				t.Fatalf("invalid server selection published a JOIN holder stream: %v", holder.err)
			}
		})
	}
}

// The holder's offer list itself is exactly the isolated protocol. No
// downgrade list or fallback is sent even when the peer fails.
func TestJoinLimitDataJoinClientOffersOnlyIsolatedALPN(t *testing.T) {
	now := time.Now()
	certificate, key := roleCertificate(t, now.Add(-time.Minute), now.Add(time.Minute))
	end := now.Add(5 * time.Second)
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()
	offered := make(chan []string, 1)
	serverResult := make(chan error, 1)
	go func() {
		config := transport.RoleServerTLS(certificate)
		config.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			offered <- append([]string(nil), hello.SupportedProtos...)
			return nil, errors.New("stop after observing the offer")
		}
		secured := tls.Server(peer, config)
		_ = secured.SetDeadline(end)
		serverResult <- secured.HandshakeContext(t.Context())
	}()
	if conn, err := roletls.OpenJoinRole(t.Context(), local, key, end); err == nil || conn != nil {
		t.Fatal("rejected JOIN server still returned a holder stream")
	}
	protos := <-offered
	if len(protos) != 1 || protos[0] != transport.ClosedJoinRoleALPN {
		t.Fatalf("holder offered ALPN list %v", protos)
	}
	<-serverResult
}
