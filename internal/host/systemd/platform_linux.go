package systemd

import (
	"context"

	"github.com/dianabuilds/ardents-network/internal/host/systemd/observation"
)

// Infrastructure observes one of the six fixed service objects. It performs
// only bounded GetAll calls, joins each physical helper and exposes no manager
// mutation, arbitrary unit, bus path, command or environment selection.
// The caller must compare the loaded configuration and its current invocation;
// these detached properties supply neither Release permission nor domain join.
func Infrastructure(ctx context.Context, role string) (observation.Properties, observation.Properties, error) {
	switch role {
	case "source", "forwarding", "issuer", "descriptor", "introduction", "join", "authorization":
		return properties(ctx, "/org/freedesktop/systemd1/unit/ardents_2d"+role+"_2eservice", "Service")
	default:
		return nil, nil, ErrInput
	}
}
