package launch

import (
	"context"
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/domain/release/infrastructure/launch/stoppedunit"
	"github.com/dianabuilds/ardents-network/internal/host/cgroup"
	"github.com/dianabuilds/ardents-network/internal/host/process"
	"github.com/dianabuilds/ardents-network/internal/host/systemd"
)

// repairRetainedSourceProducer explicitly abandons a dead platform Source's
// sole serving obligation. It does not attest successful original completion.
// The original read-only manager connection, actual empty kernel scope and both
// exclusive retained leases are mandatory. No caller-supplied proof callback or
// boolean can authorize the removal. A new invocation rechecks normal admission.
func repairRetainedSourceProducer(ctx context.Context, input state.Config, original *systemd.ServiceReference, declaration string) (result error) {
	if ctx == nil || ctx.Err() != nil || original == nil {
		if ctx != nil {
			return errors.Join(state.ErrSourceRepairUnavailable, ctx.Err())
		}
		return state.ErrSourceRepairUnavailable
	}
	if !strings.HasPrefix(declaration, "/etc/ardents/") || filepath.Clean(declaration) != declaration {
		return state.ErrSourceRepairUnavailable
	}
	for _, root := range []string{input.Root, input.LocalRoleStateRoot} {
		if !strings.HasPrefix(root, "/var/lib/ardents/roles/source/") || filepath.Clean(root) != root {
			return state.ErrSourceRepairUnavailable
		}
	}
	if err := checkSourceRepairRoots(input); err != nil {
		return err
	}
	return state.RepairRetainedSourceProducer(ctx, input, func() error {
		return checkSourceRepairQuiescence(ctx, original, input, declaration)
	})
}

func checkSourceRepairRoots(cfg state.Config) error {
	if cfg.Root == cfg.LocalRoleStateRoot || strings.HasPrefix(cfg.Root, cfg.LocalRoleStateRoot+"/") || strings.HasPrefix(cfg.LocalRoleStateRoot, cfg.Root+"/") {
		return state.ErrSourceRepairUnavailable
	}
	for _, root := range []string{cfg.Root, cfg.LocalRoleStateRoot} {
		info, err := os.Lstat(root)
		if err != nil || info.Mode() != os.ModeDir|0700 {
			return state.ErrSourceRepairUnavailable
		}
		native, ok := info.Sys().(*syscall.Stat_t)
		if !ok || native.Uid != uint32(os.Geteuid()) || native.Gid != uint32(os.Getegid()) {
			return state.ErrSourceRepairUnavailable
		}
		for parent := filepath.Dir(root); ; parent = filepath.Dir(parent) {
			info, err := os.Lstat(parent)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0022 != 0 {
				return state.ErrSourceRepairUnavailable
			}
			native, ok := info.Sys().(*syscall.Stat_t)
			if !ok || native.Uid != 0 {
				return state.ErrSourceRepairUnavailable
			}
			if parent == "/" {
				break
			}
		}
	}
	return nil
}

func checkSourceRepairQuiescence(ctx context.Context, original *systemd.ServiceReference, cfg state.Config, declaration string) error {
	facts, err := original.Observe()
	if err != nil {
		return err
	}
	if !stoppedunit.SourceStopped(facts.Unit, facts.Service, cfg.Root, cfg.LocalRoleStateRoot) {
		return state.ErrSourceRepairUnavailable
	}
	if !stoppedunit.SourceDeclaration(facts.Service, declaration) {
		return state.ErrSourceRepairUnavailable
	}
	if err := cgroup.CheckServiceQuiescent(ctx, "source"); err != nil {
		return err
	}
	return process.CheckSourceRecoveryQuiescent(ctx)
}
