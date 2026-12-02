//go:build linux || darwin

package artifacts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestObservedInputCancellationDuringFinalRead(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "original")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	final := false
	inputs := NewObservedInputs(ctx, func(action string, file *os.File) {
		if final && action == "check" {
			cancel()
			// Lose the original descriptor after its read, before handoff.
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
		}
	})
	original, err := inputs.Acquire(path, 1024, true)
	if err != nil {
		t.Fatal(err)
	}
	final = true
	err = inputs.Check()
	if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrObservedInput) {
		t.Fatal("final check lost cancellation or the physical input failure", err)
	}
	if err := inputs.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("physical close failure lost", err)
	}
	for _, b := range original.Bytes() {
		if b != 0 {
			t.Fatal("retained bytes survived Close")
		}
	}
}
