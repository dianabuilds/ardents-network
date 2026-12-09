package durable

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// interruptedStagingLeftovers names every staging entry this package's
// transactions create before their rename and can leave behind when the
// process dies in between.
var interruptedStagingLeftovers = []struct {
	name  string
	plant func(root string) (string, error)
}{
	{"epoch-generation-staging", func(root string) (string, error) {
		path := filepath.Join(root, "generations", ".stage-123456")
		if err := os.MkdirAll(filepath.Join(path, "inputs"), 0o700); err != nil {
			return path, err
		}
		if err := os.WriteFile(filepath.Join(path, "epoch.bin"), []byte("partial"), 0o600); err != nil {
			return path, err
		}
		return path, os.WriteFile(filepath.Join(path, "inputs", "0000.bin"), []byte("partial"), 0o600)
	}},
	{"empty-epoch-generation-staging", func(root string) (string, error) {
		path := filepath.Join(root, "generations", ".stage-123456")
		return path, os.Mkdir(path, 0o700)
	}},
	{"control-generation-staging", func(root string) (string, error) {
		path := filepath.Join(root, "distribution", "generations", ".stage-123456")
		if err := os.Mkdir(path, 0o700); err != nil {
			return path, err
		}
		return path, os.WriteFile(filepath.Join(path, "state.bin"), []byte("partial"), 0o600)
	}},
	{"current-pointer-staging", func(root string) (string, error) {
		path := filepath.Join(root, ".current-123456")
		return path, os.WriteFile(path, []byte("x\n"), 0o600)
	}},
	{"durability-probe-staging", func(root string) (string, error) {
		path := filepath.Join(root, ".current-durability-123456")
		return path, os.WriteFile(path, []byte("probe"), 0o600)
	}},
	{"control-pointer-staging", func(root string) (string, error) {
		path := filepath.Join(root, "distribution", ".current-123456")
		return path, os.WriteFile(path, []byte("x\n"), 0o600)
	}},
	{"closed-profile-staging", func(root string) (string, error) {
		path := filepath.Join(root, ".closed-profile-123456")
		return path, os.WriteFile(path, []byte("partial"), 0o600)
	}},
}

// retainedTestHistory builds the history a retained root carries: a current
// Epoch generation with its closed profile and two control generations.
func retainedTestHistory(t *testing.T) (path, controlName string, control []byte, generation Generation) {
	t.Helper()
	path = t.TempDir()
	root, err := Open(path, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	control = []byte("retained control state")
	controlName = fmt.Sprintf("%x", sha256.Sum256(control))
	for _, entry := range []struct {
		name string
		raw  []byte
	}{
		{strings.Repeat("a", 64), []byte("superseded control state")},
		{controlName, control},
	} {
		if err := root.CommitControl(entry.name, entry.raw); err != nil {
			t.Fatal(err)
		}
	}
	digest := sha256.Sum256([]byte("retained generation"))
	generation = Generation{Name: hex.EncodeToString(digest[:]), Epoch: []byte("retained epoch"), Inputs: [][]byte{[]byte("retained input")}, Activate: true}
	if err := root.CommitState(generation); err != nil {
		t.Fatal(err)
	}
	profile := []byte("retained signed closed profile")
	if err := root.CommitClosedProfile(ClosedProfileState{Generation: digest, Epoch: 7, Accepted: sha256.Sum256(profile)}, profile); err != nil {
		t.Fatal(err)
	}
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
	return path, controlName, control, generation
}

// retainedTree is the inventory of a root between openings: every entry except
// the lease file an open root holds, and the bytes of every file.
type retainedTree struct {
	entries map[string]bool
	files   map[string][]byte
}

func retainedTreeOf(t *testing.T, root string) retainedTree {
	t.Helper()
	tree := retainedTree{entries: map[string]bool{}, files: map[string][]byte{}}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if relative == rootLockName {
			return nil
		}
		tree.entries[filepath.ToSlash(relative)] = entry.IsDir()
		if entry.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		tree.files[filepath.ToSlash(relative)] = raw
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// retainedTreeUnchanged reports every entry and byte the earlier tree held.
func retainedTreeUnchanged(t *testing.T, root string, before retainedTree) {
	t.Helper()
	after := retainedTreeOf(t, root)
	for name, directory := range before.entries {
		if isDirectory, ok := after.entries[name]; !ok || isDirectory != directory {
			t.Fatalf("retained opening changed entry %q: present=%v directory=%v", name, ok, isDirectory)
		}
	}
	if len(after.entries) != len(before.entries) || !reflect.DeepEqual(before.files, after.files) {
		t.Fatal("retained opening changed committed history")
	}
}

func TestRetainedOpenRemovesInterruptedStagingWithoutTouchingHistory(t *testing.T) {
	for _, leftover := range interruptedStagingLeftovers {
		t.Run(leftover.name, func(t *testing.T) {
			path, controlName, control, generation := retainedTestHistory(t)
			before := retainedTreeOf(t, path)
			left, err := leftover.plant(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range []string{"current", "distribution/current", filepath.ToSlash(filepath.Join("generations", generation.Name, "epoch.bin"))} {
				if _, ok := before.files[entry]; !ok {
					t.Fatalf("history snapshot lacks %q", entry)
				}
			}
			retained, err := OpenRetained(path, testLimits())
			if err != nil {
				t.Fatalf("retained open refused its interrupted staging: %v", err)
			}
			defer retained.Close()
			if _, err := os.Lstat(left); !os.IsNotExist(err) {
				t.Fatalf("retained open left its interrupted staging: %v", err)
			}
			retainedTreeUnchanged(t, path, before)
			current, generations, err := retained.LoadState()
			if err != nil || current != generation.Name || len(generations) != 1 {
				t.Fatalf("retained State after interrupted staging: current=%q count=%d err=%v", current, len(generations), err)
			}
			if name, raw, err := retained.LoadControl(); err != nil || name != controlName || !bytes.Equal(raw, control) {
				t.Fatalf("retained control after interrupted staging: name=%q raw=%q err=%v", name, raw, err)
			}
			digest := sha256.Sum256([]byte("successor generation"))
			successor := Generation{Name: hex.EncodeToString(digest[:]), Epoch: []byte("successor epoch"), Inputs: [][]byte{[]byte("successor input")}, Activate: true}
			if err := retained.CommitState(successor); err != nil {
				t.Fatalf("commit Epoch generation after interrupted staging: %v", err)
			}
			if err := retained.CommitControl(strings.Repeat("b", 64), []byte("successor control state")); err != nil {
				t.Fatalf("commit control generation after interrupted staging: %v", err)
			}
			profile := []byte("successor signed closed profile")
			if err := retained.CommitClosedProfile(ClosedProfileState{Generation: digest, Epoch: 8, Accepted: sha256.Sum256(profile)}, profile); err != nil {
				t.Fatalf("commit closed profile after interrupted staging: %v", err)
			}
			if err := retained.Close(); err != nil {
				t.Fatal(err)
			}
			again, err := OpenRetained(path, testLimits())
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			if current, generations, err := again.LoadState(); err != nil || current != successor.Name || len(generations) != 2 {
				t.Fatalf("history after commits through retained open: current=%q count=%d err=%v", current, len(generations), err)
			}
		})
	}
}

func TestRetainedOpenWithoutStagingKeepsEveryDirectoryEntry(t *testing.T) {
	path, _, _, generation := retainedTestHistory(t)
	before := retainedTreeOf(t, path)
	modified := map[string]time.Time{}
	for _, directory := range []string{"generations", "distribution", filepath.Join("distribution", "generations")} {
		info, err := os.Stat(filepath.Join(path, directory))
		if err != nil {
			t.Fatal(err)
		}
		modified[directory] = info.ModTime()
	}
	retained, err := OpenRetained(path, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer retained.Close()
	retainedTreeUnchanged(t, path, before)
	// Only the root directory owes its change to the writable probe.
	for directory, want := range modified {
		info, err := os.Stat(filepath.Join(path, directory))
		if err != nil || !info.ModTime().Equal(want) {
			t.Fatalf("retained open without staging changed directory %q: %v -> %v (%v)", directory, want, info.ModTime(), err)
		}
	}
	if current, _, err := retained.LoadState(); err != nil || current != generation.Name {
		t.Fatalf("untouched retained State: current=%q err=%v", current, err)
	}
}

func TestRetainedOpenRefusesUncertainStagingBeforeAnyRemoval(t *testing.T) {
	for _, uncertain := range []struct {
		name  string
		plant func(root string) error
	}{
		{"directory-with-file-staging-prefix", func(root string) error {
			if err := os.Mkdir(filepath.Join(root, ".closed-profile-not-a-file"), 0o700); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(root, ".current-interrupted"), []byte("interrupted"), 0o600)
		}},
		{"file-with-directory-staging-prefix", func(root string) error {
			if err := os.WriteFile(filepath.Join(root, "generations", ".stage-not-a-directory"), []byte("interrupted"), 0o600); err != nil {
				return err
			}
			return os.Mkdir(filepath.Join(root, "generations", ".stage-interrupted"), 0o700)
		}},
		{"staging-beyond-allowance", func(root string) error {
			if err := os.WriteFile(filepath.Join(root, ".current-interrupted"), []byte("interrupted"), 0o600); err != nil {
				return err
			}
			for index := range maximumOwnedStagingEntries + 1 {
				if err := os.Mkdir(filepath.Join(root, "generations", fmt.Sprintf(".stage-interrupted-%02d", index)), 0o700); err != nil {
					return err
				}
			}
			return nil
		}},
	} {
		t.Run(uncertain.name, func(t *testing.T) {
			path, _, _, _ := retainedTestHistory(t)
			if err := uncertain.plant(path); err != nil {
				t.Fatal(err)
			}
			before := retainedTreeOf(t, path)
			if retained, err := OpenRetained(path, testLimits()); err == nil {
				_ = retained.Close()
				t.Fatal("retained open adopted uncertain staging")
			}
			retainedTreeUnchanged(t, path, before)
		})
	}
}

func TestRetainedOpenLeavesStagingOfALiveLeaseHolder(t *testing.T) {
	path, _, _, generation := retainedTestHistory(t)
	// The holder's own commit holds root.mu until it ends, so no read of this
	// root meets the staging while the holder lives.
	holder, err := OpenRetained(path, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	live := filepath.Join(path, "generations", ".stage-live")
	if err := os.Mkdir(live, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(live, "epoch.bin"), []byte("being written"), 0o600); err != nil {
		t.Fatal(err)
	}
	if second, err := OpenRetained(path, testLimits()); err == nil {
		_ = second.Close()
		t.Fatal("retained open acquired a root whose lease holder is committing")
	}
	if raw, err := os.ReadFile(filepath.Join(live, "epoch.bin")); err != nil || string(raw) != "being written" {
		t.Fatalf("live staging of the lease holder was removed: %q, %v", raw, err)
	}
	if err := holder.Close(); err != nil {
		t.Fatal(err)
	}
	// Without its holder the same staging is interrupted, not live.
	retained, err := OpenRetained(path, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer retained.Close()
	if _, err := os.Lstat(live); !os.IsNotExist(err) {
		t.Fatalf("staging of the ended holder survived: %v", err)
	}
	if current, _, err := retained.LoadState(); err != nil || current != generation.Name {
		t.Fatalf("State after the holder ended: current=%q err=%v", current, err)
	}
}

func TestRetainedRootRequiresOriginalStructureAndSecurityJournal(t *testing.T) {
	for _, missing := range []string{rootMarkerName, rootLockName, filepath.Join("distribution", "current")} {
		t.Run(missing, func(t *testing.T) {
			path := t.TempDir()
			owner, err := Open(path, testLimits())
			if err != nil {
				t.Fatal(err)
			}
			control := []byte("independent opaque security bytes")
			name := fmt.Sprintf("%x", sha256.Sum256(control))
			if err = owner.CommitControl(name, control); err != nil {
				t.Fatal(err)
			}
			if err = owner.Close(); err != nil {
				t.Fatal(err)
			}
			if err = os.Remove(filepath.Join(path, missing)); err != nil {
				t.Fatal(err)
			}
			if root, err := OpenRetained(path, testLimits()); err == nil {
				_ = root.Close()
				t.Fatal("missing original history was initialized")
			}
			if _, err := os.Lstat(filepath.Join(path, missing)); !os.IsNotExist(err) {
				t.Fatal("retained refusal recreated missing entry", err)
			}
			actual, err := os.ReadFile(filepath.Join(path, "distribution", "generations", name, "state.bin"))
			if err != nil || !bytes.Equal(actual, control) {
				t.Fatal("refusal changed retained security bytes", err)
			}
		})
	}
}

func TestRetainedLeaseNeverCreatesMissingLock(t *testing.T) {
	root := t.TempDir()
	if lease, err := acquireRetainedRootLease(root); err == nil {
		_ = lease.release()
		t.Fatal("missing retained lock was accepted")
	}
	if _, err := os.Lstat(filepath.Join(root, rootLockName)); !os.IsNotExist(err) {
		t.Fatalf("retained lease created a missing lock: %v", err)
	}
}

func TestRetainedRootDoesNotReinitializeErasedHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	owner, err := Open(path, testLimits())
	if err != nil {
		t.Fatal(err)
	}
	control := []byte("previously accepted state")
	name := fmt.Sprintf("%x", sha256.Sum256(control))
	if err := owner.CommitControl(name, control); err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(path, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	if reopened, err := OpenRetained(path, testLimits()); err == nil {
		_ = reopened.Close()
		t.Fatal("erased retained history was accepted")
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(original, after) {
		t.Fatal("refusal changed the original directory", err)
	}
	entries, err = os.ReadDir(path)
	if err != nil || len(entries) != 0 {
		t.Fatal("refusal recreated erased history", entries, err)
	}
}
