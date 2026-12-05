//go:build linux

package release

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

func TestFloorStoreRootSubstitutionRefusesReadAndAuthorization(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	claimed := filepath.Join(parent, "claimed")
	replacement := filepath.Join(parent, "replacement")
	retained := filepath.Join(parent, "retained")

	high := newSyntheticRepository(t, syntheticOptions{rootVersion: 99})
	store, err := openFloorStore(claimed)
	if err != nil {
		t.Fatal(err)
	}
	highDigest := sha256.Sum256(high.rootBytes)
	highFloors := FloorSet{
		RootVersion: 99, RootDigest: highDigest[:],
		TimestampVersion: 99, TimestampDigest: highDigest[:],
		SnapshotVersion: 99, SnapshotDigest: highDigest[:],
		TargetsVersion: 99, TargetsDigest: highDigest[:],
	}
	if err := store.CommitFloors(highFloors, [][]byte{high.rootBytes}); err != nil {
		t.Fatal(err)
	}

	replayed := newSyntheticRepository(t, syntheticOptions{})
	older, err := openFloorStore(replacement)
	if err != nil {
		t.Fatal(err)
	}
	replayDecision := evaluateWithRepo(t, replayed, older, defaultLocalEnvironment(testRefTime))
	if replayDecision.Outcome != outcomeReleaseAccepted {
		t.Fatalf("replay fixture outcome = %s, want %s", replayDecision.Outcome, outcomeReleaseAccepted)
	}
	if err := older.Close(); err != nil {
		t.Fatal(err)
	}
	replacementPointer, err := os.ReadFile(filepath.Join(replacement, "current"))
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Rename(claimed, retained); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, claimed); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadFloors(); err == nil {
		t.Fatal("substituted state root returned floors")
	}
	decision := evaluateWithRepo(t, replayed, store, defaultLocalEnvironment(testRefTime))
	if decision.Outcome != outcomeReleaseInvalid {
		t.Fatalf("substituted-root outcome = %s, want %s", decision.Outcome, outcomeReleaseInvalid)
	}
	if _, authorized := decision.Authorization(); authorized {
		t.Fatal("substituted state root produced an authorization")
	}
	after, err := os.ReadFile(filepath.Join(claimed, "current"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, replacementPointer) {
		t.Fatal("failed evaluation wrote through the substituted state root")
	}
	if err := store.Close(); err == nil {
		t.Fatal("substituted state root closed without reporting its retired identity")
	}
}

func TestFloorStoreLeaseSubstitutionPermanentlyRetiresStore(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, err := openFloorStore(root)
	if err != nil {
		t.Fatal(err)
	}
	lease := filepath.Join(root, floorStoreLockName)
	retainedLease := filepath.Join(root, ".retained-release-lease")
	if err := os.Rename(lease, retainedLease); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lease, []byte(floorStoreLeaseContents), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckIdentity(); err == nil {
		t.Fatal("replacement lease retained store authority")
	}
	if err := os.Remove(lease); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(retainedLease, lease); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckIdentity(); err == nil {
		t.Fatal("retired store recovered authority after the original lease name returned")
	}
	if err := store.Close(); err == nil {
		t.Fatal("retired store close omitted the lease identity failure")
	}
}
