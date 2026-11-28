package durablefile

import (
	"path/filepath"
	"testing"
)

func TestSyncDirectoryFlushesExistingDirectory(t *testing.T) {
	root := t.TempDir()
	if err := SyncDirectory(root); err != nil {
		t.Fatalf("SyncDirectory(%q): %v", root, err)
	}
}

func TestSyncDirectoryRefusesMissingPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	if err := SyncDirectory(missing); err == nil {
		t.Fatal("SyncDirectory accepted a nonexistent directory")
	}
}
