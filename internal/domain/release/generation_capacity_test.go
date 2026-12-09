package release

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/theupdateframework/go-tuf/v2/metadata"
)

func fillReleaseHistory(t *testing.T) (*signedHistory, Inputs, *Verifier, string, []byte) {
	t.Helper()
	history := freshSignedHistory(t)
	baseline := freezeInputs(history.input)
	root := filepath.Join(t.TempDir(), "history")
	verifier, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = verifier.Close() })
	var first []byte
	for version := int64(1); version <= 63; version++ {
		history.input = freezeInputs(baseline)
		history.resignOnline(t, history.keys, version)
		decision := verifier.Evaluate(t.Context(), history.input)
		if _, ok := decision.Authorization(); !ok || decision.Outcome != OutcomeReleaseAccepted {
			t.Fatalf("release %d: %s %v", version, decision.Outcome, decision.Err())
		}
		if version == 1 {
			first, err = os.ReadFile(filepath.Join(root, "current"))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	return &history, baseline, verifier, root, first
}

func TestReleaseHistoryFullRootAdvanceRequiresVerifiedRoot(t *testing.T) {
	for _, valid := range []bool{false, true} {
		t.Run(map[bool]string{false: "unverified", true: "verified"}[valid], func(t *testing.T) {
			history, baseline, verifier, root, _ := fillReleaseHistory(t)
			history.input = freezeInputs(baseline)
			history.resignOnline(t, history.keys, 64)
			next, err := metadata.Root().FromBytes(history.input.RootBytes)
			if err != nil {
				t.Fatal(err)
			}
			next.Signed.Version = 2
			next.Signatures = nil
			count := 2
			if valid {
				count = 3
			}
			historySign(t, next, history.keys[:count])
			history.input.Files[metadataBaseURL+"2.root.json"] = historyBytes(t, next)
			decision := verifier.Evaluate(t.Context(), history.input)
			_, authorized := decision.Authorization()
			if authorized != valid {
				t.Fatalf("authorized=%v: %s %v", authorized, decision.Outcome, decision.Err())
			}
			floors, err := verifier.CurrentFloors(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			want := int64(1)
			if valid {
				want = 2
			}
			if floors.RootVersion != want {
				t.Fatalf("Root floor %d, want %d", floors.RootVersion, want)
			}
			entries, err := os.ReadDir(filepath.Join(root, "generations"))
			if err != nil || len(entries) != 64 {
				t.Fatalf("generation count %d: %v", len(entries), err)
			}
		})
	}
}

func TestReleaseHistoryReclaimsAfterRetainedReopen(t *testing.T) {
	history, baseline, verifier, root, _ := fillReleaseHistory(t)
	if err := verifier.Close(); err != nil {
		t.Fatal(err)
	}
	verifier, err := OpenRetained(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = verifier.Close() })
	var last FloorSet
	for version := int64(64); version <= 70; version++ {
		history.input = freezeInputs(baseline)
		history.resignOnline(t, history.keys, version)
		decision := verifier.Evaluate(t.Context(), history.input)
		if _, ok := decision.Authorization(); !ok || decision.Outcome != OutcomeReleaseAccepted {
			t.Fatalf("release %d: %s %v", version, decision.Outcome, decision.Err())
		}
		last = decision.Floors
		entries, err := os.ReadDir(filepath.Join(root, "generations"))
		if err != nil || len(entries) != 64 {
			t.Fatalf("generation bound: %d %v", len(entries), err)
		}
	}
	if err := verifier.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenRetained(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	decision := reopened.Evaluate(t.Context(), history.input)
	if _, ok := decision.Authorization(); !ok || decision.Outcome != OutcomeNoUpdate || !floorSetEqual(last, decision.Floors) {
		t.Fatalf("reopen: %s %v", decision.Outcome, decision.Err())
	}
}

func TestReleaseHistoryCapacityRefusesUnprovenCandidates(t *testing.T) {
	history, baseline, verifier, root, first := fillReleaseHistory(t)
	// Model an interrupted unpublished future: every complete non-current entry
	// is newer. Keep the inventory full with valid writer residue.
	genRoot := filepath.Join(root, "generations")
	entries, err := os.ReadDir(genRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		f, err := verifier.store.readFloorGeneration(root, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if !f.Complete() {
			if err = os.RemoveAll(filepath.Join(genRoot, e.Name())); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err = os.Mkdir(filepath.Join(genRoot, ".stage-1"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "current"), first, 0600); err != nil {
		t.Fatal(err)
	}
	history.input = freezeInputs(baseline)
	history.resignOnline(t, history.keys, 64)
	refused := verifier.Evaluate(t.Context(), history.input)
	if _, ok := refused.Authorization(); ok || !errors.Is(refused.Err(), ErrHistoryCapacity) {
		t.Fatalf("capacity: %s %v", refused.Outcome, refused.Err())
	}
	observed, err := os.ReadFile(filepath.Join(root, "current"))
	if err != nil || !bytes.Equal(observed, first) {
		t.Fatalf("pointer changed: %v", err)
	}
	history.input = freezeInputs(baseline)
	history.resignOnline(t, history.keys, 1)
	exact := verifier.Evaluate(t.Context(), history.input)
	if _, ok := exact.Authorization(); !ok || exact.Outcome != OutcomeNoUpdate {
		t.Fatalf("exact: %s %v", exact.Outcome, exact.Err())
	}
	if err = verifier.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenRetained(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	exact = reopened.Evaluate(t.Context(), history.input)
	if _, ok := exact.Authorization(); !ok || exact.Outcome != OutcomeNoUpdate {
		t.Fatalf("reopen: %s %v", exact.Outcome, exact.Err())
	}
}

func TestReleaseHistoryReclaimFlushFailureRetiresOwner(t *testing.T) {
	history, baseline, verifier, root, _ := fillReleaseHistory(t)
	failure := errors.New("reclaim flush failed")
	original := verifier.store.flush
	count := 0
	verifier.store.flush = func(path string) error {
		if path == filepath.Join(root, "generations") {
			count++
			if count == 2 {
				return failure
			}
		}
		return original(path)
	}
	history.input = freezeInputs(baseline)
	history.resignOnline(t, history.keys, 64)
	refused := verifier.Evaluate(t.Context(), history.input)
	if _, ok := refused.Authorization(); ok || !errors.Is(refused.Err(), failure) {
		t.Fatalf("cleanup failure: %s %v", refused.Outcome, refused.Err())
	}
	if _, err := verifier.CurrentFloors(t.Context()); !errors.Is(err, failure) {
		t.Fatalf("owner retained authority: %v", err)
	}
	if err := verifier.Close(); !errors.Is(err, failure) {
		t.Fatalf("close: %v", err)
	}
	reopened, err := OpenRetained(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	accepted := reopened.Evaluate(t.Context(), history.input)
	if _, ok := accepted.Authorization(); !ok {
		t.Fatalf("recovery: %s %v", accepted.Outcome, accepted.Err())
	}
}

func TestSupersededFloorsAndArchiveMustAgree(t *testing.T) {
	digest := bytes.Repeat([]byte{1}, 32)
	current := FloorSet{RootVersion: 2, RootDigest: digest, TimestampVersion: 2, TimestampDigest: digest, SnapshotVersion: 2, SnapshotDigest: digest, TargetsVersion: 2, TargetsDigest: digest}
	roles := []struct {
		name   string
		change func(*FloorSet)
	}{
		{"root", func(f *FloorSet) { f.RootVersion = 3 }},
		{"timestamp", func(f *FloorSet) { f.TimestampVersion = 3 }},
		{"snapshot", func(f *FloorSet) { f.SnapshotVersion = 3 }},
		{"targets", func(f *FloorSet) { f.TargetsVersion = 3 }},
	}
	for _, role := range roles {
		t.Run(role.name+" newer", func(t *testing.T) {
			candidate := current
			role.change(&candidate)
			if supersededFloors(candidate, current) {
				t.Fatal("newer floor reclaimed")
			}
		})
	}
	conflicts := []struct {
		name   string
		change func(*FloorSet)
	}{
		{"root", func(f *FloorSet) { f.RootDigest = bytes.Repeat([]byte{2}, 32); f.TargetsVersion = 1 }},
		{"timestamp", func(f *FloorSet) { f.TimestampDigest = bytes.Repeat([]byte{2}, 32); f.TargetsVersion = 1 }},
		{"snapshot", func(f *FloorSet) { f.SnapshotDigest = bytes.Repeat([]byte{2}, 32); f.TargetsVersion = 1 }},
		{"targets", func(f *FloorSet) { f.TargetsDigest = bytes.Repeat([]byte{2}, 32); f.SnapshotVersion = 1 }},
	}
	for _, role := range conflicts {
		t.Run(role.name+" conflict", func(t *testing.T) {
			candidate := current
			role.change(&candidate)
			if supersededFloors(candidate, current) {
				t.Fatal("equal-version conflict reclaimed")
			}
		})
	}
	old := current
	old.TargetsVersion = 1
	if !supersededFloors(old, current) || supersededFloors(current, current) {
		t.Fatal("strict supersession incorrect")
	}
	archive := []rootArchiveEntry{{version: 1, bytes: []byte("one")}, {version: 2, bytes: []byte("two")}}
	if !archiveContained(archive[:1], archive) || archiveContained([]rootArchiveEntry{{version: 1, bytes: []byte("other")}}, archive) || archiveContained([]rootArchiveEntry{{version: 3, bytes: []byte("three")}}, archive) {
		t.Fatal("archive containment incorrect")
	}
}

func TestReleaseHistoryPublicationFailureAfterReclaim(t *testing.T) {
	history, baseline, verifier, root, _ := fillReleaseHistory(t)
	failure := errors.New("pointer flush failed")
	original := verifier.store.flush
	count := 0
	verifier.store.flush = func(path string) error {
		if path == root {
			count++
			if count == 2 {
				return failure
			}
		}
		return original(path)
	}
	history.input = freezeInputs(baseline)
	history.resignOnline(t, history.keys, 64)
	decision := verifier.Evaluate(t.Context(), history.input)
	if _, ok := decision.Authorization(); ok || !errors.Is(decision.Err(), failure) {
		t.Fatalf("publication failure: %s %v", decision.Outcome, decision.Err())
	}
	if _, err := verifier.CurrentFloors(t.Context()); !errors.Is(err, failure) {
		t.Fatalf("uncertain owner remained usable: %v", err)
	}
	if err := verifier.Close(); !errors.Is(err, failure) {
		t.Fatalf("close: %v", err)
	}
	reopened, err := OpenRetained(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	decision = reopened.Evaluate(t.Context(), history.input)
	if _, ok := decision.Authorization(); !ok || decision.Outcome != OutcomeNoUpdate {
		t.Fatalf("durable reopened pointer: %s %v", decision.Outcome, decision.Err())
	}
}
