//go:build linux || darwin

package hosting

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
)

func hostingFixture(t *testing.T) (string, *counters.Reading, *time.Time) {
	t.Helper()
	now := time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC)
	reading := &counters.Reading{Boot: "boot-one", Interfaces: []counters.Interface{{Name: "eth0", Index: 2, Tx: 500, Rx: 800}}}
	root := filepath.Join(t.TempDir(), "hosting")
	policy := Policy{Provider: "declared fixture provider", Start: now.Add(-time.Hour), End: now.Add(time.Hour),
		Unit: "B", Quantity: 1000, Directions: "tx+rx", Interfaces: []string{"eth0"}, InitialUsedBytes: 100, LowWatermarkBytes: 100}
	if err := initializeHosting(root, policy, *reading, now); err != nil {
		t.Fatal(err)
	}
	return root, reading, &now
}

func openHostingFixture(t *testing.T, root string, reading *counters.Reading, now *time.Time) *Budget {
	t.Helper()
	owner, err := openHosting(root, func([]string) (counters.Reading, error) { return *reading, nil }, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	return owner
}

func TestHostingFreshSampleRefusesBackwardWallObservation(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	*now = now.Add(time.Second)
	reading.Interfaces[0].Tx++
	if _, err := owner.Observe(t.Context()); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(-time.Second)
	if _, err := owner.Observe(t.Context()); err == nil {
		t.Fatal("backward Hosting wall observation accepted")
	}
}

func TestReservationsShareOneDurablePeriod(t *testing.T) {
	root, reading, now := hostingFixture(t)
	first := openHostingFixture(t, root, reading, now)
	second := openHostingFixture(t, root, reading, now)
	held, err := first.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 100, Rx: 200}, Termination: Traffic{Tx: 10, Rx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 600}, Termination: Traffic{Rx: 100}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)}); err == nil {
		t.Fatal("another owner multiplied the host allowance")
	}
	other, err := second.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 220}, Termination: Traffic{Rx: 30}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	reading.Interfaces[0].Tx += 40
	reading.Interfaces[0].Rx += 60
	if err := held.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := held.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := second.Observe(t.Context())
	if err != nil || got.UsedBytes != 200 || got.ReservedBytes != 250 || got.RemainingBytes != 550 {
		t.Fatalf("shared accounting or exact release differs: %+v / %v", got, err)
	}
	if err := other.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(first.Close(), second.Close()); err != nil {
		t.Fatal(err)
	}
	reopened := openHostingFixture(t, root, reading, now)
	got, err = reopened.Observe(t.Context())
	if err != nil || got.UsedBytes != 200 || got.ReservedBytes != 0 || got.RemainingBytes != 800 {
		t.Fatalf("spent bytes changed after both owners exited: %+v / %v", got, err)
	}
}

func TestHostingReopenDoesNotRefundAbandonedWork(t *testing.T) {
	root, reading, now := hostingFixture(t)
	first := openHostingFixture(t, root, reading, now)
	if _, err := first.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 200}, Termination: Traffic{Rx: 100}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openHostingFixture(t, root, reading, now)
	got, err := reopened.Observe(t.Context())
	if err != nil || got.UsedBytes != 100 || got.ReservedBytes != 300 {
		t.Fatalf("restart refunded work: %+v / %v", got, err)
	}
	*now = now.Add(2 * time.Hour)
	got, err = reopened.Observe(t.Context())
	if err != nil || !got.Drain || got.ReservedBytes != 300 {
		t.Fatalf("period expiry reset accounting: %+v / %v", got, err)
	}
	if _, err := reopened.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 1}, Termination: Traffic{Rx: 1}, WorkUntil: now.Add(time.Second), HoldUntil: now.Add(time.Second)}); err == nil {
		t.Fatal("expired period admitted new work")
	}
}

func TestHostingStartsAnAlreadyExhaustedPeriodOnlyToDrain(t *testing.T) {
	now := time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC)
	reading := counters.Reading{Boot: "boot-one", Interfaces: []counters.Interface{{Name: "eth0", Index: 2, Tx: 500, Rx: 800}}}
	root := filepath.Join(t.TempDir(), "hosting")
	policy := Policy{Provider: "declared fixture provider", Start: now.Add(-time.Hour), End: now.Add(time.Hour),
		Unit: "B", Quantity: 1000, Directions: "tx+rx", Interfaces: []string{"eth0"}, InitialUsedBytes: 1000, LowWatermarkBytes: 100}
	if err := initializeHosting(root, policy, reading, now); err != nil {
		t.Fatalf("exhausted provider period must retain its drain floor: %v", err)
	}
	owner := openHostingFixture(t, root, &reading, &now)
	got, err := owner.Observe(t.Context())
	if err != nil || !got.Protect || !got.Drain || got.RemainingBytes != 0 {
		t.Fatalf("exhausted provider period must drain without a reset: %+v / %v", got, err)
	}
	if _, err := owner.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 1}, Termination: Traffic{Rx: 1}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)}); err == nil {
		t.Fatal("exhausted provider period admitted new work")
	}
}

func TestHostingLostCounterContinuityRefuses(t *testing.T) {
	for _, change := range []string{"boot", "interface", "tx", "rx", "clock"} {
		t.Run(change, func(t *testing.T) {
			root, reading, now := hostingFixture(t)
			owner := openHostingFixture(t, root, reading, now)
			switch change {
			case "boot":
				reading.Boot = "boot-two"
			case "interface":
				reading.Interfaces[0].Index++
			case "tx":
				reading.Interfaces[0].Tx--
			case "rx":
				reading.Interfaces[0].Rx--
			case "clock":
				*now = now.Add(-time.Second)
			}
			got, err := owner.Observe(t.Context())
			if err == nil || !got.Drain {
				t.Fatalf("unknown counter tail admitted: %+v / %v", got, err)
			}
		})
	}
}

func TestHostingCorruptStateIsNeverInitializedAgain(t *testing.T) {
	root, reading, now := hostingFixture(t)
	raw, err := os.ReadFile(filepath.Join(root, "budget.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "budget.json"), raw[:len(raw)/2], 0600); err != nil {
		t.Fatal(err)
	}
	if owner, err := openHosting(root, func([]string) (counters.Reading, error) { return *reading, nil }, func() time.Time { return *now }); err == nil {
		_ = owner.Close()
		t.Fatal("corrupt period reopened")
	}
	if err := initializeHosting(root, Policy{}, *reading, *now); err == nil {
		t.Fatal("existing corrupt period was reset")
	}
}

func TestHostingCancellationPreventsReservation(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := owner.Reserve(canceled, ReservationRequest{Work: Traffic{Tx: 100}, Termination: Traffic{Rx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)}); err == nil {
		t.Fatal("canceled work admitted")
	}
	got, err := owner.Observe(t.Context())
	if err != nil || got.ReservedBytes != 0 {
		t.Fatalf("cancellation changed reserve: %+v / %v", got, err)
	}
}

func TestHostingCanceledReleaseRetriesOnlyBeforeMutation(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	first, err := owner.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 100}, Termination: Traffic{Rx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	other, err := owner.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 50}, Termination: Traffic{Rx: 10}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := first.Release(canceled); err == nil {
		t.Fatal("canceled release mutated the reservation")
	}
	reading.Interfaces[0].Tx += 40
	start := make(chan struct{})
	errs := make(chan error, 2)
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			errs <- first.Release(t.Context())
		}()
	}
	close(start)
	group.Wait()
	close(errs)
	for releaseErr := range errs {
		if releaseErr != nil {
			t.Fatalf("live retry after pre-mutation cancellation = %v", releaseErr)
		}
	}
	if err := first.Release(t.Context()); err != nil {
		t.Fatalf("repeated release = %v", err)
	}
	got, err := owner.Observe(t.Context())
	if err != nil || got.UsedBytes != 140 || got.ReservedBytes != 60 {
		t.Fatalf("retry changed observed traffic or another reservation: %+v / %v", got, err)
	}
	if err := other.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestHostingReleaseAfterCallbackRefusalStaysUnresolved(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	first, err := owner.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 100}, Termination: Traffic{Rx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	other, err := owner.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 50}, Termination: Traffic{Rx: 10}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	first.workBytes = 1000
	if err := first.Release(t.Context()); err == nil {
		t.Fatal("callback refusal released a reservation")
	}
	if err := first.Release(t.Context()); err == nil {
		t.Fatal("callback refusal retried a potentially committed release")
	}
	got, err := owner.Observe(t.Context())
	if err != nil || got.ReservedBytes != 180 {
		t.Fatalf("callback refusal refunded capacity: %+v / %v", got, err)
	}
	if err := other.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestHostingReleaseAfterPersistenceFailureStaysUnresolved(t *testing.T) {
	root, reading, now := hostingFixture(t)
	state := filepath.Join(root, "budget.json")
	saved := state + ".saved"
	fault := false
	owner, err := openHosting(root, func([]string) (counters.Reading, error) {
		if fault {
			fault = false
			if err := os.Rename(state, saved); err != nil {
				return counters.Reading{}, err
			}
			if err := os.Mkdir(state, 0o700); err != nil {
				return counters.Reading{}, err
			}
		}
		return *reading, nil
	}, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	first, err := owner.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 100}, Termination: Traffic{Rx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	other, err := owner.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 50}, Termination: Traffic{Rx: 10}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	fault = true
	if err = first.Release(t.Context()); err == nil {
		t.Fatal("post-callback persistence failure reported success")
	}
	firstErr := err
	if !first.released {
		t.Fatal("post-callback persistence failure left the handle retryable")
	}
	if err = os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(saved, state); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(root, "budget.pending")); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err = first.Release(t.Context()); err != firstErr {
		t.Fatalf("persistence failure retried after filesystem recovery = %v, want cached %v", err, firstErr)
	}
	got, err := owner.Observe(t.Context())
	if err != nil || got.ReservedBytes != 180 {
		t.Fatalf("persistence failure refunded a reservation: %+v / %v", got, err)
	}
	if err = other.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestObservationRollbackDuringMeasurementRefusesCapacity(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	owner.measure = func([]string) (counters.Reading, error) { *now = now.Add(-time.Second); return *reading, nil }
	view, err := owner.Observe(t.Context())
	if err == nil || !view.Protect || !view.Drain {
		t.Fatal("rollback returned usable observation", view, err)
	}
}

func TestCopiedBudgetSharesClosedLifecycle(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	independent := openHostingFixture(t, root, reading, now)
	copied := *owner
	if err := copied.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Observe(t.Context()); err == nil {
		t.Fatal("copy did not close shared owner")
	}
	if _, err := independent.Observe(t.Context()); err != nil {
		t.Fatal("copy closed independent owner", err)
	}
}

func TestForeignAndPendingStateRefusedWithoutMutation(t *testing.T) {
	for _, file := range []string{"budget.pending", "budget.pin", "budget.lock", "budget.json"} {
		t.Run(file, func(t *testing.T) {
			root, reading, now := hostingFixture(t)
			path := filepath.Join(root, file)
			if file == "budget.pending" {
				if err := os.WriteFile(path, []byte("interrupted"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("outside", path); err != nil {
					t.Fatal(err)
				}
			}
			if b, err := openHosting(root, func([]string) (counters.Reading, error) { return *reading, nil }, func() time.Time { return *now }); err == nil {
				b.Close()
				t.Fatal("ambiguous state opened")
			}
		})
	}
	root, reading, now := hostingFixture(t)
	for _, file := range []string{"pin", "lock", "json"} {
		if err := os.Rename(filepath.Join(root, "budget."+file), filepath.Join(root, "period."+file)); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := openHosting(root, func([]string) (counters.Reading, error) { return *reading, nil }, func() time.Time { return *now }); err == nil {
		b.Close()
		t.Fatal("legacy root opened")
	}
	if _, err := os.Stat(filepath.Join(root, "budget.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("foreign root changed")
	}
}
