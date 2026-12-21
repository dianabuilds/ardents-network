//go:build !join_limits && (linux || darwin)

package receiver

import (
	"context"
	"crypto/tls"
	"net"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/join/pairing"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

type joinProfile struct{}

func (p *joinProfile) drain() []func() error { return nil }

func prepareJoinAdmission(context.Context, ardp.Hello, *admissionRetirement) error { return nil }

func releaseJoinAdmission(*admissionRetirement) error { return nil }

func retainJoinRoleStream(secured *tls.Conn) (net.Conn, error) {
	return transport.Retain(secured), nil
}

func (r *Receiver) serveJoin(ctx context.Context, conn net.Conn, h ardp.Hello, limit uint64, check func() error, capacity *admissionRetirement, interruptIO func() error, refill pairing.Refill) error {
	return r.joins.Serve(ctx, conn, h, limit, check, capacity.join, interruptIO, refill)
}
