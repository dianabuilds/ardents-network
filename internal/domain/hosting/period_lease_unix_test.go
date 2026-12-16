//go:build linux || darwin

package hosting

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// The exclusive root lease is a Unix-family flock fence. Each acquire opens the
// lock file anew, so a second acquire is a distinct open file description and
// cannot take the exclusive lock while the first holds it; releasing the first
// makes the fence available again. This exercises the same guarantee on Linux
// and macOS (BSD flock per-open-file-description semantics) on the native
// temporary filesystem.
func TestHostingLeaseIsExclusiveAcrossOpens(t *testing.T) {
	rootPath, _, _ := hostingFixture(t)
	root, err := openHostingRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx := t.Context()
	first, err := acquireHostingLease(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if second, err := acquireHostingLease(short, root); err == nil {
		_ = second.close()
		t.Fatal("contended lease acquired while the exclusive lock was held")
	}
	if err := first.close(); err != nil {
		t.Fatal(err)
	}
	third, err := acquireHostingLease(ctx, root)
	if err != nil {
		t.Fatalf("lease unavailable after release: %v", err)
	}
	if err := third.close(); err != nil {
		t.Fatal(err)
	}
}

func TestJoinedReservationRetainsHandleAcrossLeaseTimeout(t *testing.T) {
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	held, err := owner.Reserve(t.Context(), confirmationRequest(*now, 110))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Reserve(t.Context(), confirmationRequest(*now, 50)); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireHostingLease(t.Context(), owner.root)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		// Real nonblocking flock on a separate open file description. Only
		// the retry timers and their original deadline use the virtual clock.
		start := time.Now()
		if err := held.ReleaseJoined(); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 5*time.Second {
			t.Fatalf("permanently busy lease: %v after %v", err, time.Since(start))
		}
		done := make(chan error, 1)
		go func() { done <- held.ReleaseJoined() }()
		time.Sleep(1500 * time.Millisecond)
		synctest.Wait()
		state, err := readCommittedHostingState(owner.root)
		if err != nil || state.Reserved != 180 {
			t.Fatalf("contended attempt changed reserve: %d, %v", state.Reserved, err)
		}
		if err := lock.close(); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if err := held.ReleaseJoined(); err != nil {
			t.Fatal(err)
		}
	})
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	view, err := openHostingFixture(t, root, reading, now).Observe(t.Context())
	if err != nil || view.ReservedBytes != 60 {
		t.Fatalf("reopened foreign reserve: %d, %v", view.ReservedBytes, err)
	}
}

// Independent handles start at the same instant. With a one millisecond
// critical section the full cohort fits within a single lease wait.
func TestHostingSynchronizedPeriodTransactions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root, reading, now := hostingFixture(t)
		const n = 64
		done := make(chan error, n)
		start := make(chan struct{})
		for range n {
			b := openHostingFixture(t, root, reading, now)
			go func() {
				<-start
				_, _, err := b.transact(t.Context(), 0, func(*checkedPeriod, time.Time) error {
					time.Sleep(time.Millisecond)
					return nil
				})
				done <- err
			}()
		}
		began := time.Now()
		close(start)
		failed := 0
		for range n {
			if err := <-done; err != nil {
				failed++
			}
		}
		if failed != 0 || time.Since(began) >= time.Second {
			t.Fatalf("failed %d/%d after %v", failed, n, time.Since(began))
		}
	})
}

func TestHostingQueueCancellationAndRetirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root, reading, now := hostingFixture(t)
		first := openHostingFixture(t, root, reading, now)
		second := openHostingFixture(t, root, reading, now)
		held, err := acquireTransactionLease(t.Context(), first.root)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { _, err := second.Observe(ctx); done <- err }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		// A canceled waiter must not consume the turn or unlock its predecessor.
		if next, err := acquireTransactionLease(t.Context(), second.root); err != errLeaseWait || next != nil {
			t.Fatal("expected bounded wait before journal access", err)
		}
		if err := held.close(); err != nil {
			t.Fatal(err)
		}
		if _, err := second.Observe(t.Context()); err != nil {
			t.Fatal(err)
		}
		periodQueues.Lock()
		defer periodQueues.Unlock()
		if len(periodQueues.active) != 0 {
			t.Fatal("retained idle period queues")
		}
	})
}
