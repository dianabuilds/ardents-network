package spending

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLedgerFailedAppendTerminalizesOpenOwner(t *testing.T) {
	binding := Binding{NetworkID: [32]byte{1}, ProfileDigest: [32]byte{2}, ReceiverNodeID: [32]byte{3}, ReceiverDutyGeneration: 4}
	root := t.TempDir()
	window := time.Unix(1_800_000_000, 0).UTC().Truncate(time.Hour)
	ledger, err := Open(root, binding)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ledger.Close() })

	openErr := errors.New("journal append open failed")
	ledger.openAppendFile = func(string) (closedSpendAppendFile, error) { return nil, openErr }
	first := make([]byte, 354)
	first[0] = 1
	firstErr := ledger.Spend(first, window, window.Add(time.Minute))
	if !errors.Is(firstErr, openErr) {
		t.Fatalf("append error = %v, want %v", firstErr, openErr)
	}
	ledger.openAppendFile = nil

	second := make([]byte, 354)
	second[0] = 2
	if err := ledger.Spend(second, window, window.Add(time.Minute)); !errors.Is(err, firstErr) {
		t.Fatalf("second Spend = %v, want retained first failure %v", err, firstErr)
	}
}

func TestLedgerAppendFailuresTerminalizeOpenOwner(t *testing.T) {
	for _, failure := range []struct {
		name string
		file closedSpendAppendFile
	}{
		{name: "write", file: &closedSpendAppendFailure{writeErr: errors.New("write failed")}},
		{name: "first sync", file: &closedSpendAppendFailure{syncAt: 1, syncErr: errors.New("sync failed")}},
		{name: "commit", file: &closedSpendAppendFailure{writeAtErr: errors.New("commit failed")}},
		{name: "commit sync", file: &closedSpendAppendFailure{syncAt: 2, syncErr: errors.New("commit sync failed")}},
		{name: "close", file: &closedSpendAppendFailure{closeErr: errors.New("close failed")}},
	} {
		t.Run(failure.name, func(t *testing.T) {
			ledger, window := closedSpendFailureFixture(t)
			file := failure.file.(*closedSpendAppendFailure)
			ledger.openAppendFile = func(string) (closedSpendAppendFile, error) { return file, nil }
			firstErr := ledger.Spend(closedSpendFailureToken(1), window, window.Add(time.Minute))
			if firstErr == nil {
				t.Fatal("failed append admitted a token")
			}
			if file.closeCalls != 1 {
				t.Fatalf("close calls = %d, want 1", file.closeCalls)
			}
			mutations := file.openMutationCalls()
			if err := ledger.Spend(closedSpendFailureToken(2), window, window.Add(time.Minute)); !errors.Is(err, firstErr) {
				t.Fatalf("second Spend = %v, want retained first failure %v", err, firstErr)
			}
			if file.openMutationCalls() != mutations {
				t.Fatal("terminal owner attempted another append")
			}
		})
	}
}

func TestLedgerRetainsAppendSyncAndCloseFailures(t *testing.T) {
	for _, stage := range []struct {
		name   string
		syncAt int
		marker byte
	}{
		{name: "before commit marker", syncAt: 1, marker: 0},
		{name: "after commit marker", syncAt: 2, marker: 1},
	} {
		t.Run(stage.name, func(t *testing.T) {
			ledger, window := closedSpendFailureFixture(t)
			now := window.Add(time.Minute)
			committed, uncertain, next := closedSpendFailureToken(1), closedSpendFailureToken(2), closedSpendFailureToken(3)
			if err := ledger.Spend(committed, window, now); err != nil {
				t.Fatal(err)
			}
			readJournal := func() []byte {
				t.Helper()
				raw, err := os.ReadFile(ledger.path)
				if err != nil {
					t.Fatal(err)
				}
				return raw
			}
			before := readJournal()
			syncErr := errors.New("original append sync failed")
			closeErr := errors.New("original append close failed")
			var appendFile *closedSpendAppendOSFile
			var appendOpens int
			ledger.openAppendFile = func(string) (closedSpendAppendFile, error) {
				appendOpens++
				file, err := openSpendRegular(ledger.custody.root, closedSpendLedgerName)
				if err != nil {
					return nil, err
				}
				appendFile = &closedSpendAppendOSFile{File: file, syncAt: stage.syncAt, syncErr: syncErr, closeErr: closeErr}
				return appendFile, nil
			}
			checkCauses := func(operation string, err error) {
				t.Helper()
				if !errors.Is(err, syncErr) || !errors.Is(err, closeErr) {
					t.Errorf("%s = %v, want both Sync and Close failures", operation, err)
				}
			}
			checkCauses("original Spend", ledger.Spend(uncertain, window, now))
			if appendFile == nil || appendFile.syncCalls != stage.syncAt {
				t.Fatalf("append did not reach Sync %d, file = %v", stage.syncAt, appendFile)
			}
			if err := appendFile.File.Sync(); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("append descriptor still usable: %v", err)
			}
			tail := readJournal()
			if len(tail) != len(before)+closedSpendRecordSize || !bytes.HasPrefix(tail, before) {
				t.Fatal("failed append did not leave the original history and one full record")
			}
			digest, retainedWindow, _ := decodeClosedSpendRecord(tail[len(before):])
			if digest != sha256.Sum256(uncertain) || !retainedWindow.Equal(window) || tail[len(tail)-1] != stage.marker {
				t.Fatalf("unexpected tail marker or record after Sync %d: marker = %d", stage.syncAt, tail[len(tail)-1])
			}
			checkCauses("next Spend", ledger.Spend(next, window, now))
			checkCauses("Ledger.Close", ledger.Close())
			if appendOpens != 1 || !bytes.Equal(readJournal(), tail) {
				t.Fatalf("failed owner changed the tail or reopened the append descriptor: %d opens", appendOpens)
			}

			root := filepath.Dir(ledger.path)
			reopened, err := OpenRetained(root, ledger.binding)
			if stage.marker == 0 {
				if err == nil {
					_ = reopened.Close()
					t.Fatal("retained open admitted an uncommitted tail")
				}
				if !bytes.Equal(readJournal(), tail) {
					t.Fatal("retained refusal changed the journal")
				}
				reopened, err = Open(root, ledger.binding)
				tail = before
				next = uncertain
			}
			if err != nil {
				t.Fatalf("reopen failed after Close: %v", err)
			}
			t.Cleanup(func() { _ = reopened.Close() })
			if err := reopened.Spend(committed, window, now); err == nil {
				t.Fatal("reopened owner admitted a previously committed token")
			}
			if stage.marker == 1 {
				if err := reopened.Spend(uncertain, window, now); err == nil {
					t.Fatal("retained open admitted the token with a visible commit marker")
				}
			}
			if !bytes.Equal(readJournal(), tail) {
				t.Fatal("safe reopen or duplicate refusal changed the confirmed history")
			}
			if err := reopened.Spend(next, window, now); err != nil {
				t.Fatalf("normal Spend after reopen failed: %v", err)
			}
		})
	}
}

func TestLedgerPostCommitFailureRetainsCommittedSpendAfterReopen(t *testing.T) {
	for _, failure := range []struct {
		name string
		wrap func(*os.File) closedSpendAppendFile
	}{
		{name: "commit sync", wrap: func(file *os.File) closedSpendAppendFile {
			return &closedSpendAppendOSFile{File: file, syncAt: 2, syncErr: errors.New("commit sync failed")}
		}},
		{name: "close", wrap: func(file *os.File) closedSpendAppendFile {
			return &closedSpendAppendOSFile{File: file, closeErr: errors.New("close failed")}
		}},
	} {
		t.Run(failure.name, func(t *testing.T) {
			ledger, window := closedSpendFailureFixture(t)
			path, binding := ledger.path, ledger.binding
			ledger.openAppendFile = func(path string) (closedSpendAppendFile, error) {
				file, err := os.OpenFile(path, os.O_RDWR, 0)
				if err != nil {
					return nil, err
				}
				return failure.wrap(file), nil
			}
			token := closedSpendFailureToken(1)
			firstErr := ledger.Spend(token, window, window.Add(time.Minute))
			if firstErr == nil {
				t.Fatal("post-commit failure admitted a token")
			}
			if err := ledger.Spend(closedSpendFailureToken(2), window, window.Add(time.Minute)); !errors.Is(err, firstErr) {
				t.Fatalf("later Spend = %v, want retained first failure %v", err, firstErr)
			}
			if err := ledger.Close(); !errors.Is(err, firstErr) {
				t.Fatalf("Close = %v, want %v", err, firstErr)
			}
			reopened, err := Open(filepath.Dir(path), binding)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if err := reopened.Spend(token, window, window.Add(time.Minute)); err == nil {
				t.Fatal("safe reopen admitted the committed spend")
			}
		})
	}
}

func TestLedgerFailedPruneTerminalizesOpenOwnerAndReleasesLease(t *testing.T) {
	ledger, window := closedSpendFailureFixture(t)
	committed := closedSpendFailureToken(1)
	if err := ledger.Spend(committed, window, window.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	// The retained directory handle supplies the final durable prune sync.
	if err := ledger.custody.directory.Close(); err != nil {
		t.Fatal(err)
	}
	now := window.Add(time.Hour + time.Minute)
	pruneErr := ledger.Spend(closedSpendFailureToken(2), window.Add(time.Hour), now)
	if !errors.Is(pruneErr, os.ErrClosed) {
		t.Fatalf("prune error = %v, want the closed sync descriptor", pruneErr)
	}
	if err := ledger.Spend(closedSpendFailureToken(3), window.Add(time.Hour), now); !errors.Is(err, pruneErr) {
		t.Fatalf("Spend after failed prune = %v, want first failure %v", err, pruneErr)
	}
	root, binding := ledger.path, ledger.binding
	if err := ledger.Close(); !errors.Is(err, pruneErr) {
		t.Fatalf("Close = %v, want retained failure %v", err, pruneErr)
	}
	reopened, err := Open(filepath.Dir(root), binding)
	if err != nil {
		t.Fatalf("Close did not release lease: %v", err)
	}
	defer reopened.Close()
	if err := reopened.Spend(committed, window, window.Add(time.Minute)); err == nil {
		t.Fatal("safe reopen admitted a committed spend")
	}
}

func TestSpendRequiresTheOriginalJournalHandle(t *testing.T) {
	ledger, window := closedSpendFailureFixture(t)
	if err := ledger.custody.journal.Close(); err != nil {
		t.Fatal(err)
	}
	first := ledger.Spend(closedSpendFailureToken(1), window, window.Add(time.Minute))
	if !errors.Is(first, errOriginalSpendFile) {
		t.Fatalf("lost original journal result = %v", first)
	}
	if _, err := ledger.TakeFreshRoot(); err == nil {
		t.Fatal("owner without its original journal issued fresh-root evidence")
	}
	if err := ledger.Spend(closedSpendFailureToken(2), window, window.Add(time.Minute)); !errors.Is(err, first) {
		t.Fatalf("later Spend lost the original error: %v", err)
	}
}

func TestSpendRetainsAppendAndCustodyFailures(t *testing.T) {
	ledger, window := closedSpendFailureFixture(t)
	syncErr := errors.New("append sync failed")
	ledger.openAppendFile = func(string) (closedSpendAppendFile, error) {
		if err := ledger.custody.journal.Close(); err != nil {
			t.Fatal(err)
		}
		return &closedSpendAppendFailure{syncAt: 1, syncErr: syncErr}, nil
	}
	now := window.Add(time.Minute)
	first := ledger.Spend(closedSpendFailureToken(1), window, now)
	if !errors.Is(first, syncErr) || !errors.Is(first, errOriginalSpendFile) {
		t.Fatalf("first Spend = %v, want both append and custody failures", first)
	}
	if cause := context.Cause(ledger.Failure()); cause != first {
		t.Fatalf("Failure cause = %v, want first Spend error %v", cause, first)
	}
	if err := ledger.Spend(closedSpendFailureToken(2), window, now); err != first {
		t.Fatalf("later Spend = %v, want first Spend error %v", err, first)
	}
	if err := ledger.Close(); !errors.Is(err, first) {
		t.Fatalf("Close lost the first Spend error: %v", err)
	}
}

func closedSpendFailureFixture(t *testing.T) (*Ledger, time.Time) {
	t.Helper()
	window := time.Unix(1_800_000_000, 0).UTC().Truncate(time.Hour)
	ledger, err := Open(t.TempDir(), Binding{NetworkID: [32]byte{1}, ProfileDigest: [32]byte{2}, ReceiverNodeID: [32]byte{3}, ReceiverDutyGeneration: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ledger.Close() })
	return ledger, window
}

func closedSpendFailureToken(marker byte) []byte {
	token := make([]byte, 354)
	token[0] = marker
	return token
}

type closedSpendAppendFailure struct {
	writeErr, writeAtErr, syncErr, closeErr                 error
	syncAt, syncCalls, writeCalls, writeAtCalls, closeCalls int
}

func (file *closedSpendAppendFailure) Seek(int64, int) (int64, error) { return 0, nil }
func (file *closedSpendAppendFailure) Write(raw []byte) (int, error) {
	file.writeCalls++
	if file.writeErr != nil {
		return 0, file.writeErr
	}
	return len(raw), nil
}
func (file *closedSpendAppendFailure) Sync() error {
	file.syncCalls++
	if file.syncCalls == file.syncAt {
		return file.syncErr
	}
	return nil
}
func (file *closedSpendAppendFailure) WriteAt(raw []byte, _ int64) (int, error) {
	file.writeAtCalls++
	if file.writeAtErr != nil {
		return 0, file.writeAtErr
	}
	return len(raw), nil
}
func (file *closedSpendAppendFailure) Close() error { file.closeCalls++; return file.closeErr }
func (file *closedSpendAppendFailure) openMutationCalls() int {
	return file.writeCalls + file.writeAtCalls
}

type closedSpendAppendOSFile struct {
	*os.File
	syncAt, syncCalls int
	syncErr, closeErr error
}

func (file *closedSpendAppendOSFile) Sync() error {
	file.syncCalls++
	if file.syncCalls == file.syncAt {
		return file.syncErr
	}
	return file.File.Sync()
}
func (file *closedSpendAppendOSFile) Close() error {
	return errors.Join(file.File.Close(), file.closeErr)
}

var _ io.Seeker = (*closedSpendAppendFailure)(nil)
