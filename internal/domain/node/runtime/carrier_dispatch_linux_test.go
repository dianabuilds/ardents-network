//go:build linux && node_process_native

package runtime_test

import (
	"context"
	"errors"
	"net"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	rolequic "github.com/dianabuilds/ardents-network/internal/domain/route/transport/quic"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

// openRoleEndpoint selects the authenticated profile's actual adapter, without
// fallback, exactly as production dispatch does. A scenario that needs a
// Carrier client calls it; it never names one adapter.
func openRoleEndpoint(ctx context.Context, request transport.ClosedRoleCarrierRequest) (net.Conn, error) {
	switch request.CarrierProfile {
	case transport.ClosedCarrierTCP:
		return roletls.OpenEndpoint(ctx, request)
	case transport.ClosedCarrierQUIC:
		return rolequic.OpenEndpoint(ctx, request)
	}
	return nil, errors.New("closed role carrier profile is unsupported")
}
