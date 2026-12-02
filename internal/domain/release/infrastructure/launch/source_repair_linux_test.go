package launch

import (
	"context"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/host/systemd"
)

// Detached policy fixtures grant no manager/cgroup proof. The public adapter
// cannot receive these dictionaries and never accepts a zero native lifetime.
func TestSourceRepairCannotManufactureNativeQuiescence(t *testing.T) {
	for _, original := range []*systemd.ServiceReference{nil, {}} {
		if checkSourceRepairQuiescence(context.Background(), original, state.Config{}, "") == nil {
			t.Fatal("absent original supplied native proof")
		}
	}
	if repairRetainedSourceProducer(context.Background(), state.Config{}, nil, "") == nil {
		t.Fatal("absent original authorized repair")
	}
}
