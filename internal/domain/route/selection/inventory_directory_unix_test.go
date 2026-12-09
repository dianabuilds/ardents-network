//go:build linux || darwin

package selection

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestSelectionInventoryRejectsFIFOWithoutWaiting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := readSelectionInventory(path, 11); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, syscall.ENOTDIR) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("opening FIFO blocked")
	}
}
