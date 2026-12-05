package release

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func publishFloorGeneration(root *os.Root, generations, name string, payload []byte, roots []rootArchiveEntry) error {
	staging, err := createFloorStoreStagingDirectory(root, generations, ".stage-")
	if err != nil {
		return fmt.Errorf("release: create generation staging: %w", err)
	}
	if err := writeSyncedFile(root, filepath.Join(staging, "state.bin"), payload); err != nil {
		return cleanupStagedGeneration(root, staging, err)
	}
	if err := writeRootArchive(root, staging, roots); err != nil {
		return cleanupStagedGeneration(root, staging, err)
	}
	if err := syncDirectory(root, staging); err != nil {
		return cleanupStagedGeneration(root, staging, fmt.Errorf("release: sync staged generation: %w", err))
	}
	final := filepath.Join(generations, name)
	if err := durableRename(root, staging, final); err != nil {
		return cleanupStagedGeneration(root, staging, fmt.Errorf("release: publish generation: %w", err))
	}
	if err := syncDirectory(root, generations); err != nil {
		return fmt.Errorf("release: sync generations directory: %w", err)
	}
	return nil
}

func cleanupStagedGeneration(root *os.Root, path string, cause error) error {
	return errors.Join(cause, root.RemoveAll(path))
}

func writeFloorStorePointer(root *os.Root, name string) (resultErr error) {
	temporary, path, err := createFloorStoreStagingFile(root, ".", ".current-")
	if err != nil {
		return fmt.Errorf("release: create current pointer staging: %w", err)
	}
	defer func() {
		removeErr := root.Remove(path)
		if errors.Is(removeErr, os.ErrNotExist) {
			removeErr = nil
		}
		resultErr = errors.Join(resultErr, removeErr)
	}()
	if err = temporary.Chmod(0o600); err == nil {
		_, err = temporary.WriteString(name + "\n")
	}
	if err == nil {
		err = temporary.Sync()
	}
	closeErr := temporary.Close()
	if err != nil {
		return fmt.Errorf("release: write current pointer: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("release: close current pointer: %w", closeErr)
	}
	if err := durableRename(root, path, "current"); err != nil {
		return fmt.Errorf("release: replace current pointer: %w", err)
	}
	if err := syncDirectory(root, "."); err != nil {
		return fmt.Errorf("release: sync state-root pointer: %w", err)
	}
	return nil
}

func floorGenerationID(payload []byte, roots []rootArchiveEntry) string {
	hash := sha256.New()
	_, _ = hash.Write(payload)
	for _, root := range roots {
		_, _ = hash.Write(root.bytes)
	}
	return hex.EncodeToString(hash.Sum(nil))
}
