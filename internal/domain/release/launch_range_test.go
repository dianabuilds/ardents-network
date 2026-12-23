package release

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestLaunchRangeUsesPrivateDecisionAcrossReopen(t *testing.T) {
	h := freshSignedHistory(t)
	ref := h.input.Local.RefTime
	root := filepath.Join(t.TempDir(), "history")
	var previous FloorSet
	for _, retained := range []bool{false, true} {
		open, want := Open, OutcomeReleaseAccepted
		if retained {
			open, want = OpenRetained, OutcomeNoUpdate
		}
		v, err := open(root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := v.Close(); err != nil {
				t.Error(err)
			}
		})
		d := v.Evaluate(t.Context(), h.input)
		proof, ok := d.Authorization()
		if !ok || d.Outcome != want || !d.Floors.Complete() {
			t.Fatalf("evaluation %v %v", d.Outcome, d.Err())
		}
		if retained && !floorSetEqual(previous, d.Floors) {
			t.Fatal("recheck changed history")
		}
		previous = d.Floors
		end := d.BuildSafetyNoNewWorkAfter
		d.BuildSafetyNoNewWorkAfter = end.Add(time.Hour)
		if !proof.CoversTimeRange(ref, ref) || !proof.CoversTimeRange(ref, end.Add(-time.Nanosecond)) ||
			proof.CoversTimeRange(ref, end) || proof.CoversTimeRange(ref, end.Add(time.Nanosecond)) ||
			proof.CoversTimeRange(ref.Add(time.Second), ref.Add(time.Minute)) ||
			proof.CoversTimeRange(ref, ref.Add(-time.Second)) || proof.CoversTimeRange(ref, time.Time{}) ||
			(Authorization{}).CoversTimeRange(ref, ref) {
			t.Fatal("incorrect signed build interval")
		}
		if err := v.CheckAuthorizations(t.Context(), proof); err != nil {
			t.Fatal(err)
		}
		if err := v.Close(); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(v.CheckAuthorizations(t.Context(), proof), ErrClosed) {
			t.Fatal("expired owner revived")
		}
	}
}

func TestLaunchRangeRefusesPendingProtocolEvenWithProof(t *testing.T) {
	h := freshSignedHistory(t)
	// The signed vector starts its 90-day overlap 100 days before the reference.
	ref := h.input.Local.RefTime.Add(-11 * 24 * time.Hour)
	h.input.Local.RefTime = ref
	v, err := Open(filepath.Join(t.TempDir(), "history"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := v.Close(); err != nil {
			t.Error(err)
		}
	}()
	d := v.Evaluate(t.Context(), h.input)
	a, ok := d.Authorization()
	if !ok || d.Protocol != OutcomeNoUpdate || d.BuildSafety != OutcomeReleaseAccepted {
		t.Fatalf("expected signed pending protocol, got %v %v", d.Outcome, d.Err())
	}
	if a.CoversTimeRange(ref, ref) || a.CoversTimeRange(ref, ref.Add(12*24*time.Hour)) {
		t.Fatal("waiting cannot turn a pending protocol into a launch permission")
	}
}
