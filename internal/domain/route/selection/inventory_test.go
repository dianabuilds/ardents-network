package selection

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSelectionInventoryBoundary(t *testing.T) {
	for _, kind := range []string{"entry", "interior"} {
		for _, count := range []int{10, 11} {
			t.Run(fmt.Sprintf("%s/%d", kind, count), func(t *testing.T) {
				root := ownedRootFixture(t)
				marker := closedSetMarker
				if kind == "interior" {
					marker = interiorMarker
				}
				content := "ardents-entry-set-v1\n"
				if kind == "interior" {
					content = "ardents-interior-set-v1\n"
				}
				if err := os.WriteFile(filepath.Join(root, marker), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
				for i := 1; i < count; i++ {
					if err := os.WriteFile(filepath.Join(root, fmt.Sprintf(".stage-%02d", i)), nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
				entries, err := readSelectionInventory(root, 11)
				if err != nil || len(entries) != count {
					t.Fatalf("inventory %d: %v", len(entries), err)
				}
				if kind == "entry" {
					err = inspectClosedSetRoot(root)
				} else {
					err = inspectInteriorRoot(root)
				}
				if count == 10 && err != nil {
					t.Fatal(err)
				}
				if count == 11 && (err == nil || (err.Error() != "closed Entry root bound exceeded" && err.Error() != "interior root bound exceeded")) {
					t.Fatalf("refusal: %v", err)
				}
			})
		}
	}
}

func TestSelectionOversizedOpeningRefusesBeforeLease(t *testing.T) {
	for _, kind := range []string{"entry", "interior"} {
		t.Run(kind, func(t *testing.T) {
			config, _ := closedEntryFixture(t)
			for i := 0; i < 11; i++ {
				if err := os.WriteFile(filepath.Join(config.Root, fmt.Sprintf(".stage-%02d", i)), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			if kind == "entry" {
				called := false
				_, err = openClosedSetsWithLease(t.Context(), config, func(string) (rootLease, error) { called = true; return rootLease{}, nil })
				if called {
					t.Fatal("acquired lease")
				}
			} else {
				_, err = openInteriorStoreMode(t.Context(), config.Root, config.NetworkID, 1, closedSetEither)
			}
			if err == nil {
				t.Fatal("oversized root accepted")
			}
			if _, statErr := os.Lstat(filepath.Join(config.Root, rootLockName)); !os.IsNotExist(statErr) {
				t.Fatalf("lease created: %v", statErr)
			}
		})
	}
}

func TestSelectionFreshClaimRefusesExtraEntryAndReleasesLease(t *testing.T) {
	config, _ := closedEntryFixture(t)
	_, err := openClosedSetsWithLease(t.Context(), config, func(root string) (rootLease, error) {
		lease, err := acquireRootLease(root)
		if err != nil {
			return lease, err
		}
		if err := os.WriteFile(filepath.Join(root, "unexpected"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		return lease, nil
	})
	if err == nil || err.Error() != "closed Entry root changed before claim" {
		t.Fatalf("refusal: %v", err)
	}
	lease, err := acquireRootLease(config.Root)
	if err != nil {
		t.Fatalf("lease not released: %v", err)
	}
	if err := lease.release(); err != nil {
		t.Fatal(err)
	}
}

func TestSelectionInventoryRejectsNonDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, want := os.ReadDir(path)
	_, got := readSelectionInventory(path, 11)
	if want == nil || got == nil || got.Error() != want.Error() {
		t.Fatalf("got %v; ReadDir: %v", got, want)
	}
}
