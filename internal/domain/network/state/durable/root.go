package durable

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
)

const (
	rootMarkerName = ".ardents-network-state-v1"
	rootMarker     = "ardents-network-state-v1\n"
	rootLockName   = ".ardents-network-state-lock"

	// Staging names of this package's own transactions. Every writable
	// opening removes them; a read-only opening admits and never reads them.
	pointerStagingPrefix    = ".current-"
	profileStagingPrefix    = ".closed-profile-"
	generationStagingPrefix = ".stage-"

	// The root retains a marker, lease, generations directory, distribution
	// directory, current pointer, and two ClosedProfile files per generation.
	maximumRootStableEntries = 5 + 2*maximumStateGenerations
	// Interrupted transactions can accumulate across crashes. Recovery scans a
	// finite number before removing only the staging names it owns.
	maximumOwnedStagingEntries = maximumStateGenerations
)

var errDirectoryBound = errors.New("directory exceeds its entry bound")

// Root owns the only writer lease and physical State-root transaction.
type Root struct {
	profilePaths  closedProfilePaths               // root.mu; names only
	profileRecord [closedProfileStateSize + 1]byte // root.mu; never returned
	limits        Limits
	mu            sync.Mutex
	path          string
	lease         rootLease
	// stagingRetained is fixed at opening. A read-only opening removes no
	// staging, so its reads skip the staging that an interrupted transaction
	// left instead of failing below it.
	stagingRetained bool
	closed          bool
	closeErr        error
}

func Open(path string, limits Limits) (openedRoot *Root, resultErr error) {
	return openRoot(path, limits, false)
}

// OpenFresh claims only an existing vacant directory. The exclusively born
// lease is retained even after a failed preparation, so retry cannot recover
// or adopt an interrupted initialization as a new root.
func OpenFresh(path string, limits Limits) (*Root, error) {
	return openRoot(path, limits, true)
}

func openRoot(path string, limits Limits, fresh bool) (openedRoot *Root, resultErr error) {
	if limits.EpochBytes <= 0 || limits.RecordBytes <= 0 || limits.ClosedProfileBytes <= 0 {
		return nil, errors.New("state storage bounds are invalid")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if fresh {
		info, err := os.Lstat(absolute)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.Join(errors.New("initial State requires an existing directory"), err)
		}
		entries, err := readBoundedDirectory(absolute, 1)
		if err != nil || len(entries) != 0 {
			return nil, errors.Join(errors.New("initial State requires a vacant root"), err)
		}
	} else if err := inspectRoot(absolute); err != nil {
		return nil, err
	}
	var lease rootLease
	if fresh {
		lease, err = acquireFreshRootLease(absolute)
	} else {
		lease, err = acquireRootLease(absolute)
	}
	if err != nil {
		return nil, err
	}
	opened := false
	defer func() {
		if !opened {
			if releaseErr := lease.release(); releaseErr != nil {
				resultErr = errors.Join(resultErr, releaseErr)
			}
		}
	}()
	if fresh {
		entries, err := readBoundedDirectory(absolute, 2)
		if err != nil || len(entries) != 1 || entries[0].Name() != rootLockName {
			return nil, errors.Join(errors.New("initial State root changed before claim"), err)
		}
	}
	if err := prepareRoot(absolute); err != nil {
		return nil, err
	}
	if err := verifyRootWritable(absolute); err != nil {
		return nil, err
	}
	root := &Root{path: absolute, lease: lease, limits: limits}
	if err := root.prepareControl(); err != nil {
		return nil, err
	}
	opened = true
	return root, nil
}

// Close releases the root lease once and retains its terminal result.
func (root *Root) Close() error {
	root.mu.Lock()
	defer root.mu.Unlock()
	if root.closed {
		return root.closeErr
	}
	root.closed = true
	root.closeErr = root.lease.release()
	return root.closeErr
}

func (root *Root) available() error {
	if root.closed {
		return errors.New("network state store is closed")
	}
	return nil
}

func inspectRoot(root string) error {
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return fmt.Errorf("create state root: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("inspect state root: %w", err)
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("state root is not an owned directory")
	}
	markerInfo, markerErr := os.Lstat(filepath.Join(root, rootMarkerName))
	if markerErr == nil {
		if !markerInfo.Mode().IsRegular() || markerInfo.Mode()&os.ModeSymlink != 0 {
			return errors.New("state root ownership marker is not a regular file")
		}
		return nil
	}
	if !os.IsNotExist(markerErr) {
		return fmt.Errorf("inspect state root ownership marker: %w", markerErr)
	}
	entries, readErr := readBoundedDirectory(root, 2)
	if readErr != nil || len(entries) > 1 || len(entries) == 1 && entries[0].Name() != rootLockName {
		return errors.New("refusing to claim a non-empty unowned state root")
	}
	return nil
}

func prepareRoot(root string) error {
	if err := ensureRootMarker(root); err != nil {
		return err
	}
	generations := filepath.Join(root, "generations")
	if info, err := os.Lstat(generations); os.IsNotExist(err) {
		if err := os.Mkdir(generations, 0o700); err != nil {
			return fmt.Errorf("create generations directory: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("inspect generations directory: %w", err)
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("state generations root is not an owned directory")
	}
	if err := cleanupOwnedStaging(root, generations); err != nil {
		return err
	}
	return durablefile.SyncDirectory(root)
}

func ensureRootMarker(root string) error {
	markerPath := filepath.Join(root, rootMarkerName)
	info, err := os.Lstat(markerPath)
	if err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("state root ownership marker is not a regular file")
		}
		contents, readErr := readBoundedFile(markerPath, int64(len(rootMarker)))
		if readErr != nil || !bytes.Equal(contents, []byte(rootMarker)) {
			return errors.New("state root ownership marker is invalid")
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("inspect state root ownership marker: %w", err)
	}
	entries, readErr := readBoundedDirectory(root, 2)
	if readErr != nil || len(entries) != 1 || entries[0].Name() != rootLockName {
		return errors.New("refusing to claim a non-empty unowned state root")
	}
	if err := writeSynced(markerPath, []byte(rootMarker)); err != nil {
		return fmt.Errorf("create state root ownership marker: %w", err)
	}
	return durablefile.SyncDirectory(root)
}

// Both scans complete before the first removal, so an invalid or over-bound
// inventory removes nothing. Only the directories that changed are synced.
func cleanupOwnedStaging(root, generations string) error {
	rootStaging, err := scanRootStaging(root)
	if err != nil {
		return fmt.Errorf("scan owned state root: %w", err)
	}
	generationStaging, _, err := scanGenerationStaging(generations)
	if err != nil {
		return fmt.Errorf("scan state generations root: %w", err)
	}
	for _, name := range rootStaging {
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			return fmt.Errorf("remove interrupted owned state %q: %w", name, err)
		}
	}
	for _, name := range generationStaging {
		if err := os.RemoveAll(filepath.Join(generations, name)); err != nil {
			return fmt.Errorf("remove interrupted state generation %q: %w", name, err)
		}
	}
	for _, changed := range []struct {
		directory string
		removed   []string
	}{{root, rootStaging}, {generations, generationStaging}} {
		if len(changed.removed) != 0 {
			if err := durablefile.SyncDirectory(changed.directory); err != nil {
				return err
			}
		}
	}
	return nil
}

func scanRootStaging(root string) ([]string, error) {
	entries, err := readBoundedDirectory(root, maximumRootStableEntries+maximumOwnedStagingEntries)
	if err != nil {
		return nil, err
	}
	stable := 0
	staging := make([]string, 0)
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, pointerStagingPrefix) && !strings.HasPrefix(name, profileStagingPrefix) {
			stable++
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("inspect staging %q: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("owned staging %q is not a regular file", name)
		}
		staging = append(staging, name)
	}
	if stable > maximumRootStableEntries || len(staging) > maximumOwnedStagingEntries {
		return nil, errors.New("state root exceeds its entry bound")
	}
	return staging, nil
}

func scanGenerationStaging(generations string) ([]string, int, error) {
	entries, err := readBoundedDirectory(generations, maximumStateGenerations+maximumOwnedStagingEntries)
	if err != nil {
		return nil, 0, err
	}
	committed := 0
	staging := make([]string, 0)
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, generationStagingPrefix) {
			committed++
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, 0, fmt.Errorf("inspect generation staging %q: %w", name, err)
		}
		if !info.IsDir() {
			return nil, 0, fmt.Errorf("generation staging %q is not a directory", name)
		}
		staging = append(staging, name)
	}
	if committed > maximumStateGenerations || len(staging) > maximumOwnedStagingEntries {
		return nil, 0, errors.New("state generations root exceeds its entry bound")
	}
	return staging, committed, nil
}

func verifyRootWritable(root string) error {
	probe, err := os.CreateTemp(root, pointerStagingPrefix+"durability-")
	if err != nil {
		return fmt.Errorf("create state durability probe: %w", err)
	}
	path := probe.Name()
	_, writeErr := probe.Write(make([]byte, 4096))
	if writeErr == nil {
		writeErr = probe.Sync()
	}
	closeErr := probe.Close()
	removeErr := os.Remove(path)
	if err := errors.Join(writeErr, closeErr, removeErr); err != nil {
		return fmt.Errorf("complete state durability probe: %w", err)
	}
	if err := durablefile.SyncDirectory(root); err != nil {
		return fmt.Errorf("sync state durability probe: %w", err)
	}
	return nil
}

func readBoundedFile(path string, maximum int64) ([]byte, error) {
	return durablefile.ReadBounded(path, maximum, "file exceeds its framing bound")
}

func readBoundedDirectory(path string, maximum int) ([]os.DirEntry, error) {
	directory, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	entries, readErr := directory.ReadDir(maximum + 1)
	closeErr := directory.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if len(entries) > maximum {
		return nil, errDirectoryBound
	}
	sort.Slice(entries, func(first, second int) bool { return entries[first].Name() < entries[second].Name() })
	return entries, nil
}
