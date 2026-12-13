package issuance

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

// Observe the first cancellation poll after key selection, before BlindSign.
type signingObservation struct {
	context.Context
	once    sync.Once
	observe func()
}

func (c *signingObservation) Err() error {
	c.once.Do(c.observe)
	return c.Context.Err()
}

func TestSignReadsMaterialOnceOnEachSide(t *testing.T) {
	store, v, _ := resultOwners(t)
	batch, _, _, verify := resultFixture(t, v, 3, 2, 1)
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	path := filepath.Join(store.state.path, "issuer.keys")
	// Close separates accesses even when Linux coalesces adjacent read events.
	if _, err = syscall.InotifyAddWatch(fd, path, syscall.IN_ACCESS|syscall.IN_CLOSE_NOWRITE); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		var events [8 * syscall.SizeofInotifyEvent]byte
		n, err := syscall.Read(fd, events[:])
		if err != nil || n != 2*syscall.SizeofInotifyEvent ||
			binary.NativeEndian.Uint32(events[4:]) != syscall.IN_ACCESS ||
			binary.NativeEndian.Uint32(events[syscall.SizeofInotifyEvent+4:]) != syscall.IN_CLOSE_NOWRITE {
			t.Fatalf("want one material access and close, got %d event bytes, %v", n, err)
		}
	}
	response, err := store.sign(&signingObservation{Context: t.Context(), observe: check}, batch)
	if err != nil {
		t.Fatal(err)
	}
	check()
	verify(response)
}

func TestSignRefusesMaterialChangeDuringOperation(t *testing.T) {
	store, v, _ := resultOwners(t)
	batch, _, _, _ := resultFixture(t, v, 1, 1, 1)
	path := filepath.Join(store.state.path, "issuer.keys")
	info := store.state.files["issuer.keys"]
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(original)
	write := func(raw []byte) {
		t.Helper()
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
		if err := store.state.checkIdentity(); err != nil {
			t.Fatal("metadata changed", err)
		}
	}
	ctx := &signingObservation{Context: t.Context(), observe: func() {
		// Change an unselected key without changing the retained metadata.
		original[len(original)-1] ^= 1
		write(original)
		original[len(original)-1] ^= 1
	}}
	response, first := store.sign(ctx, batch)
	if response != nil || !errors.Is(first, ErrUnavailable) {
		t.Fatal("changed material", first)
	}
	write(original)
	if response, err := store.sign(t.Context(), batch); response != nil || err != first {
		t.Fatal("sign after restoration", err)
	}
	if store.Check() != first || !errors.Is(store.Close(), first) {
		t.Fatal("lost original failure")
	}
}

func TestSignRetainsBoundedReadFailure(t *testing.T) {
	store, v, _ := resultOwners(t)
	batch, _, _, _ := resultFixture(t, v, 1, 1, 1)
	path := filepath.Join(store.state.path, "issuer.keys")
	if err := os.Truncate(path, maximumMaterial+1); err != nil {
		t.Fatal(err)
	}
	// Isolate readOwned's size refusal from the preceding metadata check.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	store.state.files["issuer.keys"] = info
	if err := store.state.checkIdentity(); err != nil {
		t.Fatal(err)
	}
	response, first := store.sign(t.Context(), batch)
	if response != nil || !errors.Is(first, ErrUnavailable) || store.Check() != first || !errors.Is(store.Close(), first) {
		t.Fatal("read refusal", first)
	}
}
