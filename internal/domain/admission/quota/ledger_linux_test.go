//go:build linux

package quota

import "github.com/dianabuilds/ardents-network/internal/domain/admission"

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSeparatePermissionsAndChangedAllocation(t *testing.T) {
	l, _, _ := newTestLedger(t, 1)
	raw, f, _ := batchFixture(t, 2, 1, 1, 1)
	if got := debitOutcome(l, t.Context(), raw, f, Admitted); got != Debited {
		t.Fatal(got)
	}
	second, _, _ := batchFixture(t, 2, 1, 1, 2)
	second[80] = 5
	resignPermissionBatch(t, second)
	if got := debitOutcome(l, t.Context(), second, f, Admitted); got != Debited {
		t.Fatal("separate permission merged", got)
	}
	changed, _, _ := batchFixture(t, 2, 1, 1, 3)
	binary.BigEndian.PutUint32(changed[164:168], 2)
	resignPermissionBatch(t, changed)
	if got := debitOutcome(l, t.Context(), changed, f, Admitted); got != Conflict {
		t.Fatal("same permission expanded", got)
	}
}

func debitOutcome(ledger *Ledger, ctx context.Context, raw []byte, facts admission.Facts, kind Kind) admission.Outcome {
	outcome, _ := ledger.DebitObserved(ctx, raw, facts, kind, func() (time.Time, error) { return facts.Now, nil })
	return outcome
}

func newTestLedger(t *testing.T, max uint32) (*Ledger, string, LedgerBinding) {
	t.Helper()
	_, _, b := batchFixture(t, 2, 1, max, 1)
	root := filepath.Join(t.TempDir(), "ledger")
	if err := Initialize(root, b); err != nil {
		t.Fatal(err)
	}
	l, err := Open(root, b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l, root, b
}
func TestDurableDebitsRetryQuotaAndCopies(t *testing.T) {
	l, root, b := newTestLedger(t, 2)
	raw, f, _ := batchFixture(t, 2, 1, 2, 1)
	if got := debitOutcome(l, t.Context(), raw, f, Bootstrap); got != Debited {
		t.Fatal(got)
	}
	copyHandle := *l
	if got := debitOutcome(&copyHandle, t.Context(), raw, f, Bootstrap); got != AlreadyDebited {
		t.Fatal(got)
	}
	if got := debitOutcome(l, t.Context(), raw, f, Admitted); got != Conflict {
		t.Fatal(got)
	}
	changed, _, _ := batchFixture(t, 2, 2, 2, 1)
	if got := debitOutcome(l, t.Context(), changed, func() admission.Facts { g := f; g.Count = 2; return g }(), Bootstrap); got != Conflict {
		t.Fatal(got)
	}
	second, _, _ := batchFixture(t, 2, 1, 2, 2)
	if got := debitOutcome(l, t.Context(), second, f, Admitted); got != Debited {
		t.Fatal(got)
	}
	third, _, _ := batchFixture(t, 2, 1, 2, 3)
	if got := debitOutcome(l, t.Context(), third, f, Admitted); got != Exhausted {
		t.Fatal(got)
	}
	if err := copyHandle.Close(); err != nil {
		t.Fatal(err)
	}
	if l.state.records != nil || l.state.used != nil || l.state.permissions != nil || l.state.duty.debits != nil {
		t.Fatal("closed owner retained journal index")
	}
	if got := debitOutcome(l, t.Context(), third, f, Admitted); got != Unavailable {
		t.Fatal(got)
	}
	reopened, err := Open(root, b)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := debitOutcome(reopened, t.Context(), raw, f, Bootstrap); got != AlreadyDebited {
		t.Fatal(got)
	}
	if got := debitOutcome(reopened, t.Context(), third, f, Admitted); got != Exhausted {
		t.Fatal(got)
	}
	f.Now = f.DutyNotAfter
	if got := debitOutcome(reopened, t.Context(), raw, f, Bootstrap); got != admission.Validity {
		t.Fatal(got)
	}
}

func TestBootstrapSharedClassesAndAtomicBatch(t *testing.T) {
	l, _, _ := newTestLedger(t, 3)
	for class := uint8(1); class <= 3; class++ {
		raw, f, _ := batchFixture(t, class, 1, 3, class)
		want := Debited
		if class == 3 {
			want = Exhausted
		}
		if got := debitOutcome(l, t.Context(), raw, f, Bootstrap); got != want {
			t.Fatalf("class %d: %s", class, got)
		}
	}
	raw, f, _ := batchFixture(t, 3, 3, 3, 4)
	if got := debitOutcome(l, t.Context(), raw, f, Admitted); got != Debited {
		t.Fatal(got)
	}
	raw, f, _ = batchFixture(t, 3, 1, 3, 5)
	if got := debitOutcome(l, t.Context(), raw, f, Admitted); got != Exhausted {
		t.Fatal(got)
	}
	raw, f, _ = batchFixture(t, 1, 3, 3, 6)
	if got := debitOutcome(l, t.Context(), raw, f, Admitted); got != Exhausted {
		t.Fatal(got)
	}
	raw, f, _ = batchFixture(t, 1, 2, 3, 7)
	if got := debitOutcome(l, t.Context(), raw, f, Admitted); got != Debited {
		t.Fatal("partial batch was debited", got)
	}
}

func TestConcurrentDebitsAndCancellation(t *testing.T) {
	l, _, _ := newTestLedger(t, 1)
	raw, f, _ := batchFixture(t, 2, 1, 1, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	before := writerBytes(t, l.state.path, "admission.journal")
	if got := debitOutcome(l, ctx, raw, f, Admitted); got != admission.Canceled {
		t.Fatal(got)
	}
	after := writerBytes(t, l.state.path, "admission.journal")
	if string(before) != string(after) {
		t.Fatal("canceled call wrote")
	}

	// Hold the winning observation until all competing requests have
	// returned. Only retries after the seal may confirm the same debit.
	const attempts = 16
	wait, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	release := make(chan struct{})
	observe := func() (time.Time, error) {
		select {
		case <-release:
			return f.Now, nil
		case <-wait.Done():
			return time.Time{}, wait.Err()
		}
	}
	var wg sync.WaitGroup
	results := make(chan admission.Outcome, attempts)
	for range attempts {
		wg.Go(func() {
			got, _ := l.DebitObserved(wait, raw, f, Admitted, observe)
			results <- got
		})
	}
	for range attempts - 1 {
		if got := <-results; got != Busy {
			t.Errorf("while sealing: got %s, want busy", got)
		}
	}
	close(release)
	wg.Wait()
	if got := <-results; got != Debited {
		t.Fatalf("original request: got %s, want debited", got)
	}

	sealed := writerBytes(t, l.state.path, "admission.journal")
	for range attempts - 1 {
		wg.Go(func() { results <- debitOutcome(l, wait, raw, f, Admitted) })
	}
	wg.Wait()
	close(results)
	for got := range results {
		if got != AlreadyDebited {
			t.Errorf("after sealing: got %s, want already debited", got)
		}
	}
	if string(writerBytes(t, l.state.path, "admission.journal")) != string(sealed) {
		t.Fatal("replays changed the sealed journal")
	}
}

func TestQuotaArithmeticPermissionIndependence(t *testing.T) {
	s := &ledgerState{used: map[quotaKey]uint64{}}
	b := verifiedBatch{permission: [32]byte{1}, window: 3600, class: 2, count: 1, maxima: [3]uint32{65536, 65536, 65536}}
	s.used[quotaKey{b.permission, b.window, b.class}] = 65536
	if s.permissionCapacity(b, Admitted) {
		t.Fatal("permission limit expanded")
	}
	b.class = 3
	if !s.permissionCapacity(b, Admitted) {
		t.Fatal("different class merged")
	}
}

func TestStorageFailuresTerminalizeAndRetainCommit(t *testing.T) {
	for _, phase := range []string{"floor-write", "floor-rename", "floor-sync", "journal-write", "journal-sync", "journal-commit", "commit-sync", "journal-close"} {
		t.Run(phase, func(t *testing.T) {
			l, root, b := newTestLedger(t, 2)
			raw, f, _ := batchFixture(t, 2, 1, 2, 1)
			f.Now = f.Now.Add(time.Second)
			hit := false
			l.state.fault = func(at string) error {
				if at == phase {
					hit = true
					return errors.New("injected")
				}
				return nil
			}
			if got := debitOutcome(l, t.Context(), raw, f, Admitted); got != Uncertain || !hit {
				t.Fatalf("%s hit %t", got, hit)
			}
			l.state.fault = nil
			if got := debitOutcome(l, t.Context(), raw, f, Admitted); got != Uncertain {
				t.Fatal("owner resumed", got)
			}
			_ = l.Close()
			reopened, err := Open(root, b)
			switch phase {
			case "journal-sync", "journal-commit", "floor-rename":
				if err == nil {
					reopened.Close()
					t.Fatal("incomplete transaction reopened")
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				defer reopened.Close()
				want := Debited
				if phase == "commit-sync" || phase == "journal-close" {
					if err := reopened.RecoverObserved(t.Context(), func() (time.Time, error) { return f.Now, nil }); err != nil {
						t.Fatal(err)
					}
					want = AlreadyDebited
				}
				got := debitOutcome(reopened, t.Context(), raw, f, Admitted)
				if got != want {
					t.Fatalf("reopen %s want %s", got, want)
				}
			}
		})
	}
}

func TestCancellationAfterCommitAndCloseResult(t *testing.T) {
	l, root, b := newTestLedger(t, 2)
	raw, f, _ := batchFixture(t, 2, 1, 2, 1)
	ctx, cancel := context.WithCancel(t.Context())
	l.state.fault = func(phase string) error {
		if phase == "commit-sync" {
			cancel()
		}
		return nil
	}
	if got := debitOutcome(l, ctx, raw, f, Admitted); got != admission.Canceled || l.Check() != nil {
		t.Fatalf("canceled request outcome %s, ledger %v", got, l.Check())
	}
	failure := errors.New("close injected")
	l.state.fault = func(phase string) error {
		if phase == "close" {
			return failure
		}
		return nil
	}
	closed := l.Close()
	if !errors.Is(closed, failure) {
		t.Fatal("close lost result")
	}
	if again := l.Close(); again != closed {
		t.Fatal("repeated close changed the retained result")
	}
	reopened, err := Open(root, b)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := debitOutcome(reopened, t.Context(), raw, f, Admitted); got != AlreadyDebited {
		t.Fatal(got)
	}
}

func TestAmbiguousCommitNeedsSuccessfulReopenSync(t *testing.T) {
	for _, phase := range []string{"reopen-sync", "reopen-directory-sync"} {
		t.Run(phase, func(t *testing.T) {
			l, root, binding := newTestLedger(t, 2)
			raw, facts, _ := batchFixture(t, 2, 1, 2, 1)
			l.state.fault = func(at string) error {
				if at == "commit-sync" {
					return errors.New("commit sync failed")
				}
				return nil
			}
			if got := debitOutcome(l, t.Context(), raw, facts, Admitted); got != Uncertain {
				t.Fatal(got)
			}
			l.state.fault = nil
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			hit := false
			opened, err := openLedger(root, binding, func(at string) error {
				if at == phase {
					hit = true
					return errors.New("reopen sync failed")
				}
				return nil
			})
			if err == nil || opened != nil || !hit {
				t.Fatalf("reopen acknowledged uncertain commit: owner %v error %v hit %t", opened, err, hit)
			}
			// Failed reopen released its lease and left the exact debit intact.
			opened, err = Open(root, binding)
			if err != nil {
				t.Fatal(err)
			}
			defer opened.Close()
			if err := opened.RecoverObserved(t.Context(), func() (time.Time, error) { return facts.Now, nil }); err != nil {
				t.Fatal(err)
			}
			if got := debitOutcome(opened, t.Context(), raw, facts, Admitted); got != AlreadyDebited {
				t.Fatal(got)
			}
		})
	}
}

func TestCorruptionSubstitutionAndForeignRoots(t *testing.T) {
	for _, name := range []string{"tail", "marker", "hash", "pin", "floor", "pending", "symlink", "replacement", "delete", "root"} {
		t.Run(name, func(t *testing.T) {
			l, root, b := newTestLedger(t, 2)
			raw, f, _ := batchFixture(t, 2, 1, 2, 1)
			if got := debitOutcome(l, t.Context(), raw, f, Admitted); got != Debited {
				t.Fatal(got)
			}
			_ = l.Close()
			journal := filepath.Join(root, "admission.journal")
			switch name {
			case "tail":
				file, e := os.OpenFile(journal, os.O_APPEND|os.O_WRONLY, 0600)
				if e != nil {
					t.Fatal(e)
				}
				_, _ = file.Write([]byte{1})
				_ = file.Close()
			case "marker", "hash":
				data, _ := os.ReadFile(journal)
				offset := len(data) - 1
				if name == "hash" {
					offset--
				}
				data[offset] ^= 2
				_ = os.WriteFile(journal, data, 0600)
			case "pin", "floor":
				path := filepath.Join(root, "admission."+name)
				_ = os.WriteFile(path, []byte("bad"), 0600)
			case "pending":
				_ = os.WriteFile(filepath.Join(root, "admission.pending"), []byte("bad"), 0600)
			case "symlink":
				data, _ := os.ReadFile(journal)
				other := filepath.Join(t.TempDir(), "other")
				_ = os.WriteFile(other, data, 0600)
				_ = os.Remove(journal)
				if err := os.Symlink(other, journal); err != nil {
					t.Fatal(err)
				}
			case "replacement":
				_ = os.Chmod(journal, 0644)
			case "delete":
				_ = os.Remove(journal)
			case "root":
				_ = os.Chmod(root, 0755)
			}
			before, _ := os.ReadFile(journal)
			reopened, err := Open(root, b)
			if err == nil {
				_ = reopened.Close()
				t.Fatal("corrupt root accepted")
			}
			after, _ := os.ReadFile(journal)
			if string(before) != string(after) {
				t.Fatal("refusal modified journal")
			}
		})
	}
	root := filepath.Join(t.TempDir(), "old")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "closed-token-ledger"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, b := batchFixture(t, 2, 1, 2, 1)
	if _, err := Open(root, b); err == nil {
		t.Fatal("legacy root opened")
	}
	if err := Initialize(root, b); err == nil {
		t.Fatal("existing directory replaced")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 1 {
		t.Fatal("foreign refusal wrote files")
	}
}

func TestLiveReplacementAndRetainedTimeFloor(t *testing.T) {
	l, root, b := newTestLedger(t, 2)
	raw, f, _ := batchFixture(t, 2, 1, 2, 1)
	f.Now = f.Now.Add(time.Second)
	if got := debitOutcome(l, t.Context(), raw, f, Admitted); got != Debited {
		t.Fatal(got)
	}
	_ = l.Close()
	reopened, err := Open(root, b)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	f.Now = f.Now.Add(-time.Second)
	if got := debitOutcome(reopened, t.Context(), raw, f, Admitted); got != admission.Validity {
		t.Fatal(got)
	}
	f.Now = f.Now.Add(time.Second)
	path := filepath.Join(root, "admission.journal")
	data, _ := os.ReadFile(path)
	if err := os.Rename(path, path+".retained"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := debitOutcome(reopened, t.Context(), raw, f, Admitted); got != Uncertain {
		t.Fatal(got)
	}
}

func TestAdmissionLeaseProcess(t *testing.T) {
	if root := os.Getenv("ARDENTS_ADMISSION_TEST_ROOT"); root != "" {
		raw, f, b := batchFixture(t, 2, 1, 2, 1)
		l, err := Open(root, b)
		if err != nil {
			t.Fatal(err)
		}
		if debitOutcome(l, t.Context(), raw, f, Admitted) != Debited {
			t.Fatal("helper debit")
		}
		_, _ = io.WriteString(os.Stdout, "READY\n")
		_, _ = io.Copy(io.Discard, os.Stdin)
		_ = l.Close()
		return
	}
	l, root, b := newTestLedger(t, 2)
	_ = l.Close()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAdmissionLeaseProcess$")
	cmd.Env = append(os.Environ(), "ARDENTS_ADMISSION_TEST_ROOT="+root)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	scanner := bufio.NewScanner(output)
	if !scanner.Scan() || strings.TrimSpace(scanner.Text()) != "READY" {
		t.Fatal("helper not ready", scanner.Err())
	}
	if other, err := Open(root, b); !errors.Is(err, ErrBusy) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("parallel open %v", err)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	reopened, err := Open(root, b)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	raw, f, _ := batchFixture(t, 2, 1, 2, 1)
	if got := debitOutcome(reopened, t.Context(), raw, f, Admitted); got != AlreadyDebited {
		t.Fatal("crash refunded", got)
	}
}

func ledgerTree(t *testing.T, root string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string, len(entries))
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(raw)
	}
	return files
}

// A first initialization interrupted between creating one of its first files
// and finishing it leaves a directory that neither Open nor a repeated
// Initialize ever uses: nothing repairs or replaces it. Such a directory never
// held a ledger, so the initialization starts over on a new vacant path.
func TestLedgerInterruptedFirstCreationIsRefusedAndNeverReplaced(t *testing.T) {
	for _, state := range []struct {
		name  string
		files []string
	}{
		{"pin-only", []string{"admission.pin"}},
		{"pin-lock", []string{"admission.pin", "admission.lock"}},
		{"pin-lock-journal", []string{"admission.pin", "admission.lock", "admission.journal"}},
		{"leftover-pending", nil},
	} {
		t.Run(state.name, func(t *testing.T) {
			_, _, binding := batchFixture(t, 2, 1, 2, 1)
			root := filepath.Join(t.TempDir(), "ledger")
			if state.name == "leftover-pending" {
				if err := Initialize(root, binding); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "admission.pending"), []byte{1}, 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
				for _, name := range state.files {
					raw := []byte("interrupted")
					if name == "admission.lock" {
						raw = nil
					}
					if err := os.WriteFile(filepath.Join(root, name), raw, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			before := ledgerTree(t, root)
			opened, err := Open(root, binding)
			if opened != nil {
				_ = opened.Close()
			}
			if err == nil || errors.Is(err, ErrBusy) || errors.Is(err, ErrUncertain) {
				t.Fatalf("interrupted first creation was accepted or misreported: %v", err)
			}
			if err := Initialize(root, binding); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("repeated initialization of an interrupted directory: %v", err)
			}
			if after := ledgerTree(t, root); !reflect.DeepEqual(before, after) {
				t.Fatalf("refused directory changed: %v -> %v", before, after)
			}
		})
	}
	// Control: the first initialization of a new vacant path succeeds.
	ledger, _, _ := newTestLedger(t, 1)
	if err := ledger.Close(); err != nil {
		t.Fatal(err)
	}
}
