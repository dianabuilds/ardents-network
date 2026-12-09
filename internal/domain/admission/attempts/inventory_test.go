//go:build linux || darwin

package attempts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestJournalInventoryBoundary(t *testing.T) {
	for _, extra := range []int{5, 6} {
		t.Run(fmt.Sprint(extra), func(t *testing.T) {
			j, _, _, _ := tokenJournalFixture(t)
			if err := j.Close(); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < extra; i++ {
				if err := os.WriteFile(filepath.Join(j.root, fmt.Sprintf(".attempts-%d", i)), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			entries, err := readJournalInventory(j.root, 9)
			if err != nil || len(entries) != 3+extra {
				t.Fatalf("inventory %d: %v", len(entries), err)
			}
			got, err := OpenRetained(j.root, j.network, j.clock)
			if extra == 5 {
				if err != nil {
					t.Fatal(err)
				}
				if err := got.Close(); err != nil {
					t.Fatal(err)
				}
			} else if got != nil || err == nil || err.Error() != "admission token journal root shape unavailable" {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}

func TestJournalInventoryRejectsNonDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, want := os.ReadDir(path)
	_, got := readJournalInventory(path, 9)
	if want == nil || got == nil || got.Error() != want.Error() {
		t.Fatalf("got %v; ReadDir: %v", got, want)
	}
}

func TestJournalInventoryRejectsFIFOWithoutWaiting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := readJournalInventory(path, 9); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, syscall.ENOTDIR) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("opening FIFO blocked")
	}
}
