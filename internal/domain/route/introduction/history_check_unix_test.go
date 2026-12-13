//go:build linux || darwin

package introduction

import (
	"encoding/binary"
	"errors"
	"os"
	"strconv"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func snapshotFixture(t testing.TB, count int) (*History, Binding) {
	t.Helper()
	h, _, _, binding := newHistoryFixture(t)
	if count != 0 {
		h.floor = time.Unix(1800000000, 0).UTC()
		for i := 1; i <= count; i++ {
			var key [32]byte
			binary.BigEndian.PutUint64(key[:], uint64(i))
			h.entries[key] = h.floor.Add(time.Minute)
		}
		h.raw = h.encodeSorted(h.entries, h.floor)
		if err := h.store.commit(h.raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Check(); err != nil {
		t.Fatal(err)
	}
	return h, binding
}

func BenchmarkHistoryCheck(b *testing.B) {
	for _, count := range []int{0, 128, 1024} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			h, _ := snapshotFixture(b, count)
			b.ReportAllocs()
			for b.Loop() {
				if err := h.Check(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// The supervision check signals from inside the transaction. Reserve is the
// sole competitor. Measure from its call to entry into its own verification,
// including scheduling and the short registry preamble but excluding its I/O.
type timedHistoryStorage struct {
	historyStorage
	started      chan struct{}
	registration bool
	entered      time.Time
}

func (s *timedHistoryStorage) verify(raw []byte) error {
	if s.registration {
		s.entered = time.Now()
	} else {
		s.started <- struct{}{}
	}
	s.registration = !s.registration
	return s.historyStorage.verify(raw)
}

func BenchmarkRegistrationWait(b *testing.B) {
	for _, count := range []int{0, 128, 1024} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			h, binding := snapshotFixture(b, count)
			r, err := NewRegistry(h)
			if err != nil {
				b.Fatal(err)
			}
			storage := &timedHistoryStorage{historyStorage: h.store, started: make(chan struct{})}
			h.store = storage
			defer func() { h.store = storage.historyStorage }()
			done := make(chan error, 1)
			var wait time.Duration
			// Expired entries still require full verification and allow Reserve at 1024.
			now := time.Unix(1800000100, 0).UTC()
			for b.Loop() {
				go func() { done <- r.Check(binding) }()
				select {
				case <-storage.started:
				case err := <-done:
					b.Fatal(err)
				}
				start := time.Now()
				capacity, err := r.Reserve(now)
				wait += storage.entered.Sub(start)
				if checkErr := <-done; checkErr != nil || err != nil {
					b.Fatal(checkErr, err)
				}
				capacity.Release()
			}
			b.ReportMetric(float64(wait)/float64(b.N), "wait-ns/op")
		})
	}
}

// Vary the expectation so inode, size and timestamps all pass. Each failure
// must come from comparing the pinned file, even after a successful Check.
func TestHistoryExactSnapshot(t *testing.T) {
	for _, fault := range []string{"truncated", "extra byte", "first", "last", "read error"} {
		t.Run(fault, func(t *testing.T) {
			h, _ := snapshotFixture(t, slotMaximum)
			switch fault {
			case "truncated":
				h.raw = append(h.raw, 0)
			case "extra byte":
				h.raw = h.raw[:len(h.raw)-1]
			case "first":
				h.raw[0] ^= 1
			case "last":
				h.raw[len(h.raw)-1] ^= 1
			case "read error":
				files := h.store.(*historyFiles)
				writeOnly, err := os.OpenFile(files.path, os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				if err := files.snapshot.Close(); err != nil {
					t.Fatal(err)
				}
				files.snapshot = writeOnly
			}
			first := h.Check()
			if first == nil || h.Failure() != first || h.Check() != first || !errors.Is(h.Close(), first) {
				t.Fatal("snapshot failure not retained", first)
			}
			if fault == "read error" && !errors.Is(first, syscall.EBADF) {
				t.Fatal("lost original read error", first)
			}
		})
	}
}

type heldHistoryCheck struct {
	historyStorage
	started, resume chan struct{}
	checks          int
}

func (s *heldHistoryCheck) verify(raw []byte) error {
	s.checks++
	if s.checks == 1 {
		close(s.started)
		<-s.resume
	}
	return s.historyStorage.verify(raw)
}

func TestHistoryStopDuringCheck(t *testing.T) {
	h, binding := snapshotFixture(t, 128)
	r, err := NewRegistry(h)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		// Keep the same user borrow as a receiving exchange until its
		// verification has returned. Close must wait even after Stop.
		if err := r.borrow(); err != nil {
			t.Fatal(err)
		}
		held := &heldHistoryCheck{historyStorage: h.store, started: make(chan struct{}), resume: make(chan struct{})}
		h.store = held
		checked := make(chan error, 1)
		go func() { checked <- r.Check(binding) }()
		<-held.started
		cause := errors.New("retiring original registry")
		r.Stop(cause)
		refused := h.Check()
		closed := make(chan error, 1)
		go func() { closed <- r.Close() }()
		synctest.Wait()
		if len(closed) != 0 || held.checks != 1 {
			t.Error("Close passed the active check")
		}
		close(held.resume)
		checkErr := <-checked
		synctest.Wait()
		if len(closed) != 0 || held.checks != 1 {
			t.Error("Close passed the receiving borrower")
		}
		r.users.Done()
		closeErr := <-closed
		if !errors.Is(refused, cause) || !errors.Is(checkErr, cause) || closeErr != nil || h.Failure() != nil || held.checks != 2 {
			t.Fatal("expected immediate denial, joined check and final custody observation", refused, checkErr, closeErr, held.checks)
		}
	})
}
