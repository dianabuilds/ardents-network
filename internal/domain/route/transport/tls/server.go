package tls

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// AcceptRole accepts one fresh inner Endpoint TLS channel. It rejects
// client certificates so a caller cannot turn this local privacy boundary into
// a stable Endpoint transport identity.
// The caller retains the raw carrier's physical close ownership on both
// success and failure; the returned TLS connection wraps that same carrier.
func AcceptRole(ctx context.Context, raw net.Conn, certificate tls.Certificate, deadline time.Time) (*tls.Conn, error) {
	return acceptRole(ctx, raw, certificate, deadline, transport.ClosedRouteALPN)
}

// AcceptJoinRole pins the data JOIN protocol for an already admitted OPEN
// purpose. A mismatched peer cannot enter the role's HELLO or ADMIT exchange.
func AcceptJoinRole(ctx context.Context, raw net.Conn, certificate tls.Certificate, deadline time.Time) (*tls.Conn, error) {
	return acceptRole(ctx, raw, certificate, deadline, transport.ClosedJoinRoleALPN)
}

func acceptRole(ctx context.Context, raw net.Conn, certificate tls.Certificate, deadline time.Time, protocol string) (*tls.Conn, error) {
	if ctx == nil || raw == nil || certificate.PrivateKey == nil || deadline.IsZero() || !time.Now().Before(deadline) {
		return nil, errors.New("closed role TLS acceptance is invalid")
	}
	config := transport.RoleServerTLS(certificate)
	config.NextProtos = []string{protocol}
	configureJoinRoleServer(config, protocol)
	secured := tls.Server(newRoleInput(raw), config)
	if err := secured.SetDeadline(deadline); err != nil {
		return nil, err
	}
	if err := secured.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	if err := transport.ValidateRoleTLS(secured.ConnectionState(), [32]byte{}, true, protocol); err != nil {
		return nil, err
	}
	if err := secured.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	return secured, nil
}
