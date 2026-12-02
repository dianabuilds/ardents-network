package durablefile

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestReadBoundedReturnsExactBytesWithinBound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("exact"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := ReadBounded(path, 5, "bound refusal")
	if err != nil || string(raw) != "exact" {
		t.Fatalf("read = %q, %v", raw, err)
	}
}

func TestReadBoundedRefusesOversizedWithCallerProse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("toolong"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := ReadBounded(path, 3, "custom bound refusal")
	if err == nil || err.Error() != "custom bound refusal" {
		t.Fatalf("oversized read = %v; want caller bound refusal", err)
	}
}

func TestReadBoundedMissingFile(t *testing.T) {
	_, err := ReadBounded(filepath.Join(t.TempDir(), "absent"), 8, "bound")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing read = %v; want not-exist", err)
	}
}

func TestReadBoundedReopensAReplacedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "value")
	next := filepath.Join(dir, "next")
	if err := os.WriteFile(path, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, err := ReadBounded(path, 5, "bound"); err != nil || string(raw) != "first" {
		t.Fatalf("original read = %q, %v", raw, err)
	}
	if err := os.WriteFile(next, []byte("later"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	if raw, err := ReadBounded(path, 5, "bound"); err != nil || string(raw) != "later" {
		t.Fatalf("replacement read = %q, %v", raw, err)
	}
}

func TestReadBoundedAtMaxInt64ReturnsFileBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	body, err := ReadBounded(path, math.MaxInt64, "bound refusal")
	if err != nil || string(body) != "x" {
		t.Fatalf("read = %q, %v; want x, nil", body, err)
	}
}

func TestReadBoundedIntoReopensAndDoesNotExposeThePreviousContents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "value")
	var scratch [6]byte
	for _, test := range []struct {
		contents string
		oversize bool
	}{
		{"first", false},
		{"new", false},
		{"longer", true},
		{"", false},
	} {
		next := path + ".next"
		if err := os.WriteFile(next, []byte(test.contents), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, path); err != nil {
			t.Fatal(err)
		}
		contents, err := ReadBoundedInto(path, scratch[:], "bound refusal")
		if test.oversize {
			if contents != nil || err == nil || err.Error() != "bound refusal" {
				t.Fatalf("oversize read = %q, %v", contents, err)
			}
			continue
		}
		if err != nil || string(contents) != test.contents || cap(contents) != len(contents) {
			t.Fatalf("read = %q, %v; want %q with no extra bytes", contents, err, test.contents)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBoundedInto(path, scratch[:], "bound refusal"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing read = %v; want not-exist", err)
	}
}
