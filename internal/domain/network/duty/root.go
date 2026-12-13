package duty

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
)

const (
	maxRootEntries = 9
	rootMarkerName = ".ardents-local-roles-v1"
	rootMarker     = "ardents-local-roles-v1\n"
	rootLockName   = ".ardents-local-roles-lock"
)

func inspectRoot(root string, create bool) error {
	return durablefile.InspectRoot(root, create, "local role state root does not exist", "local role state root is not an owned directory")
}

func validateRootPermissions(root string) error {
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	return validateOwnerOnlyRoot(root, info)
}

func verifyRootClaim(root string, create bool) error {
	_, err := verifyRootEntries(root, create, true)
	return err
}

func verifyRootCandidate(root string, create bool) error {
	_, err := verifyRootEntries(root, create, false)
	return err
}

// verifyRootEntries validates the ownership marker and the bounded entry
// inventory in one pass (audit NW-4 twin consolidation). claim selects the
// missing-marker clause: a claimed root may hold only the lock entry, while a
// candidate root must be empty. The pre-lease candidate and post-lease claim
// boundaries and every refusal are unchanged.
func verifyRootEntries(root string, create, claim bool) (bool, error) {
	marker, err := readBounded(filepath.Join(root, rootMarkerName), int64(len(rootMarker)))
	if err == nil && !bytes.Equal(marker, []byte(rootMarker)) || err != nil && !os.IsNotExist(err) {
		return false, errors.New("local role ownership marker is invalid")
	}
	entries, readErr := durablefile.ReadDirectory(root, maxRootEntries+1)
	if readErr != nil || len(entries) > maxRootEntries {
		return false, errors.New("local role root exceeds its entry bound")
	}
	if os.IsNotExist(err) {
		uninitialized := !create || len(entries) != 0
		if claim {
			uninitialized = !create || len(entries) != 1 || entries[0].Name() != rootLockName
		}
		if uninitialized {
			return false, errors.New("refusing to claim an uninitialized local role root")
		}
	}
	hasStaging := false
	for _, entry := range entries {
		name := entry.Name()
		staging := isStagingName(name)
		allowed := name == rootMarkerName || name == rootLockName || name == "current" || name == "watermark" ||
			strings.HasPrefix(name, "state-") || staging
		if entry.IsDir() || !allowed {
			return false, fmt.Errorf("unknown local role entry %q", name)
		}
		hasStaging = hasStaging || staging
	}
	return hasStaging, nil
}

func isStagingName(name string) bool {
	return strings.HasPrefix(name, ".stage-") || strings.HasPrefix(name, ".current-") || strings.HasPrefix(name, ".watermark-")
}

func prepareRoot(root string, create bool, lease rootLease, syncDirectory func(string) error) error {
	changing := false
	markerPath := filepath.Join(root, rootMarkerName)
	marker, err := readBounded(markerPath, int64(len(rootMarker)))
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		if !create {
			return errors.New("local role state root is not initialized")
		}
		entries, readErr := durablefile.ReadDirectory(root, 2)
		if readErr != nil || len(entries) != 1 || entries[0].Name() != rootLockName {
			return errors.New("refusing to claim a non-empty local role root")
		}
		if err := lease.beginDirectoryChange(); err != nil {
			return err
		}
		changing = true
		if err := writeExclusive(markerPath, []byte(rootMarker)); err != nil {
			return err
		}
	} else if !bytes.Equal(marker, []byte(rootMarker)) {
		return errors.New("local role ownership marker is invalid")
	}
	entries, err := durablefile.ReadDirectory(root, maxRootEntries+1)
	if err != nil || len(entries) > maxRootEntries {
		return errors.New("local role root exceeds its entry bound")
	}
	for _, entry := range entries {
		name := entry.Name()
		if isStagingName(name) {
			if !changing {
				if err := lease.beginDirectoryChange(); err != nil {
					return err
				}
				changing = true
			}
			if entry.IsDir() || os.Remove(filepath.Join(root, name)) != nil {
				return errors.New("local role staging entry is invalid")
			}
			continue
		}
		if name != rootMarkerName && name != rootLockName && name != "current" && name != "watermark" && !strings.HasPrefix(name, "state-") {
			return fmt.Errorf("unknown local role entry %q", name)
		}
	}
	if err := syncDirectory(root); err != nil {
		return err
	}
	if changing || !lease.directoryConfirmed() {
		lease.directorySynced()
	}
	return nil
}

func writeExclusive(path string, raw []byte) error {
	return durablefile.WriteExclusive(path, raw)
}
