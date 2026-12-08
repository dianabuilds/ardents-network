package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// This subprocess terminates without Close or deferred cleanup at actual
// publication boundaries. It tests process interruption, not power loss.
func TestHistoryProcessInterruption(t *testing.T) {
	if phase := os.Getenv("ARDENTS_RELEASE_CRASH_TEST_PHASE"); phase != "" {
		root := os.Getenv("ARDENTS_RELEASE_CRASH_TEST_ROOT")
		h := freshSignedHistory(t)
		v, err := Open(root)
		if err != nil {
			t.Fatal(err)
		}
		if d := v.Evaluate(context.Background(), h.input); d.Outcome != OutcomeReleaseAccepted {
			t.Fatal(d.Err())
		}
		h.resignOnline(t, h.keys, 2)
		v.store.flush = func(path string) error {
			match := phase == "stage" && strings.HasPrefix(filepath.Base(path), ".stage-") || phase == "generation" && path == filepath.Join(root, "generations") || (phase == "pointer" || phase == "flushed") && path == root
			if match && phase != "flushed" {
				os.Exit(77)
			}
			err := syncDirectory(path)
			if err == nil && match {
				os.Exit(77)
			}
			return err
		}
		_ = v.Evaluate(context.Background(), h.input)
		t.Fatal("publication interruption point was not reached")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"stage", "generation", "pointer", "flushed"} {
		t.Run(phase, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "history")
			cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestHistoryProcessInterruption$", "-test.count=1")
			cmd.Env = append(os.Environ(), "ARDENTS_RELEASE_CRASH_TEST_PHASE="+phase, "ARDENTS_RELEASE_CRASH_TEST_ROOT="+root)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 77 {
				t.Fatalf("crash boundary not established: %v %s", err, output)
			}
			v, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := v.Close(); err != nil {
					t.Error(err)
				}
			})
			f, err := v.CurrentFloors(context.Background())
			want := int64(1)
			if phase == "pointer" || phase == "flushed" {
				want = 2
			}
			if err != nil || f.RootVersion != 1 || f.TimestampVersion != want || f.SnapshotVersion != want || f.TargetsVersion != want {
				t.Fatalf("interruption changed or split retained floors: %+v %v", f, err)
			}
		})
	}
}

func TestRecoverExactWriterResidueRetainsCommittedHistory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	v, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if d := v.Evaluate(context.Background(), publicVector(t)); d.Outcome != OutcomeReleaseAccepted {
		t.Fatal(d.Err())
	}
	f, err := v.CurrentFloors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err = v.Close(); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(root, "generations", ".stage-12345")
	if err = createHistoryDirectory(stage); err != nil {
		t.Fatal(err)
	}
	if err = writeHistoryFixture(filepath.Join(stage, "state.bin"), []byte("role=root version=1 digest=abc")); err != nil {
		t.Fatal(err)
	}
	pointer := filepath.Join(root, ".current-67890")
	if err = writeHistoryFixture(pointer, []byte("012345abcdef")); err != nil {
		t.Fatal(err)
	}
	v, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = v.Close() })
	retained, err := v.CurrentFloors(context.Background())
	if err != nil || !floorSetEqual(f, retained) {
		t.Fatal("writer residue changed committed history")
	}
	for _, p := range []string{stage, pointer} {
		if _, err = os.Lstat(p); !os.IsNotExist(err) {
			t.Fatal("exact own residue not recovered")
		}
	}
}
func TestMalformedResidueRefusesWithoutDeletingOtherResidue(t *testing.T) {
	root := filepath.Join(t.TempDir(), "history")
	v, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if d := v.Evaluate(context.Background(), publicVector(t)); d.Outcome != OutcomeReleaseAccepted {
		t.Fatal(d.Err())
	}
	if err = v.Close(); err != nil {
		t.Fatal(err)
	}
	valid := filepath.Join(root, ".current-1")
	bad := filepath.Join(root, ".current-2")
	if err = writeHistoryFixture(valid, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err = writeHistoryFixture(bad, []byte("foreign-pointer")); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(root); err == nil {
		_ = reopened.Close()
		t.Fatal("foreign residue accepted")
	}
	for _, path := range []string{valid, bad} {
		if _, err = os.Lstat(path); err != nil {
			t.Fatal("refusal deleted residue")
		}
	}
}
func TestInterruptedFloorGrammarPrefixes(t *testing.T) {
	payload := []byte("role=root version=1 digest=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n")
	for i := 0; i <= len(payload); i++ {
		if !floorPayloadPrefix(payload[:i]) {
			t.Fatalf("writer prefix refused at%d", i)
		}
	}
	for _, bad := range []string{"role=root version=0", "role=root version=01", "role=root version=1 digest=g", "role=root version=1 strange", "role=targets version=1"} {
		if floorPayloadPrefix([]byte(bad)) {
			t.Fatalf("malformed prefix accepted: %s", bad)
		}
	}
}

func interruptedHistoryFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, name := range []string{floorStoreLockName, floorStoreMarkerName, "current"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(raw)
	}
	if _, err := os.Lstat(filepath.Join(root, "generations")); err == nil {
		entries, err := os.ReadDir(filepath.Join(root, "generations"))
		if err != nil {
			t.Fatal(err)
		}
		files["generations"] = fmt.Sprintf("%d entries", len(entries))
	}
	return files
}

// A first initialization interrupted between creating one of its first files
// and finishing it leaves a history that every opening refuses and none
// completes: an empty or partial lease, an empty or partial marker, or a
// marker without its generations directory. The partial bytes stay as they
// are, a root that already holds floors keeps them, and the first
// initialization starts over on a new vacant history directory. The
// neighbouring states of the same initialization open as before.
func TestInterruptedFirstInitializationRefusesWithoutCompletion(t *testing.T) {
	fresh := func(t *testing.T) string {
		t.Helper()
		root := filepath.Join(t.TempDir(), "history")
		v, err := Open(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := v.Close(); err != nil {
			t.Fatal(err)
		}
		return root
	}
	for _, torn := range []struct {
		name   string
		damage func(t *testing.T, root string)
		cause  string
	}{
		{"empty-lease", func(t *testing.T, root string) {
			if err := os.WriteFile(filepath.Join(root, floorStoreLockName), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}, "invalid history lease"},
		{"partial-lease", func(t *testing.T, root string) {
			if err := os.WriteFile(filepath.Join(root, floorStoreLockName), []byte(floorStoreLeaseContents[:9]), 0600); err != nil {
				t.Fatal(err)
			}
		}, "invalid history lease"},
		{"empty-marker", func(t *testing.T, root string) {
			if err := os.WriteFile(filepath.Join(root, floorStoreMarkerName), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}, "invalid history marker"},
		{"partial-marker", func(t *testing.T, root string) {
			if err := os.WriteFile(filepath.Join(root, floorStoreMarkerName), []byte(floorStoreMarker[:8]), 0600); err != nil {
				t.Fatal(err)
			}
		}, "invalid history marker"},
		{"missing-generations", func(t *testing.T, root string) {
			if err := os.Remove(filepath.Join(root, "generations")); err != nil {
				t.Fatal(err)
			}
		}, ""},
	} {
		t.Run(torn.name, func(t *testing.T) {
			for _, withFloors := range []bool{false, true} {
				if withFloors && torn.name == "missing-generations" {
					continue // generations hold the floors; this state has none
				}
				root := fresh(t)
				v, err := Open(root)
				if err != nil {
					t.Fatal(err)
				}
				if withFloors {
					if accepted := v.Evaluate(context.Background(), publicVector(t)); accepted.Outcome != outcomeReleaseAccepted {
						t.Fatalf("acceptance before the interruption: %s %v", accepted.Outcome, accepted.Err())
					}
				}
				if err := v.Close(); err != nil {
					t.Fatal(err)
				}
				torn.damage(t, root)
				before := interruptedHistoryFiles(t, root)
				for range 2 {
					if opened, err := Open(root); err == nil || torn.cause != "" && !strings.Contains(err.Error(), torn.cause) {
						_ = opened.Close()
						t.Fatalf("first opening of a history with floors=%v: %v", withFloors, err)
					}
				}
				if opened, err := OpenRetained(root); err == nil {
					_ = opened.Close()
					t.Fatalf("retained opening of a history with floors=%v accepted an interrupted first file", withFloors)
				}
				if after := interruptedHistoryFiles(t, root); !reflect.DeepEqual(before, after) {
					t.Fatalf("refused history with floors=%v changed: %v -> %v", withFloors, before, after)
				}
			}
		})
	}
	// Controls: the neighbouring states of the same initialization open.
	if v, err := Open(filepath.Join(t.TempDir(), "history")); err != nil {
		t.Fatalf("vacant history refused: %v", err)
	} else if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	if v, err := Open(fresh(t)); err != nil {
		t.Fatalf("history above an empty generations directory refused: %v", err)
	} else if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	leaseAlone := fresh(t)
	for _, name := range []string{floorStoreMarkerName, "generations"} {
		if err := os.Remove(filepath.Join(leaseAlone, name)); err != nil {
			t.Fatal(err)
		}
	}
	if v, err := Open(leaseAlone); err != nil {
		t.Fatalf("history with its lease alone refused: %v", err)
	} else if err := v.Close(); err != nil {
		t.Fatal(err)
	}
}
