package duty

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRootEntryClaimAndCandidateClauses guards the consolidated missing-marker
// clauses (audit NW-4): a claimed root may hold only the lock entry, while a
// candidate root must be empty. Both share the marker, entry-bound and allowlist
// refusals; the parameterization must not change either boundary.
func TestRootEntryClaimAndCandidateClauses(t *testing.T) {
	for _, tc := range []struct {
		name        string
		entries     []string
		marker      bool
		create      bool
		claimOK     bool
		candidateOK bool
	}{
		{"vacant-create", nil, false, true, false, true},
		{"lock-create", []string{rootLockName}, false, true, true, false},
		{"vacant-no-create", nil, false, false, false, false},
		{"lock-no-create", []string{rootLockName}, false, false, false, false},
		{"initialized-current", []string{rootMarkerName, rootLockName, "current"}, true, false, true, true},
		{"initialized-staging", []string{rootMarkerName, rootLockName, ".stage-1"}, true, false, true, true},
		{"two-entries-create", []string{rootLockName, "current"}, false, true, false, false},
		{"unknown-entry", []string{rootMarkerName, "intruder"}, true, false, false, false},
		{"directory-entry", []string{rootMarkerName, "state-1"}, true, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := ownedRootFixture(t)
			if tc.marker {
				if err := os.WriteFile(filepath.Join(root, rootMarkerName), []byte(rootMarker), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range tc.entries {
				if name == rootMarkerName {
					continue // written with valid content above when tc.marker is set
				}
				path := filepath.Join(root, name)
				if name == "state-1" {
					if err := os.Mkdir(path, 0o700); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			claimErr := verifyRootClaim(root, tc.create)
			candidateErr := verifyRootCandidate(root, tc.create)
			if (claimErr == nil) != tc.claimOK {
				t.Fatalf("claim ok=%v, want %v (err=%v)", claimErr == nil, tc.claimOK, claimErr)
			}
			if (candidateErr == nil) != tc.candidateOK {
				t.Fatalf("candidate ok=%v, want %v (err=%v)", candidateErr == nil, tc.candidateOK, candidateErr)
			}
		})
	}
}

// A first initialization interrupted between creating the ownership marker and
// finishing its write leaves a root that refuses every opening and is never
// completed: the marker stays partial, nothing is added, and a repeated
// initialization refuses as well. Such a root never held history, so the first
// initialization starts over on a new vacant root, which Initialize still
// claims.
func TestInterruptedFirstMarkerIsRefusedAndNeverCompleted(t *testing.T) {
	for _, torn := range []struct {
		name string
		raw  []byte
	}{{"empty", nil}, {"partial", []byte(rootMarker[:10])}} {
		t.Run(torn.name, func(t *testing.T) {
			root := ownedRootFixture(t)
			if err := os.Chmod(root, 0o700); err != nil {
				t.Fatal(err)
			}
			// The lease and the marker as the interrupted first write leaves them.
			lock, err := os.OpenFile(filepath.Join(root, rootLockName), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			if err := lock.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, rootMarkerName), torn.raw, 0o600); err != nil {
				t.Fatal(err)
			}
			config := Config{Root: root, Clock: time.Now}
			refused := func(err error) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), "local role ownership marker is invalid") {
					t.Fatalf("interrupted first marker was adopted or misreported: %v", err)
				}
			}
			for range 2 {
				store, err := Open(config)
				if store != nil {
					_ = store.Close()
				}
				refused(err)
			}
			if _, err := Open(Config{Root: root, Clock: time.Now, Create: true}); err == nil {
				t.Fatal("creating opening adopted an interrupted first marker")
			}
			if err := Initialize(t.Context(), config); err == nil {
				t.Fatal("repeated initialization adopted an interrupted first marker")
			}
			if _, err := ReadConflict(root, time.Now, [32]byte{1}, [32]byte{2}); err == nil {
				t.Fatal("conflict read adopted an interrupted first marker")
			}
			if _, err := OpenRetainedOperation(t.Context(), config); err == nil {
				t.Fatal("retained operation adopted an interrupted first marker")
			}
			if raw, err := os.ReadFile(filepath.Join(root, rootMarkerName)); err != nil || string(raw) != string(torn.raw) {
				t.Fatalf("refused marker changed: %q %v", raw, err)
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 2 {
				t.Fatalf("refused root gained entries: %d %v", len(entries), err)
			}
		})
	}
	if err := Initialize(t.Context(), Config{Root: ownedRootFixture(t), Clock: time.Now}); err != nil {
		t.Fatalf("first initialization of a vacant root refused: %v", err)
	}
}
