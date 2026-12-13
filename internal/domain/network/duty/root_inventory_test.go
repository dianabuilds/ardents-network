package duty

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRootInventoryBoundAndOrder(t *testing.T) {
	root := ownedRootFixture(t)
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(rootMarkerName, rootMarker)
	write("z", "")
	write("a", "")
	for _, check := range []func(string, bool) error{verifyRootCandidate, verifyRootClaim} {
		if err := check(root, false); err == nil || err.Error() != `unknown local role entry "a"` {
			t.Fatalf("first refusal = %v", err)
		}
	}
	for i := 0; i < 7; i++ {
		write(fmt.Sprintf("state-%d", i), "")
	}
	for _, check := range []func(string, bool) error{verifyRootCandidate, verifyRootClaim} {
		if err := check(root, false); err == nil || err.Error() != "local role root exceeds its entry bound" {
			t.Fatalf("overflow = %v", err)
		}
	}
}

// Count only the candidate check. Populate the same root incrementally so
// that setup and cleanup of the large directory stay outside the sample.
func BenchmarkRootInventory(b *testing.B) {
	root := b.TempDir()
	write := func(name, value string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); err != nil {
			b.Fatal(err)
		}
	}
	for _, count := range []int{0, 9, 10, 20009} {
		if count == 9 {
			write(rootMarkerName, rootMarker)
			write(rootLockName, "")
			write("current", "")
			write("watermark", "")
			for i := 0; i < 5; i++ {
				write(fmt.Sprintf("state-%d", i), "")
			}
		}
		if count == 10 {
			write("extra", "")
		}
		if count == 20009 {
			for i := 1; i < 20000; i++ {
				write(fmt.Sprintf("extra-%d", i), "")
			}
		}
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				err := verifyRootCandidate(root, true)
				if (err != nil) != (count > 9) {
					b.Fatalf("entries %d: %v", count, err)
				}
			}
		})
	}
}
