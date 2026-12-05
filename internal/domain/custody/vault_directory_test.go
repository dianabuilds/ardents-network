package custody

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func readSmallFile(path string) ([]byte, error) {
	return readRegularFile(path, maximumFloorBytes)
}

func writeAtomicPrivate(path string, body []byte) (resultErr error) {
	directory := filepath.Dir(path)
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, root.Close()) }()
	held := vaultDirectory{path: directory, root: root}
	return held.writeAtomic(filepath.Base(path), body)
}

func testVaultPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "vault")
}
