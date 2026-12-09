//go:build !windows

package durable

import (
	"os"
	"path/filepath"
	"testing"
)

// A symlink with a staging name is not the staging of an interrupted
// transaction: the reader neither admits it nor follows it.
func TestRetainedReaderRefusesSymlinkWithStagingName(t *testing.T) {
	path, _, _, _ := retainedTestHistory(t)
	external := t.TempDir()
	target := filepath.Join(external, "elsewhere")
	if err := os.WriteFile(target, []byte("not staging"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{filepath.Join("generations", ".stage-link"), ".current-link", filepath.Join("distribution", "generations", ".stage-link")} {
		if err := os.Symlink(target, filepath.Join(path, name)); err != nil {
			t.Fatal(err)
		}
	}
	before := retainedTreeOf(t, path)
	if reader, err := OpenRetainedReader(path, testLimits()); err == nil {
		_ = reader.Close()
		t.Fatal("repair reader admitted a symlink with a staging name")
	}
	retainedTreeUnchanged(t, path, before)
}
