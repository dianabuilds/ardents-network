package generation

import (
	"strings"

	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
)

// CleanupGenerations removes non-directory entries in the caller-owned state-
// namespace, except the current and previous names, then syncs the directory.
// The suffix need not be a canonical generation digest. Entries outside that
// namespace and directories are left untouched; a concurrently removed entry
// is not an error. The caller must supply an exclusively owned root.
func CleanupGenerations(root, current, previous string) error {
	return durablefile.PruneFiles(root, func(entry string) bool {
		if !strings.HasPrefix(entry, "state-") {
			return false
		}
		name := strings.TrimPrefix(entry, "state-")
		return name != current && name != previous
	})
}
