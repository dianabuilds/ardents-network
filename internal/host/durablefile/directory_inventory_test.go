package durablefile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

type inventoryReader struct {
	entries           []os.DirEntry
	requests          []int
	readErr, closeErr error
	closes            int
}

func (r *inventoryReader) ReadDir(n int) ([]os.DirEntry, error) {
	r.requests = append(r.requests, n)
	if len(r.entries) == 0 {
		return nil, r.readErr
	}
	next := r.entries[:1]
	r.entries = r.entries[1:]
	return next, nil
}
func (r *inventoryReader) Close() error { r.closes++; return r.closeErr }

func TestDirectoryInventoryShortReads(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b", "c", "d"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(entries)
	for _, tc := range []struct {
		limit    int
		requests []int
		first    string
	}{{1, []int{1}, "d"}, {3, []int{3, 2, 1}, "b"}, {5, []int{5, 4, 3, 2, 1}, "a"}} {
		r := &inventoryReader{entries: slices.Clone(entries), readErr: io.EOF}
		got, err := readDirectory(r, tc.limit)
		if err != nil || r.closes != 1 || !slices.Equal(r.requests, tc.requests) || len(got) != min(tc.limit, len(entries)) || got[0].Name() != tc.first || !got[0].IsDir() {
			t.Fatalf("limit %d: entries %v, err %v, requests %v, closes %d", tc.limit, got, err, r.requests, r.closes)
		}
	}
}

func TestDirectoryInventoryFailures(t *testing.T) {
	root := t.TempDir()
	if _, err := ReadDirectory(root, 0); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("zero limit: %v", err)
	}
	if entries, err := ReadDirectory(root, 1); err != nil || len(entries) != 0 {
		t.Fatalf("vacant: %v, %v", entries, err)
	}
	for _, readErr := range []error{io.EOF, io.ErrUnexpectedEOF, errors.Join(io.EOF, io.ErrUnexpectedEOF)} {
		r := &inventoryReader{readErr: readErr, closeErr: os.ErrClosed}
		entries, err := readDirectory(r, 1)
		if entries != nil || r.closes != 1 || !errors.Is(err, os.ErrClosed) || errors.Is(err, io.ErrUnexpectedEOF) != (readErr != io.EOF) {
			t.Fatalf("read %v: entries %v, err %v, closes %d", readErr, entries, err, r.closes)
		}
	}
}
