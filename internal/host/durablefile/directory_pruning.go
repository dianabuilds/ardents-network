package durablefile

import (
	"errors"
	"os"
	"path/filepath"
)

// PruneFiles removes selected non-directory entries in lexical name order, then
// syncs the directory. A concurrently removed entry is not an error. The caller
// must exclusively own the root and supply a non-nil selection predicate;
// namespace and retention policy belong to that caller. The predicate runs
// synchronously and is not retained. A removal failure stops further work.
func PruneFiles(root string, selected func(string) bool) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !selected(entry.Name()) {
			continue
		}
		if err := os.Remove(filepath.Join(root, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return SyncDirectory(root)
}
