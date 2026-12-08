package issuance

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInitializeStorageRetainsOccupiedRootCause(t *testing.T) {
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	err = initializeStorage(t.Context(), path, testBinding(1), nil, [32]byte{}, nil)
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, os.ErrExist) || errors.Is(err, ErrUncertain) {
		t.Fatalf("occupied root returned %v; want unavailable with filesystem cause", err)
	}
}
