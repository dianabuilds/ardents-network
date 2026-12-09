package durablefile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteExclusiveCreatesThenRefusesExisting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marker")
	if err := WriteExclusive(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "first" {
		t.Fatalf("contents = %q, %v", raw, err)
	}
	if err := WriteExclusive(path, []byte("second")); err == nil {
		t.Fatal("exclusive write replaced an existing target")
	}
}

func TestReplaceFileReplacesAndCleansStaging(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "current"), []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceFile(root, ".current-", "current", []byte("new\n")); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "current")); err != nil || string(raw) != "new\n" {
		t.Fatalf("replaced contents = %q, %v", raw, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "current" {
			t.Fatalf("staging residue left behind: %s", entry.Name())
		}
	}
}

func TestReplaceFileCleansStagingWhenRenameFails(t *testing.T) {
	root := t.TempDir()
	destination := filepath.Join(root, "current")
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(destination, "sentinel")
	if err := os.WriteFile(sentinel, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceFile(root, ".stage-", "current", []byte("replacement")); err == nil {
		t.Fatal("replacement of a directory succeeded")
	}
	if raw, err := os.ReadFile(sentinel); err != nil || string(raw) != "original" {
		t.Fatalf("original destination contents = %q, %v", raw, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "current" || !entries[0].IsDir() {
		t.Fatalf("unexpected entries after failed replacement: %v", entries)
	}
}

func TestReplaceFileReportsStagingCleanupAfterSyncFailure(t *testing.T) {
	syncErr := errors.New("staging sync failed")
	unlinkErr := errors.New("staging unlink failed")
	for _, test := range []struct {
		name   string
		remove func(string) error
		left   bool
	}{
		{"removed", os.Remove, false},
		{"retained", func(string) error { return unlinkErr }, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			final := filepath.Join(root, "watermark")
			if err := os.WriteFile(final, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			var stage string
			failSync := func(file *os.File) error {
				stage = file.Name()
				return syncErr
			}
			err := replaceFile(root, ".watermark-", "watermark", []byte("candidate"), failSync, test.remove)
			if !errors.Is(err, syncErr) || errors.Is(err, unlinkErr) != test.left {
				t.Fatalf("unexpected staging error: %v", err)
			}
			if raw, err := os.ReadFile(final); err != nil || string(raw) != "original" {
				t.Fatalf("committed file after sync failure = %q, %v", raw, err)
			}
			raw, err := os.ReadFile(stage)
			if test.left {
				if err != nil || string(raw) != "candidate" {
					t.Fatalf("retained staging = %q, %v", raw, err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("staging after successful unlink: %v", err)
			}
		})
	}
}
