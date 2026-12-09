package selection

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route"
	"github.com/dianabuilds/ardents-network/internal/encoding/hex32"
)

const interiorMarker = ".ardents-interior-set-v1"

type interiorRecord struct {
	Version    uint8             `json:"version"`
	Network    [32]byte          `json:"network"`
	Domain     uint8             `json:"domain"`
	Generation uint64            `json:"generation"`
	Previous   string            `json:"previous,omitempty"`
	Entries    [2]route.Member   `json:"entries"`
	Set        route.InteriorSet `json:"set"`
}
type interiorStore struct {
	root, name string
	lease      rootLease
	record     interiorRecord
	failure    error
}

func openInteriorStoreMode(ctx context.Context, root string, network [32]byte, domain uint8, opening closedSetOpening) (_ *interiorStore, result error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	root = absolute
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
			return nil, errors.Join(errors.New("interior requires an existing directory"), err)
		}
	}
	if err := validateRootPermissions(root); err != nil {
		return nil, err
	}
	entries, err := readSelectionInventory(root, 11)
	if err != nil {
		return nil, err
	}
	fresh := len(entries) == 0
	if opening == closedSetFresh && !fresh || opening == closedSetRetained && fresh {
		return nil, errors.New("interior history does not match the requested opening")
	}
	acquire := acquireRootLease
	if opening == closedSetFresh {
		acquire = acquireFreshRootLease
	}
	if !fresh {
		// Refuse foreign formats before a creating open. A retained root also
		// requires its original lease file; inspection alone cannot make a
		// later O_CREATE safe after that file disappears.
		if err := inspectInteriorRoot(root); err != nil {
			return nil, err
		}
		acquire = acquireRetainedRootLease
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lease, err := acquire(root)
	if err != nil {
		return nil, err
	}
	s := &interiorStore{root: root, lease: lease, record: interiorRecord{Version: 1, Network: network, Domain: domain}}
	defer func() {
		if result != nil {
			result = errors.Join(result, lease.release())
		}
	}()
	if fresh {
		// The creating lease claimed this vacant root. Finish initialization
		// so caller cancellation cannot strand an ambiguous partial history.
		entries, err = readSelectionInventory(root, 2)
		if err != nil || len(entries) != 1 || entries[0].Name() != rootLockName {
			return nil, errors.New("interior root changed")
		}
		if err := writeExclusive(filepath.Join(root, interiorMarker), []byte("ardents-interior-set-v1\n")); err != nil {
			return nil, err
		}
		if err := s.commit(context.Background(), s.record); err != nil {
			return nil, err
		}
	} else {
		if err := inspectInteriorRoot(root); err != nil {
			return nil, err
		}
		floor, exists, err := loadWatermark(root)
		if err != nil || !exists {
			return nil, errors.New("interior floor unavailable")
		}
		record, err := readInteriorRecord(root, floor.name)
		if err != nil || record.Generation != floor.generation || record.Network != network || record.Domain != domain {
			return nil, errors.New("interior retained binding unavailable")
		}
		pointer, err := readBounded(filepath.Join(root, "current"), 65)
		name := strings.TrimSuffix(string(pointer), "\n")
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if err == nil {
			if string(pointer) != name+"\n" {
				return nil, errors.New("interior pointer invalid")
			}
			prior, err := readInteriorRecord(root, name)
			if err != nil || pointerViolatesFloor(prior.Generation, name, floor) {
				return nil, errors.New("interior pointer violates floor")
			}
		}
		if record.Previous != "" {
			prior, err := readInteriorRecord(root, record.Previous)
			if err != nil || prior.Generation+1 != record.Generation || prior.Network != network || prior.Domain != domain {
				return nil, errors.New("interior predecessor unavailable")
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if name != floor.name {
			if err := replaceCurrent(root, floor.name); err != nil {
				return nil, err
			}
		}
		s.record, s.name = record, floor.name
		if err := cleanupGenerations(root, s.name, record.Previous); err != nil {
			return nil, err
		}
	}
	if err := cleanupClosedSetStaging(root); err != nil {
		return nil, err
	}
	return s, nil
}
func inspectInteriorRoot(root string) error {
	return inspectStoreRoot(root, interiorGrammar())
}
func readInteriorRecord(root, name string) (interiorRecord, error) {
	return readStoreGeneration(root, name, interiorGrammar())
}
func validInteriorRecord(record interiorRecord) bool {
	if record.Version != 1 || record.Network == [32]byte{} || closedAdjacentIndex(record.Domain) < 0 || record.Generation == 0 ||
		record.Generation == 1 && record.Previous != "" || record.Generation > 1 && !hex32.Valid(record.Previous) {
		return false
	}
	if record.Set == (route.InteriorSet{}) {
		return record.Entries == [2]route.Member{}
	}
	candidates := []route.Member{record.Set.Members[0], record.Set.Members[1]}
	for _, member := range append(candidates, record.Entries[:]...) {
		if !validClosedSetMember(ClosedSetMember(member)) || member.Domain != record.Domain {
			return false
		}
	}
	return record.Set.Check(candidates, record.Entries, record.Set.Chosen, record.Domain) == nil
}
func (s *interiorStore) commit(ctx context.Context, next interiorRecord) error {
	next, name, err := commitStoreGeneration(ctx, s.root, s.record, s.name, next, interiorGrammar())
	if err != nil {
		return err
	}
	s.record, s.name = next, name
	return nil
}
func (s *interiorStore) selectPair(ctx context.Context, candidates []route.Member, entries [2]route.Member, now, entryNotAfter time.Time) (route.InteriorSet, error) {
	if s.failure != nil {
		return route.InteriorSet{}, s.failure
	}
	retained := s.record.Set
	if !retained.Chosen.IsZero() && now.Before(retained.Chosen) {
		return route.InteriorSet{}, errors.New("interior time regressed")
	}
	if !retained.Chosen.IsZero() && now.Before(retained.NotAfter) {
		if s.record.Entries != entries {
			return route.InteriorSet{}, errors.New("entry pair changed inside retained Interior horizon")
		}
		return retained, retained.Check(candidates, entries, now, s.record.Domain)
	}
	selected, err := route.SelectInterior(candidates, entries, now, s.record.Domain)
	if err != nil {
		return route.InteriorSet{}, err
	}
	selected.NotAfter = minTime(selected.NotAfter, entryNotAfter)
	next := s.record
	next.Set = selected
	next.Entries = entries
	if err := s.commit(ctx, next); err != nil {
		if err != ctx.Err() {
			s.failure = err
		}
		return route.InteriorSet{}, err
	}
	return selected, nil
}
func (s *interiorStore) close() error {
	s.failure = errors.Join(s.failure, s.lease.release())
	return s.failure
}
