//go:build linux || darwin

package hosting

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Fail only the chosen Sync. File creation, rename, readback and close still
// operate on the shared journal, including for an independently opened Budget.
func failPeriodSync(directory bool, failure error) func(*os.File) error {
	return func(file *os.File) error {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if info.IsDir() == directory {
			return failure
		}
		return file.Sync()
	}
}

func confirmationRequest(now time.Time, work uint64) ReservationRequest {
	end := now.Add(time.Minute)
	return ReservationRequest{Work: Traffic{Tx: work}, Termination: Traffic{Rx: 10}, WorkUntil: end, HoldUntil: end}
}

func TestSampleConfirmsRenamedStateAfterUncertainRelease(t *testing.T) {
	root, reading, now := hostingFixture(t)
	writer := openHostingFixture(t, root, reading, now)
	reader := openHostingFixture(t, root, reading, now)
	held, err := writer.Reserve(t.Context(), confirmationRequest(*now, 50))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Reserve(t.Context(), confirmationRequest(*now, 110)); err != nil {
		t.Fatal(err)
	}
	reading.Interfaces[0].Tx += 7
	// A deadline from directory Sync follows the visible refund. It cannot
	// authorize a retry, even though acquisition timeouts also wrap it.
	failure := context.DeadlineExceeded
	writer.syncFile = failPeriodSync(true, failure)
	reader.syncFile = failPeriodSync(true, failure)
	releaseErr := held.ReleaseJoined()
	if !errors.Is(releaseErr, ErrUncertain) || !errors.Is(releaseErr, failure) {
		t.Fatalf("Release = %v", releaseErr)
	}
	visible, err := readCommittedHostingState(writer.root)
	if err != nil || visible.Reserved != 120 || visible.Used != 107 {
		t.Fatalf("visible replacement = %+v, %v", visible, err)
	}
	if sample, err := reader.Sample(t.Context(), time.Second); sample != (Snapshot{}) || !errors.Is(err, ErrUncertain) || !errors.Is(err, failure) {
		t.Errorf("independent Sample during directory sync failure = %+v, %v", sample, err)
	}
	writer.syncFile, reader.syncFile = (*os.File).Sync, (*os.File).Sync
	if cause := context.Cause(writer.Uncertainty()); cause != releaseErr {
		t.Fatalf("first uncertainty = %v, want original Release result %v", cause, releaseErr)
	}
	if held, err := writer.Reserve(t.Context(), confirmationRequest(*now, 20)); held != nil || !errors.Is(err, failure) {
		t.Fatalf("new reservation after unconfirmed return = %v, %v", held, err)
	}
	if retry := held.ReleaseJoined(); retry != releaseErr {
		t.Fatalf("second Release = %v, want original %v", retry, releaseErr)
	}
	check := func(b *Budget) {
		t.Helper()
		sample, err := b.Sample(t.Context(), time.Second)
		if err != nil || sample.Observation().ReservedBytes != 120 || sample.Observation().UsedBytes != 107 {
			t.Fatalf("confirmed Sample = %+v, %v", sample, err)
		}
	}
	check(reader)
	check(openHostingFixture(t, root, reading, now))
}

func TestPendingFileSyncFailureSurvivesRequestsAndReopen(t *testing.T) {
	root, reading, now := hostingFixture(t)
	writer := openHostingFixture(t, root, reading, now)
	reader := openHostingFixture(t, root, reading, now)
	request := confirmationRequest(*now, 50)
	if _, err := writer.Reserve(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	readFile := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	committed := readFile(periodStateFile)
	failure := errors.New("pending file sync failed")
	writer.syncFile = failPeriodSync(false, failure)
	if held, err := writer.Reserve(t.Context(), request); held != nil || !errors.Is(err, ErrUncertain) || !errors.Is(err, failure) {
		t.Fatalf("Reserve during file sync failure = %v, %v", held, err)
	}
	pending := readFile(periodPendingFile)
	writer.syncFile = (*os.File).Sync
	if sample, err := reader.Sample(t.Context(), time.Second); sample != (Snapshot{}) || !errors.Is(err, ErrUncertain) {
		t.Errorf("independent Sample with pending = %+v, %v", sample, err)
	}
	if held, err := writer.Reserve(t.Context(), request); held != nil || !errors.Is(err, ErrUncertain) {
		t.Errorf("next Reserve with pending = %v, %v", held, err)
	}
	if view, err := reader.Observe(t.Context()); !view.Drain || !view.Protect || !errors.Is(err, ErrUncertain) {
		t.Errorf("Observe with pending = %+v, %v", view, err)
	}
	if b, err := Open(root); b != nil || !errors.Is(err, ErrUncertain) {
		t.Errorf("Open with pending = %v, %v", b, err)
	}
	if !bytes.Equal(committed, readFile(periodStateFile)) || !bytes.Equal(pending, readFile(periodPendingFile)) {
		t.Fatal("request changed the journal after the pending file failed to sync")
	}
}

func TestReopenRetainsReserveAfterDirectorySyncFailure(t *testing.T) {
	root, reading, now := hostingFixture(t)
	writer := openHostingFixture(t, root, reading, now)
	if _, err := writer.Reserve(t.Context(), confirmationRequest(*now, 50)); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("directory sync failed")
	writer.syncFile = failPeriodSync(true, failure)
	if held, err := writer.Reserve(t.Context(), confirmationRequest(*now, 110)); held != nil || !errors.Is(err, ErrUncertain) || !errors.Is(err, failure) {
		t.Fatalf("unconfirmed Reserve = %v, %v", held, err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openHostingFixture(t, root, reading, now)
	sample, err := reopened.Sample(t.Context(), time.Second)
	if err != nil || sample.Observation().ReservedBytes != 180 {
		t.Fatalf("reopened Sample = %+v, %v", sample, err)
	}
	// A 700-byte request would fit if reopening had refunded the lost handle.
	if held, err := reopened.Reserve(t.Context(), confirmationRequest(*now, 690)); held != nil || !errors.Is(err, ErrCapacity) {
		t.Fatalf("Reserve using unreturned capacity = %v, %v", held, err)
	}
}

func TestFailedWriteReadbackDeniesIndependentSampleAndReopen(t *testing.T) {
	root, reading, now := hostingFixture(t)
	writer := openHostingFixture(t, root, reading, now)
	reader := openHostingFixture(t, root, reading, now)
	writer.syncFile = func(file *os.File) error {
		if err := file.Sync(); err != nil {
			return err
		}
		info, err := file.Stat()
		if err != nil || !info.IsDir() {
			return err
		}
		// Truncate the visible replacement between directory sync and readback.
		if err := os.Truncate(filepath.Join(root, periodStateFile), 1); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	if held, err := writer.Reserve(t.Context(), confirmationRequest(*now, 50)); held != nil || !errors.Is(err, ErrUncertain) {
		t.Fatalf("Reserve with failed readback = %v, %v", held, err)
	}
	if sample, err := reader.Sample(t.Context(), time.Second); sample != (Snapshot{}) || err == nil {
		t.Fatalf("independent Sample with invalid journal = %+v, %v", sample, err)
	}
	if b, err := openHosting(root, reader.measure, reader.now); b != nil || err == nil {
		t.Fatalf("Open with invalid journal = %v, %v", b, err)
	}
}

func TestDirectoryChangeDuringReservationCommit(t *testing.T) {
	for _, kind := range []string{"initial", "additional"} {
		t.Run(kind, func(t *testing.T) {
			root, reading, now := hostingFixture(t)
			b := openHostingFixture(t, root, reading, now)
			ctx := t.Context()
			req := confirmationRequest(*now, 100)
			var parent *Reservation
			var err error
			if kind == "additional" {
				parent, err = b.Reserve(ctx, req)
				if err != nil {
					t.Fatal(err)
				}
			}
			changed := false
			b.syncFile = func(f *os.File) error {
				stat, e := f.Stat()
				if e != nil {
					return e
				}
				if stat.IsDir() && !changed {
					if e = os.Rename(root, root+".original"); e != nil {
						return e
					}
					if e = os.Mkdir(root, 0700); e != nil {
						return e
					}
					changed = true
				}
				return f.Sync()
			}
			var grant *Reservation
			if parent == nil {
				grant, err = b.Reserve(ctx, req)
			} else {
				grant, err = b.ReserveAdditionalJoint(ctx, parent, AdditionalReservationRequest{Work: JointTraffic{Tx: 10, Total: 10}})
			}
			if !changed || grant != nil || !errors.Is(err, ErrUnavailable) {
				t.Fatal(changed, grant, err)
			}
			if parent != nil {
				checkBoundCover(t, b, 110)
				if err = parent.ReleaseJoined(); err != nil {
					t.Fatal(err)
				}
			}
			checkBoundCover(t, b, 0)
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatal("replacement modified", err)
			}
		})
	}
}
