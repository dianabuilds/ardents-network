//go:build linux || darwin

package attempts

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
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
