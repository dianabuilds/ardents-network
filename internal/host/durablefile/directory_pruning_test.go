package durablefile

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestPruneFilesStopsAtFirstRemovalFailure(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var visited []string
	err := PruneFiles(root, func(name string) bool {
		visited = append(visited, name)
		if name == "b" {
			// Deterministically replace this selected file with a nonempty directory
			// between inventory and removal. The native failure must stop pruning.
			path := filepath.Join(root, name)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(path, "child"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		return true
	})
	if err == nil {
		t.Fatal("removal failure was lost")
	}
	if !reflect.DeepEqual(visited, []string{"a", "b"}) {
		t.Fatalf("selection order = %v", visited)
	}
	if _, err := os.Stat(filepath.Join(root, "a")); !os.IsNotExist(err) {
		t.Fatalf("first entry: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "c")); err != nil || string(raw) != "c" {
		t.Fatalf("later entry = %q, %v", raw, err)
	}
}

func TestPruneFilesIgnoresAlreadyRemovedEntryAndDirectories(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "directory"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var visited []string
	if err := PruneFiles(root, func(name string) bool {
		visited = append(visited, name)
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(visited, []string{"file"}) {
		t.Fatalf("selected entries = %v", visited)
	}
	if info, err := os.Stat(filepath.Join(root, "directory")); err != nil || !info.IsDir() {
		t.Fatalf("directory = %v, %v", info, err)
	}
}
