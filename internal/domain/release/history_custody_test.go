package release

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Losing the original native handle is an I/O failure even when its pathname
// and complete bytes remain available. Every public observation must retain it.
func TestHistoryLostCustodyRetiresObservationsAndAuthorization(t *testing.T) {
	for _, first := range []string{"floors", "evaluate", "authorization"} {
		t.Run(first, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history")
			v, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = v.Close() })
			decision := v.Evaluate(t.Context(), publicVector(t))
			proof, ok := decision.Authorization()
			if !ok {
				t.Fatalf("initial evaluation: %s %v", decision.Outcome, decision.Err())
			}
			if err := v.store.files.Close(); err != nil {
				t.Fatal(err)
			}
			var failure error
			switch first {
			case "floors":
				_, failure = v.CurrentFloors(t.Context())
			case "evaluate":
				failure = v.Evaluate(t.Context(), publicVector(t)).Err()
			case "authorization":
				failure = v.CheckAuthorizations(t.Context(), proof)
			}
			if !errors.Is(failure, os.ErrClosed) {
				t.Fatalf("original custody failure absent: %v", failure)
			}
			for range 2 {
				if _, err := v.CurrentFloors(t.Context()); !errors.Is(err, os.ErrClosed) {
					t.Fatalf("later observation: %v", err)
				}
				result := v.Evaluate(t.Context(), publicVector(t))
				if _, ok := result.Authorization(); ok || !errors.Is(result.Err(), os.ErrClosed) {
					t.Fatalf("later authorization: %s %v", result.Outcome, result.Err())
				}
				if err := v.CheckAuthorizations(t.Context(), proof); !errors.Is(err, os.ErrClosed) {
					t.Fatalf("later handoff: %v", err)
				}
			}
			if err := v.Close(); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("Close lost custody failure: %v", err)
			}
			reopened, err := OpenRetained(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			floors, err := reopened.CurrentFloors(t.Context())
			if err != nil || !floorSetEqual(floors, decision.Floors) {
				t.Fatalf("retained floors changed: %v", err)
			}
		})
	}
}

func TestHistoryCommitReadbackRefusesLostCustodyWithoutRevertingFloors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	v, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = v.Close() })
	flush := v.store.flush
	completed := false
	v.store.flush = func(directory string) error {
		if err := flush(directory); err != nil {
			return err
		}
		if directory == path {
			pointer, err := os.ReadFile(filepath.Join(path, "current"))
			if err != nil {
				return err
			}
			raw, err := os.ReadFile(filepath.Join(path, "generations", strings.TrimSpace(string(pointer)), "state.bin"))
			if err != nil {
				return err
			}
			if bytes.Contains(raw, []byte("role=targets ")) {
				completed = true
				return v.store.files.Close()
			}
		}
		return nil
	}
	decision := v.Evaluate(t.Context(), publicVector(t))
	if _, ok := decision.Authorization(); ok || !completed || !errors.Is(decision.Err(), os.ErrClosed) {
		t.Fatalf("lost post-commit custody authorized: %s %v, completed=%v", decision.Outcome, decision.Err(), completed)
	}
	if err := v.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Close lost original failure: %v", err)
	}
	reopened, err := OpenRetained(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	result := reopened.Evaluate(t.Context(), publicVector(t))
	if _, ok := result.Authorization(); !ok || result.Outcome != outcomeNoUpdate {
		t.Fatalf("durable metadata floors were not retained: %s %v", result.Outcome, result.Err())
	}
}
