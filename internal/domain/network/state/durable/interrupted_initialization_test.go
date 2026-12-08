package durable

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A first initialization interrupted between creating the ownership marker and
// finishing its write leaves a root that every opening refuses and none
// completes: Open, OpenRetained and OpenFresh keep the partial bytes as they
// are. The neighbouring state of the same initialization, the lease alone, is
// claimed by Open, and a root that already holds history keeps it below the
// refusal. Such a root never held accepted history, so the first preparation
// starts over on a new vacant root.
func TestInterruptedFirstMarkerIsRefusedAndNeverCompleted(t *testing.T) {
	for _, torn := range []struct {
		name string
		raw  []byte
	}{{"empty", nil}, {"partial", []byte(rootMarker[:10])}} {
		t.Run(torn.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state")
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(path, rootMarkerName)
			if err := os.WriteFile(filepath.Join(path, rootLockName), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(marker, torn.raw, 0o600); err != nil {
				t.Fatal(err)
			}
			refused := func(opened *Root, err error) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), "state root ownership marker is invalid") {
					_ = opened.Close()
					t.Fatalf("interrupted first marker was adopted or misreported: %v", err)
				}
			}
			for range 2 {
				refused(Open(path, testLimits()))
			}
			if _, err := OpenRetained(path, testLimits()); err == nil {
				t.Fatal("retained opening adopted an interrupted first marker")
			}
			if _, err := OpenFresh(path, testLimits()); err == nil {
				t.Fatal("fresh opening adopted an interrupted first marker")
			}
			if raw, err := os.ReadFile(marker); err != nil || !bytes.Equal(raw, torn.raw) {
				t.Fatalf("refused marker changed: %q %v", raw, err)
			}
		})
	}
	// Control: the lease alone is the neighbouring state; Open claims it.
	leaseAlone := t.TempDir()
	if err := os.WriteFile(filepath.Join(leaseAlone, rootLockName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	claimed, err := Open(leaseAlone, testLimits())
	if err != nil {
		t.Fatalf("root with its lease alone was not claimed: %v", err)
	}
	if err := claimed.Close(); err != nil {
		t.Fatal(err)
	}
	// A root that already holds history keeps it below the same refusal.
	established := t.TempDir()
	owner, err := Open(established, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	generation := Generation{Name: strings.Repeat("c", 64), Epoch: []byte("retained epoch"), Inputs: [][]byte{[]byte("retained input")}, Activate: true}
	if err := errors.Join(owner.CommitControl(strings.Repeat("a", 64), []byte("retained control")), owner.CommitState(generation), owner.Close()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(established, rootMarkerName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(established, testLimits()); err == nil {
		_ = opened.Close()
		t.Fatal("established root with a torn marker was adopted")
	}
	if err := os.WriteFile(filepath.Join(established, rootMarkerName), []byte(rootMarker), 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(established, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if name, _, err := restored.LoadState(); err != nil || name != generation.Name {
		t.Fatalf("history lost below a torn marker: current=%q err=%v", name, err)
	}
}

// A first control commit interrupted after its generation was renamed into
// place and before its pointer was published leaves a generation no opening
// can read. The physical opening still succeeds and removes nothing, reading
// and every later commit refuse, and the orphan keeps its bytes: no pointer
// is inferred for it. The interruption one step earlier, which leaves only
// staging, is recovered by the next opening.
func TestInterruptedFirstControlCommitIsRefusedAndNeverAdopted(t *testing.T) {
	path := t.TempDir()
	root, err := Open(path, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(path, "distribution", "generations", strings.Repeat("a", 64))
	if err := os.Mkdir(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphan, "state.bin"), []byte("first-control-state"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		physical, err := Open(path, testLimits())
		if err != nil {
			t.Fatalf("physical opening changed below an orphan control generation: %v", err)
		}
		if _, _, err := physical.LoadControl(); err == nil || !strings.Contains(err.Error(), "control journal lacks its current pointer") {
			t.Fatalf("orphan control generation was read as current: %v", err)
		}
		if err := physical.CommitControl(strings.Repeat("b", 64), []byte("later-control-state")); err == nil {
			t.Fatal("a later commit adopted a root whose first control generation has no pointer")
		}
		if err := physical.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := OpenRetained(path, testLimits()); err == nil {
		t.Fatal("retained opening adopted a root without its control pointer")
	}
	if raw, err := os.ReadFile(filepath.Join(orphan, "state.bin")); err != nil || string(raw) != "first-control-state" {
		t.Fatalf("refused orphan control generation changed: %q %v", raw, err)
	}
	if _, err := os.Lstat(filepath.Join(path, "distribution", "current")); !os.IsNotExist(err) {
		t.Fatalf("a pointer was inferred for the orphan: %v", err)
	}
	// Control: the interruption one step earlier leaves only staging.
	earlier := t.TempDir()
	first, err := Open(earlier, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(earlier, "distribution", "generations", ".stage-123456"), 0o700); err != nil {
		t.Fatal(err)
	}
	recovered, err := Open(earlier, testLimits())
	if err != nil {
		t.Fatalf("interruption before the rename was not recovered: %v", err)
	}
	defer recovered.Close()
	if name, _, err := recovered.LoadControl(); err != nil || name != "" {
		t.Fatalf("recovered control journal: %q %v", name, err)
	}
}
