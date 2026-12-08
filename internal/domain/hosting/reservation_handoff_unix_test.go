//go:build linux || darwin

package hosting

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestCanceledReservationHandoffWaitsForJournalLease(t *testing.T) {
	for _, kind := range []string{"new", "additional"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				root, reading, now := hostingFixture(t)
				owner := openHostingFixture(t, root, reading, now)
				original, err := owner.Reserve(t.Context(), confirmationRequest(*now, 110))
				if err != nil {
					t.Fatal(err)
				}

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				lockReleased := make(chan error, 1)
				owner.now = func() time.Time {
					if ctx.Err() == nil && len(owner.gate) != 0 {
						// The handoff clock runs after the transaction has
						// confirmed the write and returned its lease and gate.
						state, err := readCommittedHostingState(owner.root)
						if err != nil || state.Reserved != 170 {
							t.Fatalf("before cancellation: reserved=%d, err=%v", state.Reserved, err)
						}
						lease, err := acquireHostingLease(t.Context(), owner.root)
						if err != nil {
							t.Fatalf("independent lease after commit: %v", err)
						}
						// Use a separate open file description and the real
						// filesystem. Only the waiting timers are virtual.
						go func() {
							time.Sleep(1500 * time.Millisecond)
							lockReleased <- lease.close()
						}()
						cancel()
					}
					return *now
				}
				start := time.Now()
				var unpublished *Reservation
				if kind == "additional" {
					unpublished, err = owner.ReserveAdditionalJoint(ctx, original,
						AdditionalReservationRequest{Work: JointTraffic{Tx: 50, Total: 50}})
				} else {
					unpublished, err = owner.Reserve(ctx, confirmationRequest(*now, 40))
				}
				elapsed := time.Since(start)
				if unpublished != nil || !errors.Is(err, context.Canceled) {
					t.Fatalf("handoff after committed cancellation: %v, %v", unpublished, err)
				}
				if errors.Is(err, context.DeadlineExceeded) || (kind == "new") != errors.Is(err, ErrCapacity) ||
					elapsed <= time.Second || elapsed > 5*time.Second {
					t.Errorf("handoff after transient contention: elapsed=%v, err=%v", elapsed, err)
				}
				if err := <-lockReleased; err != nil {
					t.Fatal(err)
				}

				reader := openHostingFixture(t, root, reading, now)
				after, err := reader.Observe(t.Context())
				if err != nil || after.ReservedBytes != 120 || after.UsedBytes != 100 {
					t.Errorf("after canceled 50-byte reservation: %+v, %v", after, err)
				}
				next, err := reader.Reserve(t.Context(), confirmationRequest(*now, 640))
				if err != nil || next == nil {
					t.Errorf("next 650-byte reservation: %v, %v", next, err)
				}
				for range 2 {
					if err := original.Release(t.Context()); err != nil {
						t.Errorf("release of original reservation: %v", err)
					}
				}
				if next != nil {
					remaining, err := reader.Observe(t.Context())
					if err != nil || remaining.ReservedBytes != 650 {
						t.Errorf("after releasing original twice: %+v, %v", remaining, err)
					}
					if err := next.Release(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				if err := errors.Join(reader.Close(), owner.Close()); err != nil {
					t.Fatal(err)
				}
				reopened := openHostingFixture(t, root, reading, now)
				persisted, err := reopened.Observe(t.Context())
				if err != nil || persisted.ReservedBytes != 0 || persisted.UsedBytes != 100 {
					t.Errorf("reopened journal: %+v, %v", persisted, err)
				}
				t.Logf("handoff elapsed=%v, reserved after cancellation=%d, reopened reserved=%d used=%d",
					elapsed, after.ReservedBytes, persisted.ReservedBytes, persisted.UsedBytes)
			})
		})
	}
}
