//go:build linux || darwin || windows

package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/reachability"
	"github.com/dianabuilds/ardents-network/tests/descriptorfixture"
)

// Observe just the retained records-directory fsync. Healthy calls use the
// original descriptor. No file write, file sync, rename or unlink is replaced.
func observeRecordsSync(t *testing.T, root string, beforeSync func() error) {
	t.Helper()
	records, err := os.Stat(filepath.Join(root, storeRecords))
	if err != nil {
		t.Fatal(err)
	}
	original := syncRecordsDirectory
	t.Cleanup(func() { syncRecordsDirectory = original })
	syncRecordsDirectory = func(directory *os.File) error {
		info, err := directory.Stat()
		if err != nil || !os.SameFile(info, records) {
			t.Fatalf("sync on a different records directory: %v", err)
		}
		if err := beforeSync(); err != nil {
			return err
		}
		return original(directory)
	}
}

func TestRetainedStoreDirectorySyncBeforeReplayAfterRestart(t *testing.T) {
	const childRoot = "ARDENTS_STORE_REPLAY_ROOT"
	root := os.Getenv(childRoot)
	restarted := root != ""
	if !restarted {
		root = t.TempDir()
	}
	raw, target, network, profile, at := descriptorfixture.Fixed(3, 0x11)
	revision := func(number uint64) []byte {
		return descriptorfixture.ResignFixed(raw, func(b []byte) { binary.BigEndian.PutUint64(b[162:170], number) })
	}
	next := revision(10)
	config := Config{Root: root, Network: network}
	publish := func(s *Store, data []byte) (reachability.Outcome, error) {
		return s.Publish(data, profile, at, func() error {
			_, err := reachability.VerifyPublish(data, network, profile, at)
			return err
		})
	}
	record := filepath.Join(root, storeRecords, fmt.Sprintf("%x", target))
	checkRecord := func(want []byte) {
		t.Helper()
		got, err := os.ReadFile(record)
		if err != nil || !bytes.Equal(got, append([]byte{3, 0}, want...)) {
			t.Fatalf("unexpected committed envelope: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(root, storeRecords, storeStage)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stage after rename: %v", err)
		}
	}
	if !restarted {
		s, err := Open(config)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if outcome, err := publish(s, raw); outcome != reachability.Accepted || err != nil {
			t.Fatal("initial publication", outcome, err)
		}
		observeRecordsSync(t, root, func() error {
			checkRecord(next)
			return syscall.EIO
		})
		if outcome, err := publish(s, next); outcome != reachability.Invalid || !errors.Is(err, syscall.EIO) {
			t.Fatal("publish after rename", outcome, err)
		}
		if err := s.Close(); err != nil || !errors.Is(s.OperationalFailure(), syscall.EIO) {
			t.Fatal("original owner close", err, s.OperationalFailure())
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRetainedStoreDirectorySyncBeforeReplayAfterRestart$")
		cmd.Env = append(os.Environ(), childRoot+"="+root)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("restarted Store: %v\n%s", err, output)
		}
		return
	}

	checkRecord(next)
	before, err := os.Stat(record)
	if err != nil {
		t.Fatal(err)
	}
	fault := true
	higher := revision(11)
	higherSynced := false
	observeRecordsSync(t, root, func() error {
		if fault {
			return syscall.EIO
		}
		got, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(got, append([]byte{3, 0}, higher...)) {
			higherSynced = true
		}
		return nil
	})
	for _, open := range []func(Config) (*Store, error){OpenRetained, Open} {
		s, err := open(config)
		if s != nil {
			outcome, replayErr := publish(s, next)
			t.Fatalf("reopened an unconfirmed rename: exact replay %v, error %v, close %v", outcome, replayErr, s.Close())
		}
		if !errors.Is(err, syscall.EIO) {
			t.Fatal("open lost directory sync error", err)
		}
	}
	fault = false
	s, err := OpenRetained(config)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if outcome, err := publish(s, next); outcome != reachability.AlreadyCurrent || err != nil {
		t.Fatal("confirmed exact replay", outcome, err)
	}
	if outcome, err := publish(s, raw); outcome != reachability.Stale || err == nil {
		t.Fatal("lower revision", outcome, err)
	}
	checkRecord(next)
	after, err := os.Stat(record)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("exact replay or stale revision rewrote the record", err)
	}
	if outcome, err := publish(s, higher); outcome != reachability.Accepted || err != nil || !higherSynced {
		t.Fatal("higher revision directory confirmation", outcome, err, higherSynced)
	}
	checkRecord(higher)
}

func TestRepairRetainedStoreStageConfirmsAbsentStageUnderLease(t *testing.T) {
	raw, target, network, profile, at := descriptorfixture.Fixed(3, 0x11)
	config := Config{Root: t.TempDir(), Network: network}
	s, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if outcome, err := s.Publish(raw, profile, at, func() error { return nil }); err != nil || outcome != reachability.Accepted {
		t.Fatal("initial publication", outcome, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	records := filepath.Join(config.Root, storeRecords)
	stage := filepath.Join(records, storeStage)
	if err := os.WriteFile(stage, []byte("interrupted staging"), 0600); err != nil {
		t.Fatal(err)
	}
	originalRoot, err := os.OpenRoot(config.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer originalRoot.Close()
	fault := true
	confirmed := false
	observeRecordsSync(t, config.Root, func() error {
		if _, err := os.Lstat(stage); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("directory sync before stage removal: %v", err)
		}
		if other, err := acquireStoreLease(originalRoot); err == nil {
			t.Fatal("repair released the Store lease before directory sync", other.release())
		}
		if fault {
			return syscall.EIO
		}
		confirmed = true
		return nil
	})
	checkFloor := func() {
		t.Helper()
		record, err := os.ReadFile(filepath.Join(records, fmt.Sprintf("%x", target)))
		if err != nil || !bytes.Equal(record, append([]byte{3, 0}, raw...)) {
			t.Fatal("repair changed the committed floor", err)
		}
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if err := RepairStage(config); !errors.Is(err, syscall.EIO) {
			t.Fatalf("repair attempt %d with directory sync failing: %v", attempt, err)
		}
		if _, err := os.Lstat(stage); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("stage still visible after unlink", err)
		}
		checkFloor()
	}
	fault = false
	if err := RepairStage(config); err != nil || !confirmed {
		t.Fatal("retry did not confirm the original unlink under the Store lease", err)
	}
	checkFloor()
}

// A stopped owner can inspect the same retained originals without a live
// Store's publication gate. Each reader needs an independent read position.
func TestStoppedRecordInspection(t *testing.T) {
	raw, _, network, profile, at := descriptorfixture.Fixed(3, 0x11)
	cfg := Config{Root: t.TempDir(), Network: network}
	store, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	other, key, _, _, _ := descriptorfixture.Fixed(3, 0x12)
	for _, proof := range [][]byte{raw, other} {
		if _, err := store.Publish(proof, profile, at, func() error { return nil }); err != nil {
			t.Fatal(errors.Join(err, store.Close()))
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(cfg.Root)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := acquireStoreLease(root)
	if err != nil {
		t.Fatal(errors.Join(err, root.Close()))
	}
	defer func() {
		if err := lease.release(); err != nil {
			t.Error(err)
		}
	}()
	c, err := retainStoreCustody(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.close(); !errors.Is(err, os.ErrClosed) {
			t.Error("lost pin close error", err)
		}
	}()
	floors := make(map[[32]byte]reachability.RetainedFloor)
	if err := restoreStoreFloors(c, network, floors, storeStageRefuse); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 8)
	for range cap(results) {
		go func() { results <- inspectStoreCustody(c, &lease, cfg.Root) }()
	}
	for range cap(results) {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	pin := c.files[storeTargetName(key)].file
	if err := pin.Close(); err != nil {
		t.Fatal(err)
	}
	// Windows reports GetFileType on an invalid handle. Compare with the
	// original file's own Stat failure, including the operation and path.
	_, statErr := pin.Stat()
	var want, got *os.PathError
	if !errors.As(statErr, &want) {
		t.Fatal("expected a closed pin Stat failure", statErr)
	}
	err = inspectStoreCustody(c, &lease, cfg.Root)
	if !errors.As(err, &got) || got.Op != want.Op || got.Path != want.Path || !errors.Is(got.Err, want.Err) {
		t.Fatalf("inspection returned %v, want original pin failure %v", err, statErr)
	}
}
