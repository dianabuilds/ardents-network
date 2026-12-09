package selection

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dianabuilds/ardents-network/internal/encoding/hex32"
	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
)

const closedSetMarker = ".ardents-entry-set-v1"

type closedSetOpening uint8

const (
	closedSetEither closedSetOpening = iota
	closedSetFresh
	closedSetRetained
)

// OpenClosedSets opens a fresh or previously committed closed Entry selection
// owner. Initial creation and subsequent commits precede every returned set;
// ambiguous interrupted creation refuses instead of drawing replacement peers.
func openClosedSets(ctx context.Context, config ClosedSetConfig) (*ClosedSets, error) {
	return openClosedSetsWithLease(ctx, config, acquireRootLease)
}

func openClosedSetsWithLease(ctx context.Context, config ClosedSetConfig, acquire func(string) (rootLease, error)) (_ *ClosedSets, resultErr error) {
	return openClosedSetsMode(ctx, config, closedSetEither, acquire)
}

func openClosedSetsMode(ctx context.Context, config ClosedSetConfig, opening closedSetOpening, acquire func(string) (rootLease, error)) (_ *ClosedSets, resultErr error) {
	if config.Root == "" || config.NetworkID == [32]byte{} || config.Current == nil {
		return nil, errors.New("closed Entry setup incomplete")
	}
	root, err := filepath.Abs(config.Root)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opening == closedSetEither {
		if err := inspectRoot(root); err != nil {
			return nil, err
		}
	} else {
		info, err := os.Lstat(root)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.Join(errors.New("selection requires an existing directory"), err)
		}
	}
	entries, err := readSelectionInventory(root, 11)
	if err != nil {
		return nil, err
	}
	fresh := len(entries) == 0
	if opening == closedSetFresh && !fresh || opening == closedSetRetained && fresh {
		return nil, errors.New("selection history does not match the requested opening")
	}
	if !fresh {
		if err := inspectClosedSetRoot(root); err != nil {
			return nil, err
		}
	}
	if err := validateRootPermissions(root); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lease, err := acquire(root)
	if err != nil {
		return nil, err
	}
	opened := false
	defer func() {
		if !opened {
			resultErr = errors.Join(resultErr, lease.release())
		}
	}()
	owner := &ClosedSets{root: root, lease: lease, current: config.Current, state: closedSetState{Version: 1, NetworkID: config.NetworkID}}
	if fresh {
		// The creating lease claimed this vacant root. Finish initialization
		// so caller cancellation cannot strand an ambiguous partial history.
		entries, err := readSelectionInventory(root, 2)
		if err != nil || len(entries) != 1 || entries[0].Name() != rootLockName {
			return nil, errors.New("closed Entry root changed before claim")
		}
		if err := writeExclusive(filepath.Join(root, closedSetMarker), []byte("ardents-entry-set-v1\n")); err != nil {
			return nil, err
		}
		if err := owner.commitClosedSet(context.Background(), owner.state); err != nil {
			return nil, err
		}
	} else {
		if err := inspectClosedSetRoot(root); err != nil {
			return nil, err
		}
		retained, name, err := loadClosedSets(ctx, root, config.NetworkID)
		if err != nil {
			if err == ctx.Err() {
				return nil, err
			}
			return nil, errors.New("closed Entry retained authority unavailable")
		}
		owner.state, owner.name = retained, name
		if err := cleanupGenerations(root, name, retained.Previous); err != nil {
			return nil, err
		}
	}
	if err := cleanupClosedSetStaging(root); err != nil {
		return nil, err
	}
	opened = true
	return owner, nil
}

func inspectClosedSetRoot(root string) error {
	return inspectStoreRoot(root, closedSetGrammar())
}

func loadClosedSets(ctx context.Context, root string, network [32]byte) (closedSetState, string, error) {
	floor, exists, err := loadWatermark(root)
	if err != nil || !exists {
		return closedSetState{}, "", errors.New("closed Entry floor unavailable")
	}
	current, err := readBounded(filepath.Join(root, "current"), 65)
	if err != nil && !os.IsNotExist(err) {
		return closedSetState{}, "", err
	}
	name := strings.TrimSuffix(string(current), "\n")
	if err == nil {
		if string(current) != name+"\n" || !hex32.Valid(name) {
			return closedSetState{}, "", errors.New("closed Entry pointer invalid")
		}
		pointed, err := readClosedSetGeneration(root, name)
		if err != nil || pointerViolatesFloor(pointed.Generation, name, floor) {
			return closedSetState{}, "", errors.New("closed Entry pointer violates floor")
		}
	}
	retained, err := readClosedSetGeneration(root, floor.name)
	if err != nil || retained.Generation != floor.generation || retained.NetworkID != network {
		return closedSetState{}, "", errors.New("closed Entry floor target unavailable")
	}
	if retained.Previous != "" {
		prior, err := readClosedSetGeneration(root, retained.Previous)
		if err != nil || prior.Generation+1 != retained.Generation || prior.NetworkID != retained.NetworkID {
			return closedSetState{}, "", errors.New("closed Entry predecessor unavailable")
		}
	}
	if err := ctx.Err(); err != nil {
		return closedSetState{}, "", err
	}
	if name != floor.name {
		if err := replaceCurrent(root, floor.name); err != nil {
			return closedSetState{}, "", err
		}
	}
	return retained, floor.name, nil
}

func readClosedSetGeneration(root, name string) (closedSetState, error) {
	return readStoreGeneration(root, name, closedSetGrammar())
}

func validClosedSetState(retained closedSetState) bool {
	if retained.Version != 1 || retained.NetworkID == [32]byte{} || retained.Generation == 0 ||
		retained.Generation == 1 && retained.Previous != "" || retained.Generation > 1 && !hex32.Valid(retained.Previous) {
		return false
	}
	for index, selected := range retained.Sets {
		if selected == (closedDomainSet{}) {
			continue
		}
		if selected.Chosen.IsZero() || !selected.Chosen.Before(selected.NotAfter) || selected.NotAfter.After(selected.Chosen.Add(6*time.Hour)) {
			return false
		}
		for _, member := range selected.Members {
			if !validClosedSetMember(member) || closedAdjacentIndex(member.Domain) != index || selected.NotAfter.After(member.NotAfter) {
				return false
			}
		}
		first, second := selected.Members[0], selected.Members[1]
		if first.NodeID == second.NodeID || first.PublicKey == second.PublicKey || first.FamilyID == second.FamilyID {
			return false
		}
	}
	return true
}

func (owner *ClosedSets) commitClosedSet(ctx context.Context, next closedSetState) error {
	next, name, err := commitStoreGeneration(ctx, owner.root, owner.state, owner.name, next, closedSetGrammar())
	if err != nil {
		return err
	}
	owner.state, owner.name = next, name
	return nil
}

func cleanupClosedSetStaging(root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".stage-") || strings.HasPrefix(name, ".current-") || strings.HasPrefix(name, ".watermark-") {
			if err := os.Remove(filepath.Join(root, name)); err != nil {
				return err
			}
		}
	}
	return durablefile.SyncDirectory(root)
}
