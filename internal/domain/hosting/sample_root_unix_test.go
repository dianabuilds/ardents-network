//go:build linux || darwin

package hosting

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
)

func periodFile(t *testing.T, root string) (os.FileInfo, []byte) {
	t.Helper()
	path := filepath.Join(root, periodStateFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return info, raw
}

func TestSampleRootCanceledWhileLeaseHeld(t *testing.T) {
	root, _, _ := hostingFixture(t)
	native, err := openHostingRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer native.Close()
	held, err := acquireHostingLease(t.Context(), native)
	if err != nil {
		t.Fatal(err)
	}
	defer held.close()
	before, raw := periodFile(t, root)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var result SampleResult
		var sampleErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			result, sampleErr = SampleRoot(ctx, root, time.Second)
		}()
		// The independent handle can only wait on the held kernel flock's
		// retry timer. Wait settles that attempt without advancing its clock.
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("SampleRoot returned before cancellation", sampleErr)
		default:
		}
		canceledAt := time.Now()
		cancel()
		<-done // Advance virtual time only if the caller is still blocked.
		if result != (SampleResult{}) || !errors.Is(sampleErr, context.Canceled) || !time.Now().Equal(canceledAt) {
			t.Fatalf("with flock held, SampleRoot = %+v, %v after %v", result, sampleErr, time.Since(canceledAt))
		}
	})
	after, current := periodFile(t, root)
	if !os.SameFile(before, after) || !bytes.Equal(raw, current) {
		t.Fatal("cancellation changed the journal")
	}
}

func TestSampleRootRefreshesOnlyStalePeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "period")
		now := time.Now().UTC()
		name := "lo"
		if runtime.GOOS == "darwin" {
			name = "lo0"
		}
		policy := Policy{Provider: "test", Start: now.Add(-time.Minute), End: now.Add(time.Hour),
			Unit: "GiB", Quantity: 1, Directions: "tx+rx", Interfaces: []string{name}, LowWatermarkBytes: 10}
		if err := Initialize(root, policy); err != nil {
			t.Fatal(err)
		}
		checkSample := func(want time.Time) {
			t.Helper()
			result, err := SampleRoot(t.Context(), root, time.Second)
			if err != nil || !result.Sampled || result.CloseFailed || !result.Snapshot.ObservedAt().Equal(want) {
				t.Fatalf("SampleRoot = %+v, %v, want observation at %v", result, err, want)
			}
		}
		checkJournal := func(original os.FileInfo, raw []byte) {
			t.Helper()
			current, body := periodFile(t, root)
			if !os.SameFile(original, current) || !bytes.Equal(raw, body) {
				t.Fatal("sample changed confirmed journal")
			}
		}
		before, raw := periodFile(t, root)
		for range 2 {
			time.Sleep(100 * time.Millisecond)
			checkSample(now)
			checkJournal(before, raw)
		}
		time.Sleep(time.Second)
		refreshedAt := time.Now().UTC()
		checkSample(refreshedAt)
		after, refreshed := periodFile(t, root)
		if os.SameFile(before, after) || bytes.Equal(raw, refreshed) {
			t.Fatal("stale sample did not replace the journal")
		}
		time.Sleep(100 * time.Millisecond)
		checkSample(refreshedAt)
		checkJournal(after, refreshed)
		// Runtime startup still observes and commits even a recent period.
		startup, err := Open(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := startup.Close(); err != nil {
			t.Fatal(err)
		}
		started, observed := periodFile(t, root)
		if os.SameFile(after, started) || bytes.Equal(refreshed, observed) {
			t.Fatal("Open skipped startup observation")
		}
		checkSample(time.Now().UTC())
		if err := os.WriteFile(filepath.Join(root, periodPendingFile), []byte("pending"), 0600); err != nil {
			t.Fatal(err)
		}
		if result, err := SampleRoot(t.Context(), root, time.Second); result != (SampleResult{}) || !errors.Is(err, ErrUncertain) {
			t.Fatal("unconfirmed journal", result, err)
		}
		checkJournal(started, observed)
	})
}

func TestSampleCancellationAtStaleRefresh(t *testing.T) {
	for _, stage := range []string{"measurement", "pending sync"} {
		t.Run(stage, func(t *testing.T) {
			root, reading, now := hostingFixture(t)
			owner := openHostingFixture(t, root, reading, now)
			before, raw := periodFile(t, root)
			*now = now.Add(2 * time.Second)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if stage == "measurement" {
				owner.measure = func([]string) (counters.Reading, error) {
					cancel()
					return *reading, nil
				}
			} else {
				owner.syncFile = func(file *os.File) error {
					if filepath.Base(file.Name()) == periodPendingFile {
						cancel()
					}
					return file.Sync()
				}
			}
			if sample, err := owner.Sample(ctx, time.Second); sample != (Snapshot{}) || !errors.Is(err, context.Canceled) {
				t.Fatal("canceled sample", sample, err)
			}
			after, body := periodFile(t, root)
			if stage == "measurement" {
				if !os.SameFile(before, after) || !bytes.Equal(raw, body) {
					t.Fatal("sample began a commit after cancellation during measurement")
				}
			} else {
				state, err := owner.readState(true)
				if err != nil || !state.Observed.Equal(*now) || os.SameFile(before, after) {
					t.Fatal("cancellation interrupted started commit", err)
				}
			}
		})
	}
}
