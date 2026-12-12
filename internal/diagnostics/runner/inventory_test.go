//go:build linux

package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
)

func TestInventoryEncoding(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".git", "a"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("z", "")
	write("a/é:", "π")
	write("a/.git", "worktree")
	write(".git/index", "ignored")
	check := func(content string) {
		t.Helper()
		want := fmt.Sprintf("%x", sha256.Sum256([]byte("5:a/é::2\n"+content+"1:z:0\n")))
		if got := sourceDiffDigest(t.Context(), root); got != want {
			t.Fatalf("digest %s, want %s", got, want)
		}
	}
	check("π")
	write("a/é:", "xy")
	write(".git/index", "updated")
	check("xy")
	if err := os.Symlink("z", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if sourceDiffDigest(t.Context(), root) != "unavailable" {
		t.Fatal("symlink accepted")
	}
}

func TestInventoryFileCount(t *testing.T) {
	root := t.TempDir()
	for i := range 20001 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprint(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if i == 19999 && sourceDiffDigest(t.Context(), root) == "unavailable" {
			t.Fatal("20000 files refused")
		}
	}
	if sourceDiffDigest(t.Context(), root) != "unavailable" {
		t.Fatal("20001 files accepted")
	}
}

func TestInventoryFileSize(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "data")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int64{64 << 20, 64<<20 + 1} {
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
		if got := sourceDiffDigest(t.Context(), root); (got == "unavailable") != (size > 64<<20) {
			t.Fatalf("size %d: %s", size, got)
		}
		entries, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if target == path {
				t.Fatalf("file still open after size %d", size)
			}
		}
	}
}

func TestInventoryReadFailureAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	data := bytes.NewBufferString("ab")
	reader := inventoryReader{ctx: ctx, reader: data}
	var block [1]byte
	if n, err := reader.Read(block[:]); n != 1 || err != nil {
		t.Fatalf("first read: %d, %v", n, err)
	}
	cancel()
	if n, err := reader.Read(block[:]); n != 0 || !errors.Is(err, context.Canceled) || data.Len() != 1 {
		t.Fatalf("canceled read: %d, %v", n, err)
	}
	failure := errors.New("read failed")
	reader = inventoryReader{ctx: t.Context(), reader: iotest.ErrReader(failure)}
	if _, err := reader.Read(block[:]); !errors.Is(err, failure) {
		t.Fatalf("read failure: %v", err)
	}
}

func TestInventoryConcurrentWalks(t *testing.T) {
	for i := range 4 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			root := t.TempDir()
			data := bytes.Repeat([]byte{byte(i)}, 65537)
			if err := os.WriteFile(filepath.Join(root, "f"), data, 0600); err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("%x", sha256.Sum256(append([]byte("1:f:65537\n"), data...)))
			t.Parallel()
			if got := sourceDiffDigest(t.Context(), root); got != want {
				t.Fatalf("digest %s, want %s", got, want)
			}
		})
	}
}
