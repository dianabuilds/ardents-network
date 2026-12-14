//go:build linux || darwin

package hosting

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
)

func TestAdditionalReservationKeepsOriginalTermination(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	original, err := b.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 300}, Termination: Traffic{Tx: 30}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(2 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	addition, err := b.ReserveAdditionalJoint(t.Context(), original, AdditionalReservationRequest{Work: JointTraffic{Tx: 200, Total: 200}})
	if err != nil {
		t.Fatal(err)
	}
	copyOriginal := *original
	if err := copyOriginal.Release(t.Context()); err == nil {
		t.Fatal("original release claimed completion while addition still borrows termination")
	}
	view, err := b.Observe(t.Context())
	if err != nil || view.ReservedBytes != 530 {
		t.Fatalf("early release returned retained capacity: %+v / %v", view, err)
	}
	if extra, err := b.ReserveAdditionalJoint(t.Context(), original, AdditionalReservationRequest{Work: JointTraffic{Tx: 1, Total: 1}}); err == nil {
		_ = extra.Release(t.Context())
		t.Fatal("sealed original admitted another addition")
	}
	copyAddition := *addition
	if err := addition.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := copyAddition.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	view, err = b.Observe(t.Context())
	if err != nil || view.ReservedBytes != 330 {
		t.Fatalf("addition returned original capacity: %+v / %v", view, err)
	}
	if err := original.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	view, err = b.Observe(t.Context())
	if err != nil || view.ReservedBytes != 0 {
		t.Fatalf("joined release retained capacity: %+v / %v", view, err)
	}
}

func TestAdditionalJointReservationCountsSharedWorkOnce(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	original, err := b.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 100, Rx: 100}, Termination: Traffic{Tx: 20, Rx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(2 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	before, err := b.Observe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	addition, err := b.ReserveAdditionalJoint(t.Context(), original, AdditionalReservationRequest{Work: JointTraffic{Tx: 50, Rx: 50, Total: 50}})
	if err != nil {
		t.Fatal(err)
	}
	view, err := b.Observe(t.Context())
	if err != nil || view.ReservedBytes != before.ReservedBytes+50 {
		t.Fatalf("joint reserve charged twice: before=%+v after=%+v / %v", before, view, err)
	}
	if err = addition.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	view, err = b.Observe(t.Context())
	if err != nil || view.ReservedBytes != before.ReservedBytes {
		t.Fatalf("joint return changed original: %+v / %v", view, err)
	}
	if err = original.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestJointCoverageCannotBorrowTerminationOrForeignOwner(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	measure := b.measure
	observations := 0
	b.measure = func(interfaces []string) (counters.Reading, error) {
		observations++
		return measure(interfaces)
	}
	deadline := now.Add(time.Minute)
	required := JointTraffic{Tx: 150, Rx: 150, Total: 150}
	request := ReservationRequest{Work: Traffic{Tx: 100}, Termination: Traffic{Tx: 200}, WorkUntil: deadline,
		HoldUntil: deadline.Add(time.Minute), RequiredWork: required}
	if original, err := b.Reserve(t.Context(), request); original != nil || !errors.Is(err, ErrCapacity) {
		t.Fatal("initial work borrowed termination coverage", err)
	}
	request.RequiredWork = JointTraffic{Tx: 100, Rx: 100, Total: 100}
	observations = 0
	original, err := b.Reserve(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Release(t.Context())
	if observations != 1 {
		t.Fatal("initial work coverage and reservation used separate observations", observations)
	}
	extra := AdditionalReservationRequest{Work: JointTraffic{Tx: 50, Rx: 50, Total: 50}, RequiredOriginalWork: required}
	if addition, err := b.ReserveAdditionalJoint(t.Context(), original, extra); addition != nil || !errors.Is(err, ErrCapacity) {
		t.Fatal("refill borrowed termination coverage", err)
	}
	extra.RequiredOriginalWork = request.RequiredWork
	other := openHostingFixture(t, root, reading, now)
	if addition, err := other.ReserveAdditionalJoint(t.Context(), original, extra); addition != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("foreign budget used original", err)
	}
	view, err := b.Observe(t.Context())
	if err != nil || view.ReservedBytes != 300 {
		t.Fatalf("coverage check changed reservation: %+v / %v", view, err)
	}
	observations = 0
	addition, err := b.ReserveAdditionalJoint(t.Context(), original, extra)
	if err != nil {
		t.Fatal("valid original work did not admit refill", err)
	}
	if err := addition.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if observations != 2 {
		t.Fatal("expected one observation for refill and one for its return", observations)
	}
}

func TestConcurrentAdditionalReservationsReturnOnlyOwnCapacity(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	original, err := b.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 100}, Termination: Traffic{Tx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(2 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		held *Reservation
		err  error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			h, e := b.ReserveAdditionalJoint(t.Context(), original, AdditionalReservationRequest{Work: JointTraffic{Tx: 50, Total: 50}})
			results <- result{h, e}
		}()
	}
	close(start)
	a, c := <-results, <-results
	if a.err != nil || c.err != nil {
		t.Fatalf("concurrent additions: %v / %v", a.err, c.err)
	}
	v, err := b.Observe(t.Context())
	if err != nil || v.ReservedBytes != 220 {
		t.Fatalf("double/omitted reserve: %+v / %v", v, err)
	}
	if err = a.held.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	v, err = b.Observe(t.Context())
	if err != nil || v.ReservedBytes != 170 {
		t.Fatalf("returned sibling: %+v / %v", v, err)
	}
	if err = c.held.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = original.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestAdditionalPostCommitCancellationReturnsOnlyAddition(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	original, err := b.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 100}, Termination: Traffic{Tx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(2 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b.now = func() time.Time {
		state, e := readCommittedHostingState(b.root)
		if e != nil {
			t.Fatal(e)
		}
		if state.Reserved == 170 {
			cancel()
		}
		return *now
	}
	addition, err := b.ReserveAdditionalJoint(ctx, original, AdditionalReservationRequest{Work: JointTraffic{Tx: 50, Total: 50}})
	if addition != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("late cancellation transferred: %v / %v", addition, err)
	}
	if errors.Is(err, ErrCapacity) {
		t.Fatalf("late cancellation reported a capacity refusal: %v", err)
	}
	v, err := b.Observe(t.Context())
	if err != nil || v.ReservedBytes != 120 {
		t.Fatalf("cleanup returned original: %+v / %v", v, err)
	}
	if err = original.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestAdditionalPostCommitOriginalReleasePreventsHandoff(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	original, err := b.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 100}, Termination: Traffic{Tx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(2 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	sealed := false
	b.now = func() time.Time {
		state, e := readCommittedHostingState(b.root)
		if e != nil {
			t.Fatal(e)
		}
		// Only the handoff clock runs outside the budget transaction. Releasing
		// from an in-transaction clock would reenter its gate, not model a caller.
		if !sealed && state.Reserved == 170 && len(b.gate) != 0 {
			sealed = true
			if e = original.Release(t.Context()); !errors.Is(e, ErrReservationInUse) {
				t.Fatalf("early original release: %v", e)
			}
		}
		return *now
	}
	addition, err := b.ReserveAdditionalJoint(t.Context(), original, AdditionalReservationRequest{Work: JointTraffic{Tx: 50, Total: 50}})
	if addition != nil || !errors.Is(err, ErrCapacity) || !sealed {
		t.Fatalf("sealed original transferred addition: %v / %v / %v", addition, err, sealed)
	}
	v, err := b.Observe(t.Context())
	if err != nil || v.ReservedBytes != 120 {
		t.Fatalf("late cleanup returned original coverage: %+v / %v", v, err)
	}
	if err = original.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	v, err = b.Observe(t.Context())
	if err != nil || v.ReservedBytes != 0 {
		t.Fatalf("joined original retained capacity: %+v / %v", v, err)
	}
}

func TestAdditionalUncertainReturnRetainsOriginalCoverage(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	original, err := b.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 100}, Termination: Traffic{Tx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(2 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	addition, err := b.ReserveAdditionalJoint(t.Context(), original, AdditionalReservationRequest{Work: JointTraffic{Tx: 50, Total: 50}})
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "budget.json")
	saved := state + ".saved"
	fault := true
	b.measure = func([]string) (counters.Reading, error) {
		if fault {
			fault = false
			if e := os.Rename(state, saved); e != nil {
				return counters.Reading{}, e
			}
			if e := os.Mkdir(state, 0700); e != nil {
				return counters.Reading{}, e
			}
		}
		return *reading, nil
	}
	first := addition.Release(t.Context())
	if first == nil {
		t.Fatal("uncertain refund reported success")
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
	if err = addition.Release(t.Context()); err != first {
		t.Fatalf("uncertain return retried: %v / %v", err, first)
	}
	if err = original.Release(t.Context()); !errors.Is(err, first) {
		t.Fatalf("original lost late failure: %v", err)
	}
	v, err := b.Observe(t.Context())
	if err != nil || v.ReservedBytes != 170 {
		t.Fatalf("uncertainty released coverage: %+v / %v", v, err)
	}
}

func TestAdditionalReservationRejectsForeignAndExpiredOriginal(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	other := openHostingFixture(t, root, reading, now)
	original, err := b.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 100}, Termination: Traffic{Tx: 20}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(2 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	defer original.Release(t.Context())
	if addition, err := other.ReserveAdditionalJoint(t.Context(), original, AdditionalReservationRequest{Work: JointTraffic{Tx: 10, Total: 10}}); err == nil {
		_ = addition.Release(t.Context())
		t.Fatal("another owner acquired original coverage")
	}
	*now = now.Add(time.Minute)
	if addition, err := b.ReserveAdditionalJoint(t.Context(), original, AdditionalReservationRequest{Work: JointTraffic{Tx: 10, Total: 10}}); err == nil {
		_ = addition.Release(t.Context())
		t.Fatal("addition renewed original work deadline")
	}
	view, err := b.Observe(t.Context())
	if err != nil || view.ReservedBytes != 120 {
		t.Fatalf("refusal changed retained capacity: %+v / %v", view, err)
	}
}

func TestSuccessorKeepsItsOwnWorkAndTerminationAfterOriginalJoin(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	firstEnd := now.Add(30 * time.Minute)
	nextEnd := firstEnd.Add(10 * time.Minute)
	first, err := owner.Reserve(t.Context(), ReservationRequest{Work: Traffic{Tx: 125}, Termination: Traffic{Tx: 25}, WorkUntil: firstEnd, HoldUntil: firstEnd.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	requireHeld := func(want uint64) {
		t.Helper()
		view, err := owner.Observe(t.Context())
		if err != nil || view.ReservedBytes != want {
			t.Fatalf("held %d, want %d: %v", view.ReservedBytes, want, err)
		}
	}
	*now = firstEnd.Add(-time.Second)
	if _, err := owner.ReserveAdditionalJoint(t.Context(), first, AdditionalReservationRequest{Work: JointTraffic{Tx: 1, Total: 1}, WorkUntil: nextEnd}); !errors.Is(err, ErrCapacity) {
		t.Fatal("byte addition crossed predecessor bound", err)
	}
	if _, err := owner.ReserveSuccessor(t.Context(), first, firstEnd, firstEnd.Add(30*time.Minute)); !errors.Is(err, ErrCapacity) {
		t.Fatal("termination outside provider period", err)
	}
	requireHeld(150)
	stage := func() *Reservation {
		t.Helper()
		next, err := owner.ReserveSuccessor(t.Context(), first, firstEnd, nextEnd)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	staged := stage()
	requireHeld(300)
	if _, err := owner.ReserveSuccessor(t.Context(), first, firstEnd, nextEnd); !errors.Is(err, ErrReservationInUse) {
		t.Fatal("stacked successor", err)
	}
	if err := staged.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	requireHeld(150)
	next := stage()
	*now = firstEnd.Add(time.Second)
	if err := first.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	requireHeld(150)
	extra, err := owner.ReserveAdditionalJoint(t.Context(), next, AdditionalReservationRequest{Work: JointTraffic{Tx: 1, Total: 1}, WorkUntil: nextEnd})
	if err != nil {
		t.Fatal("successor unavailable beyond original 1800 s", err)
	}
	if err := errors.Join(extra.ReleaseJoined(), next.ReleaseJoined(), first.ReleaseJoined()); err != nil {
		t.Fatal(err)
	}
	requireHeld(0)
}

func TestJointTopUpsStayBoundedAndKeepMeasuredUse(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	ctx := t.Context()
	original, err := b.Reserve(ctx, ReservationRequest{Work: Traffic{Tx: 300}, Termination: Traffic{Tx: 30}, WorkUntil: now.Add(time.Minute), HoldUntil: now.Add(2 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	var current *Reservation
	for i := range 32 {
		next, err := b.ReserveAdditionalJoint(ctx, original, AdditionalReservationRequest{Work: JointTraffic{Tx: 10, Rx: 10, Total: 10}})
		if err != nil {
			t.Fatal(err)
		}
		for range 4 {
			if err := next.ExtendJoint(ctx, 5); err != nil {
				t.Fatal(err)
			}
		}
		if err := next.ExtendJoint(ctx, 1000); !errors.Is(err, ErrCapacity) {
			t.Fatal("missing refusal", err)
		}
		reading.Interfaces[0].Tx++
		*now = now.Add(time.Second)
		view, err := b.Observe(ctx)
		if err != nil || view.ReservedBytes != uint64(330+30*min(2, i+1)) || original.borrowers != uint64(min(2, i+1)) {
			t.Fatal("unbounded topups", i, view, err)
		}
		if current != nil {
			if err := errors.Join(current.ReleaseJoined(), current.ReleaseJoined()); err != nil {
				t.Fatal(err)
			}
			if err := current.ExtendJoint(ctx, 1); !errors.Is(err, ErrUnavailable) {
				t.Fatal("retired addition accepted work", err)
			}
		}
		current = next
	}
	if err := errors.Join(current.ReturnThroughOriginal(), original.ReleaseJoined()); err != nil {
		t.Fatal(err)
	}
	view, err := b.Observe(ctx)
	if err != nil || view.ReservedBytes != 0 || view.UsedBytes != 132 {
		t.Fatal("observed use refunded or hold leaked", view, err)
	}
}
