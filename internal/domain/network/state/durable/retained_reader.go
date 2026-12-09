package durable

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dianabuilds/ardents-network/internal/encoding/hex32"
)

// RetainedReader holds the existing exclusive State lease without a writable
// probe, cleanup or pointer repair. It grants no mutation surface. The staging
// that this package's interrupted transactions left is admitted and never
// read: the exclusive lease proves that none of it is in progress, and only a
// writable opening removes it.
type RetainedReader struct{ root *Root }

func OpenRetainedReader(path string, limits Limits) (*RetainedReader, error) {
	root, err := openRetained(path, limits, false)
	if err != nil {
		return nil, err
	}
	if err := verifyRetainedLayout(root.path); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	return &RetainedReader{root: root}, nil
}

func (r *RetainedReader) ReadState() (string, []Generation, error) { return r.root.LoadState() }
func (r *RetainedReader) ReadControl() (string, []byte, error)     { return r.root.LoadControl() }
func (r *RetainedReader) Close() error                             { return r.root.Close() }

// retainedStagingEntry reports an entry that this package's own interrupted
// transaction left where a writable opening removes it, with the type that
// opening requires there. Anything else is not staging: it stays an unknown
// entry, so a read-only opening never admits more than a writable one removes.
func retainedStagingEntry(relative string, mode os.FileMode) bool {
	parts := strings.Split(relative, string(filepath.Separator))
	switch len(parts) {
	case 1:
		return mode.IsRegular() && (strings.HasPrefix(parts[0], pointerStagingPrefix) || strings.HasPrefix(parts[0], profileStagingPrefix))
	case 2:
		switch parts[0] {
		case "generations":
			return mode.IsDir() && strings.HasPrefix(parts[1], generationStagingPrefix)
		case "distribution":
			return mode.IsRegular() && strings.HasPrefix(parts[1], pointerStagingPrefix)
		}
	case 3:
		return parts[0] == "distribution" && parts[1] == "generations" && mode.IsDir() && strings.HasPrefix(parts[2], generationStagingPrefix)
	}
	return false
}

func retainedLayoutEntry(relative string, directory bool) bool {
	parts := strings.Split(relative, string(filepath.Separator))
	if relative == "." {
		return directory
	}
	if len(parts) == 1 {
		name := parts[0]
		if name == "generations" || name == "distribution" {
			return directory
		}
		if directory {
			return false
		}
		if name == rootLockName || name == rootMarkerName || name == "current" {
			return true
		}
		if after, ok := strings.CutPrefix(name, "closed-profile-state-"); ok {
			return hex32.Valid(after)
		}
		return strings.HasPrefix(name, "closed-profile-") && strings.HasSuffix(name, ".bin") && hex32.Valid(strings.TrimSuffix(strings.TrimPrefix(name, "closed-profile-"), ".bin"))
	}
	if parts[0] == "distribution" {
		if len(parts) == 2 {
			return parts[1] == "generations" && directory || parts[1] == "current" && !directory
		}
		if parts[1] != "generations" || !hex32.Valid(parts[2]) {
			return false
		}
		return len(parts) == 3 && directory || len(parts) == 4 && parts[3] == "state.bin" && !directory
	}
	if parts[0] != "generations" || !hex32.Valid(parts[1]) {
		return false
	}
	if len(parts) == 2 {
		return directory
	}
	if len(parts) == 3 {
		return parts[2] == "epoch.bin" && !directory || parts[2] == "inputs" && directory
	}
	if len(parts) != 4 || parts[2] != "inputs" || directory {
		return false
	}
	index, err := strconv.Atoi(strings.TrimSuffix(parts[3], ".bin"))
	return err == nil && index >= 0 && index < 64 && parts[3] == fmt.Sprintf("%04d.bin", index)
}

// The inventory admits the staging that a writable opening removes and never
// descends into it; a staging name of another type stays an unknown entry.
func verifyRetainedLayout(root string) error {
	const maximumEntries = maximumRootStableEntries + maximumStateGenerations*70 + maximumControlGenerations*2 + 32
	count := 0
	var visit func(string) error
	visit = func(path string) error {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err == nil && retainedStagingEntry(relative, info.Mode()) {
			return nil
		}
		count++
		if count > maximumEntries {
			return errors.New("retained State inventory exceeds bound")
		}
		if err != nil || !retainedLayoutEntry(relative, info.IsDir()) || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("retained State has an unknown or uncertain entry")
		}
		if !info.IsDir() {
			if !info.Mode().IsRegular() {
				return errors.New("retained State record is not regular")
			}
			return nil
		}
		entries, err := readBoundedDirectory(path, maximumEntries-count)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := visit(filepath.Join(path, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	return visit(root)
}
