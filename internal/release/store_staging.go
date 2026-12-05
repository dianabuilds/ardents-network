package release

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// cleanupFloorStoreStaging removes interrupted staging from a previous
// crash. The scan is bounded so a corrupt state root fails closed.
func cleanupFloorStoreStaging(root *os.Root) error {
	for directory, prefix := range map[string]string{".": ".current-", "generations": ".stage-"} {
		entries, err := readFloorStoreDirectory(root, directory, 64)
		if err != nil {
			return fmt.Errorf("release: scan state root: %w", err)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), prefix) {
				continue
			}
			if err := root.RemoveAll(filepath.Join(directory, entry.Name())); err != nil {
				return fmt.Errorf("release: remove interrupted staging %q: %w", entry.Name(), err)
			}
		}
	}
	return nil
}

func createFloorStoreStagingDirectory(root *os.Root, parent, prefix string) (string, error) {
	for attempts := 0; attempts < 16; attempts++ {
		name, err := floorStoreStagingName(prefix)
		if err != nil {
			return "", err
		}
		path := filepath.Join(parent, name)
		if err := root.Mkdir(path, 0o700); err == nil {
			return path, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("release: cannot allocate unique generation staging")
}

func createFloorStoreStagingFile(root *os.Root, parent, prefix string) (*os.File, string, error) {
	for attempts := 0; attempts < 16; attempts++ {
		name, err := floorStoreStagingName(prefix)
		if err != nil {
			return nil, "", err
		}
		path := filepath.Join(parent, name)
		file, err := root.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return file, path, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
	}
	return nil, "", errors.New("release: cannot allocate unique pointer staging")
}

func floorStoreStagingName(prefix string) (string, error) {
	var suffix [16]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", fmt.Errorf("release: generate staging name: %w", err)
	}
	return prefix + hex.EncodeToString(suffix[:]), nil
}
