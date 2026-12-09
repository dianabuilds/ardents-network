package release

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAmbiguousMetadataCannotEstablishInitialTrust(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		change func([]byte) []byte
	}{
		{"duplicate-version", func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1)
		}},
		{"escaped-duplicate", func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"version":1`), []byte(`"version":1,"\u0076ersion":1`), 1)
		}},
		{"envelope-case-alias", func(b []byte) []byte { return bytes.Replace(b, []byte(`"signed":`), []byte(`"Signed":`), 1) }},
		{"trailing-object", func(b []byte) []byte { return append(b, []byte(` {}`)...) }},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			in := publicVector(t)
			changed := scenario.change(in.RootBytes)
			if bytes.Equal(changed, in.RootBytes) {
				t.Fatal("control did not change input")
			}
			in.RootBytes = changed
			v, err := Open(filepath.Join(t.TempDir(), "history"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := v.Close(); err != nil {
					t.Error(err)
				}
			})
			d := v.Evaluate(context.Background(), in)
			if _, ok := d.Authorization(); ok || d.Outcome != OutcomeReleaseInvalid {
				t.Fatalf("ambiguous metadata accepted: %s %v", d.Outcome, d.Err())
			}
			floors, err := v.CurrentFloors(context.Background())
			if err != nil || floors.RootVersion != 0 {
				t.Fatal("ambiguous metadata established trust", err)
			}
		})
	}
}

func TestAuthenticatedRefusalsRetainRootWithoutAuthorization(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		change func(*Inputs)
		want   Outcome
	}{
		{"artifact-substitution", func(in *Inputs) { in.Artifact[0] ^= 1 }, OutcomeReleaseInvalid},
		{"local-platform", func(in *Inputs) { in.Local.Platform = "linux-amd64" }, OutcomeReleaseIncompatible},
		{"expired-reference", func(in *Inputs) { in.Local.RefTime = time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC) }, OutcomeReleaseExpired},
		{"metadata-substitution", func(in *Inputs) { in.Files[metadataBaseURL+"1.targets.json"][20] ^= 1 }, OutcomeReleaseInvalid},
		{"missing-snapshot", func(in *Inputs) { delete(in.Files, metadataBaseURL+"1.snapshot.json") }, OutcomeReleaseInvalid},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			in := publicVector(t)
			scenario.change(&in)
			root := filepath.Join(t.TempDir(), "history")
			v, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			d := v.Evaluate(context.Background(), in)
			if d.Outcome != scenario.want {
				t.Fatalf("want %s got %s cause%v", scenario.want, d.Outcome, d.Err())
			}
			if _, ok := d.Authorization(); ok {
				t.Fatal("refusal minted authorization")
			}
			floors, err := v.CurrentFloors(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if floors.TimestampVersion != 0 || floors.SnapshotVersion != 0 || floors.TargetsVersion != 0 {
				t.Fatal("refused target advanced metadata floors")
			}
			if err = v.Close(); err != nil {
				t.Fatal(err)
			}
			v, err = Open(root)
			if err != nil {
				t.Fatal(err)
			}
			retained, err := v.CurrentFloors(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !floorSetEqual(retained, floors) {
				t.Fatal("refusal lost committed Root on reopen")
			}
			if err = v.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCancelledEvaluationCannotEstablishInitialRoot(t *testing.T) {
	v, err := Open(filepath.Join(t.TempDir(), "history"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := v.Evaluate(ctx, publicVector(t))
	if !errors.Is(d.Err(), context.Canceled) {
		t.Fatal("original context cause lost")
	}
	if _, ok := d.Authorization(); ok {
		t.Fatal("cancelled evaluation accepted")
	}
	f, err := v.CurrentFloors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.RootVersion != 0 {
		t.Fatal("cancelled caller established Root")
	}
	if err = v.Close(); err != nil {
		t.Fatal(err)
	}
}

// failingHistory behaves like the real store except for the calls of one
// operation between first and last, each of which returns cause.
type failingHistory struct {
	*floorStore
	operation string
	first     int
	last      int
	calls     int
	cause     error
}

func (s *failingHistory) fails() bool {
	s.calls++
	return s.first <= s.calls && s.calls <= s.last
}

func (s *failingHistory) ReadFloors() (FloorSet, error) {
	if s.operation == "read" && s.fails() {
		return FloorSet{}, s.cause
	}
	return s.floorStore.ReadFloors()
}

func (s *failingHistory) CommitRoot(version int64, digest []byte, chain [][]byte) error {
	if s.operation == "root" && s.fails() {
		return s.cause
	}
	return s.floorStore.CommitRoot(version, digest, chain)
}

func (s *failingHistory) CommitFloors(next FloorSet, chain [][]byte) error {
	if s.operation == "floors" && s.fails() {
		return s.cause
	}
	return s.floorStore.CommitFloors(next, chain)
}

// A history failure is the owner's, not the candidate's: it reports
// release-unavailable and keeps its cause. Floors report the stored value
// while the history stays readable and stay zero once it does not.
func TestHistoryFailuresAreUnavailableAndKeepTheirCause(t *testing.T) {
	physical := errors.New("test: physical store failure")
	for _, scenario := range []struct {
		name      string
		operation string
		first     int
		last      int
		notice    string
		floors    bool
		rotated   bool
	}{
		{"first-read", "read", 1, 1, "read existing floors failed", false, false},
		{"second-read", "read", 2, 2, "read existing floors failed", true, false},
		{"second-read-until-refused", "read", 2, 1 << 30, "read existing floors failed", false, false},
		{"initial-root-publication", "root", 1, 1, "publish initial trusted root failed", false, false},
		{"verified-root-publication", "root", 2, 2, "publish verified root failed", true, true},
		{"successor-commit", "floors", 1, 1, "commit successor floors failed", true, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			in := publicVector(t)
			if scenario.rotated {
				history := freshSignedHistory(t)
				history.rotate(t, 2, 3)
				in = history.input
			}
			// Control: the identical candidate is accepted on an intact store.
			control, err := Open(filepath.Join(t.TempDir(), "history"))
			if err != nil {
				t.Fatal(err)
			}
			defer control.Close()
			if accepted := evaluate(t.Context(), in, control.store); accepted.Outcome != outcomeReleaseAccepted {
				t.Fatalf("control refused: %s %v", accepted.Outcome, accepted.Err())
			}
			v, err := Open(filepath.Join(t.TempDir(), "history"))
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			store := &failingHistory{floorStore: v.store, operation: scenario.operation, first: scenario.first, last: scenario.last, cause: physical}
			d := evaluate(t.Context(), in, store)
			if d.Outcome != OutcomeReleaseUnavailable || d.Notice != scenario.notice {
				t.Fatalf("history failure reported %s %q, want release-unavailable %q", d.Outcome, d.Notice, scenario.notice)
			}
			if !errors.Is(d.Err(), physical) {
				t.Fatalf("history failure lost its cause: %v", d.Err())
			}
			if _, ok := d.Authorization(); ok {
				t.Fatal("unavailable history minted authorization")
			}
			if observed := d.Floors.RootVersion != 0; observed != scenario.floors {
				t.Fatalf("Floors observed=%v on unavailable history, want %v", observed, scenario.floors)
			}
		})
	}
}

// A retired owner is unavailable before the candidate is examined.
func TestRetiredHistoryIsUnavailableBeforeTheCandidateIsExamined(t *testing.T) {
	v, err := Open(filepath.Join(t.TempDir(), "history"))
	if err != nil {
		t.Fatal(err)
	}
	// The retired owner still holds its lease until Close.
	t.Cleanup(func() { _ = v.Close() })
	v.store.failure = ErrTrustUnavailable
	in := publicVector(t)
	in.Artifact[0] ^= 1
	d := evaluate(t.Context(), in, v.store)
	if d.Outcome != OutcomeReleaseUnavailable || !errors.Is(d.Err(), ErrTrustUnavailable) {
		t.Fatalf("retired history reported %s %v", d.Outcome, d.Err())
	}
	if _, ok := d.Authorization(); ok || d.Floors.RootVersion != 0 {
		t.Fatal("retired history granted authorization or reported observed floors")
	}
}

// A genuine failure of the real store through the public Verifier reports the
// same class: the pointer replaced by a directory makes every read fail.
func TestVerifierReportsUnreadableHistoryAsUnavailable(t *testing.T) {
	in := publicVector(t)
	history := filepath.Join(t.TempDir(), "history")
	v, err := Open(history)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = v.Close() })
	if control := v.Evaluate(t.Context(), in); control.Outcome != OutcomeReleaseAccepted {
		t.Fatalf("control refused: %s %v", control.Outcome, control.Err())
	}
	if err := os.Remove(filepath.Join(history, "current")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(history, "current"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(filepath.Join(history, "current")) })
	d := v.Evaluate(t.Context(), in)
	if d.Outcome != OutcomeReleaseUnavailable || d.Err() == nil {
		t.Fatalf("unreadable history reported %s %v", d.Outcome, d.Err())
	}
	if _, ok := d.Authorization(); ok || d.Floors.RootVersion != 0 {
		t.Fatal("unreadable history granted authorization or reported observed floors")
	}
	// An invalid candidate keeps its own class on the same verifier.
	in.Local.RefTime = time.Time{}
	if invalid := v.Evaluate(t.Context(), in); invalid.Outcome != OutcomeReleaseInvalid {
		t.Fatalf("invalid candidate reported %s", invalid.Outcome)
	}
}
