//go:build linux

package launch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	descriptorstore "github.com/dianabuilds/ardents-network/internal/domain/reachability/store"
	"github.com/dianabuilds/ardents-network/internal/domain/release/infrastructure/launch/stoppedunit"
	"github.com/dianabuilds/ardents-network/internal/host/cgroup"
	"github.com/dianabuilds/ardents-network/internal/host/systemd"
)

type nodeDutyRepairRole struct {
	name        string
	unavailable error
}

func nodeRepairRole(name string) nodeDutyRepairRole {
	switch name {
	case "forwarding":
		return nodeDutyRepairRole{name, state.ErrForwardingRepairUnavailable}
	case "join":
		return nodeDutyRepairRole{name, state.ErrJoinRepairUnavailable}
	case "introduction":
		return nodeDutyRepairRole{name, state.ErrIntroductionRepairUnavailable}
	case "descriptor":
		return nodeDutyRepairRole{name, state.ErrDescriptorRepairUnavailable}
	default:
		return nodeDutyRepairRole{"", systemd.ErrInput}
	}
}

// The Node roles share a principal, so recovery checks the exact stopped unit
// and its own kernel scope. State holds both history leases during repair.
func repairNodeProducer(ctx context.Context, name string, input state.Config, original *systemd.ServiceReference, declaration string, writableRoots []string) error {
	role := nodeRepairRole(name)
	if role.name == "" {
		return role.unavailable
	}
	if ctx == nil || ctx.Err() != nil || original == nil {
		if ctx != nil {
			return errors.Join(role.unavailable, ctx.Err())
		}
		return role.unavailable
	}
	if !strings.HasPrefix(declaration, "/etc/ardents/") || filepath.Clean(declaration) != declaration {
		return role.unavailable
	}
	if len(writableRoots) < 3 || len(writableRoots) == 3 && role.name != "forwarding" && role.name != "join" || input.Root != writableRoots[0] || input.LocalRoleStateRoot != writableRoots[1] {
		return role.unavailable
	}
	for i, root := range writableRoots {
		if !runtimeWritePath(role.name, i, root) {
			return role.unavailable
		}
	}
	if err := checkNodeDutyRepairRoots(role, writableRoots); err != nil {
		return err
	}
	var stage func([32]byte) error
	if role.name == "descriptor" {
		stage = func(network [32]byte) error {
			return descriptorstore.RepairStage(descriptorstore.Config{Root: writableRoots[4], Network: network})
		}
	}
	return state.RepairRetainedNodeDutyProducer(ctx, input, role.name, func() error {
		return checkNodeDutyRepairQuiescence(ctx, role, original, declaration, writableRoots)
	}, stage)
}

func checkNodeDutyRepairRoots(role nodeDutyRepairRole, writableRoots []string) error {
	// writableRoots is the complete ordered platform write set (network,
	// participation, spend, hosting, plus the role's own root where present); it
	// already includes the State and local-role roots, so no extra roots are
	// appended. Descriptor's fifth entry is the Store root whose uncertain stage
	// the bounded repair may clear.
	if role.name == "descriptor" && len(writableRoots) != 5 {
		return role.unavailable
	}
	roots := writableRoots
	for i, root := range roots {
		for _, other := range roots[i+1:] {
			if root == other || strings.HasPrefix(root, other+"/") || strings.HasPrefix(other, root+"/") {
				return role.unavailable
			}
		}
		info, err := os.Lstat(root)
		if err != nil || info.Mode() != os.ModeDir|0700 {
			return role.unavailable
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Gid != uint32(os.Getegid()) {
			return role.unavailable
		}
		for parent := filepath.Dir(root); ; parent = filepath.Dir(parent) {
			info, err := os.Lstat(parent)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0022 != 0 {
				return role.unavailable
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok || stat.Uid != 0 {
				return role.unavailable
			}
			if parent == "/" {
				break
			}
		}
	}
	return nil
}

func checkNodeDutyRepairQuiescence(ctx context.Context, role nodeDutyRepairRole, original *systemd.ServiceReference, declaration string, writableRoots []string) error {
	facts, err := original.Observe()
	if err != nil {
		return err
	}
	if !stoppedunit.NodeStopped(facts.Unit, facts.Service, writableRoots, role.name) {
		return role.unavailable
	}
	if !stoppedunit.NodeDeclaration(facts.Service, declaration, role.name) {
		return role.unavailable
	}
	// Per-unit cgroup only: the shared ardents-node account forbids an account-wide
	// process scan (sibling Node roles legitimately run under the same principal).
	return cgroup.CheckServiceQuiescent(ctx, role.name)
}
