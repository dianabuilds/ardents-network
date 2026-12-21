//go:build join_limits

package tls

import (
	"crypto/tls"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// Isolated S requires the data JOIN peer to offer exactly the pinned
// edition protocol. A missing, empty, old or mixed ALPN list is refused
// before any HELLO, token presentation or receiver spend.
func configureJoinRoleServer(config *tls.Config, protocol string) {
	if protocol != transport.ClosedJoinRoleALPN {
		return
	}
	config.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		if len(hello.SupportedProtos) != 1 || hello.SupportedProtos[0] != protocol {
			return nil, errors.New("data JOIN ALPN selection invalid")
		}
		return nil, nil
	}
}
