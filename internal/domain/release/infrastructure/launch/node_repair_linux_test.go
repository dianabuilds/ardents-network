package launch

import (
	"context"
	"errors"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/internal/host/systemd"
)

// Detached policy fixtures grant no manager/cgroup proof. The public adapter
// cannot receive these dictionaries and never accepts a zero native lifetime.
// These are the cross-role equivalence oracles for the shared node-duty native
// skeleton (W4, #711): every role binds exactly its own fixed unit, declaration
// and root count, refuses every sibling role's facts, and preserves the causal
// stopped-policy refusal matrix.

func TestNodeDutyRepairCannotManufactureNativeQuiescence(t *testing.T) {
	for _, role := range []string{"forwarding", "introduction", "join", "descriptor"} {
		for _, original := range []*systemd.ServiceReference{nil, {}} {
			if repairNodeProducer(context.Background(), role, state.Config{}, original, "", nil) == nil {
				t.Fatalf("%s accepted an absent or unbound original", role)
			}
		}
	}
}

func TestNodeDutyRepairDescriptorRootCountRefusal(t *testing.T) {
	// The fixed five-root count is enforced before any filesystem observation,
	// so the refusal is provable without the root-native parent chain.
	for _, count := range []int{0, 4, 6} {
		roots := make([]string, count)
		for i := range roots {
			roots[i] = "/var/lib/ardents/roles/descriptor/root-" + string(rune('a'+i))
		}
		if err := checkNodeDutyRepairRoots(nodeRepairRole("descriptor"), roots); !errors.Is(err, state.ErrDescriptorRepairUnavailable) {
			t.Fatal("wrong Descriptor writable-root count accepted:", count, err)
		}
	}
}
