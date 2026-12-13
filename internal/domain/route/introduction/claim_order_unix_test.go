//go:build linux || darwin

package introduction

import (
	"bytes"
	"crypto/sha256"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestClaimSnapshotOrder(t *testing.T) {
	h, _, root, binding := newHistoryFixture(t)
	now := time.Unix(1800000000, 750000000).UTC()
	slots := [][32]byte{{1}, {2}, {3}, {4}, {5}}
	slices.SortFunc(slots, func(a, b [32]byte) int {
		x, y := sha256.Sum256(a[:]), sha256.Sum256(b[:])
		return bytes.Compare(x[:], y[:])
	})
	want := make(map[[32]byte]time.Time)
	claim := func(i int, seconds int) {
		t.Helper()
		expiry := now.Truncate(time.Second).Add(time.Duration(seconds) * time.Second)
		if err := h.Claim(slots[i], expiry, now); err != nil {
			t.Fatal(err)
		}
		maps.DeleteFunc(want, func(_ [32]byte, end time.Time) bool { return !end.After(now) })
		want[sha256.Sum256(slots[i][:])] = expiry
		floor := now.Truncate(time.Second)
		expected := h.encodeSorted(want, floor)
		data, err := os.ReadFile(filepath.Join(root, slotHistoryName))
		if err != nil || !bytes.Equal(data, expected) || cap(h.raw) != len(expected) || !bytes.Equal(h.raw, expected) || h.floor != floor || !maps.Equal(h.entries, want) {
			t.Fatalf("claim %d differs from full ordering: %v", i, err)
		}
	}
	claim(2, 10)
	claim(0, 60)
	claim(4, 60)
	claim(1, 10)
	claim(3, 10)
	prior := bytes.Clone(h.raw)
	now = now.Add(time.Second)
	if err := h.Claim(slots[2], now.Truncate(time.Second).Add(time.Minute), now); err == nil || h.Failure() != nil || !bytes.Equal(h.raw, prior) || !maps.Equal(h.entries, want) || h.Check() != nil {
		t.Fatal("live replay changed history", err)
	}
	now = now.Truncate(time.Second).Add(9 * time.Second)
	claim(2, 30)
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenHistory(root, binding)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if !maps.Equal(reopened.entries, want) || reopened.floor != now || !bytes.Equal(reopened.raw, h.raw) {
		t.Fatal("reopen changed accepted claim")
	}
}

func TestClaimVerifiesSourceBeforeInsertion(t *testing.T) {
	h, _ := snapshotFixture(t, 128)
	h.raw = h.raw[:len(h.raw)-1]
	first := h.Claim([32]byte{1}, h.floor.Add(time.Minute), h.floor)
	if first == nil || first != h.Failure() || h.Check() != first || len(h.entries) != 128 {
		t.Fatal("claim used truncated source", first)
	}
}

func TestClaimAtHistoryLimit(t *testing.T) {
	h, _ := snapshotFixture(t, 1023)
	now := h.floor
	if err := h.Claim([32]byte{1}, now.Add(2*time.Minute), now); err != nil {
		t.Fatal(err)
	}
	prior := bytes.Clone(h.raw)
	if len(prior) != 120+1024*40 || !bytes.Equal(prior, h.encodeSorted(h.entries, now)) {
		t.Fatal("last slot differs")
	}
	if err := h.Claim([32]byte{2}, now.Add(2*time.Minute), now); err == nil || !bytes.Equal(h.raw, prior) || h.Check() != nil {
		t.Fatal("full history changed", err)
	}
	now = now.Add(time.Minute)
	if err := h.Claim([32]byte{2}, now.Add(time.Minute), now); err != nil || len(h.entries) != 2 || !bytes.Equal(h.raw, h.encodeSorted(h.entries, now)) {
		t.Fatal("mass expiry differs", err)
	}
}

// Use fixed iteration counts for this native benchmark. Each operation starts
// with its own independently committed history outside the timed interval.
func BenchmarkRegistryClaim(b *testing.B) {
	for _, count := range []int{1, 128, 1023} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				h, _ := snapshotFixture(b, count)
				registry, err := NewRegistry(h)
				if err != nil {
					b.Fatal(err)
				}
				now := h.floor
				request := Request{Nonce: [32]byte{1}, Slot: [32]byte{2}, Revision: 1, Expiry: now.Add(time.Minute)}
				b.StartTimer()
				capacity, err := registry.Reserve(now)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := registry.Register(capacity, request, [32]byte{3}, 1048576, request.Expiry, 617, now); err != nil {
					b.Fatal(err)
				}
				b.StopTimer()
				capacity.Release()
				if err := registry.Close(); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}
		})
	}
}
