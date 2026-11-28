//go:build !windows

package custody

import (
	"os"

	"github.com/dianabuilds/ardents-network/internal/durablefile"
)

func durableRename(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }

// The Windows counterpart is the documented no-op compensation (#1040); only
// the Unix-family flush delegates to the shared mechanism.
func syncDirectory(path string) error { return durablefile.SyncDirectory(path) }
