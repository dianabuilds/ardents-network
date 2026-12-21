//go:build !join_limits

package tls

import "crypto/tls"

// Serving A keeps the existing data JOIN server handshake unchanged.
func configureJoinRoleServer(*tls.Config, string) {}
