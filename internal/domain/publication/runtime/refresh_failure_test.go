package runtime

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// These fixtures supply no registered slot, accepting owner or worker. The real
// scheduler, watcher, stop and Close run over them; a scenario supplies only
// the result of the scheduler's Refresh call. The absent owners leave their
// joined-cleanup notices in every terminal result.
var absentRefreshOwnerNotices = []error{
	errors.New("publisher Responder scope did not join"),
	errors.New("original Publisher Prefix cleanup did not join"),
	errors.New("publisher Source scope did not join"),
}

// newScheduledRefreshPublisher retains no pair or physical owner. join stops
// and joins a Publisher that an assertion left running.
func newScheduledRefreshPublisher() (*Publisher, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	physicalContext, cancelPhysical := context.WithCancel(ctx)
	p := &Publisher{ctx: ctx, cancel: cancel, physicalContext: physicalContext, cancelPhysical: cancelPhysical,
		watcherDone: make(chan struct{}), schedulerDone: make(chan struct{}), wake: make(chan struct{}, 1), retirement: make(chan struct{}),
		stopLifetime: func() bool { return true }, stopOperation: func() bool { return true }}
	p.self = p
	return p, func() {
		cancel()
		<-p.watcherDone
		<-p.schedulerDone
	}
}

// unregisteredPair is a pair whose registration was never published.
func unregisteredPair(parent context.Context) *registrationPair {
	ctx, cancel := context.WithCancel(parent)
	return &registrationPair{ctx: ctx, cancel: cancel, stopCaller: func() bool { return true }}
}

// failureLeaves lists every leaf cause of a joined or wrapped result.
func failureLeaves(err error) []error {
	switch err := err.(type) {
	case interface{ Unwrap() []error }:
		var leaves []error
		for _, branch := range err.Unwrap() {
			leaves = append(leaves, failureLeaves(branch)...)
		}
		return leaves
	case interface{ Unwrap() error }:
		if cause := err.Unwrap(); cause != nil {
			return failureLeaves(cause)
		}
	}
	return []error{err}
}

// requireCauses fails for a leaf outside the expected causes and counts how
// often an exact cause is retained.
func requireCauses(t *testing.T, result error, expected ...error) map[error]int {
	t.Helper()
	counts := make(map[error]int)
	for _, leaf := range failureLeaves(result) {
		known := false
		for _, cause := range expected {
			if leaf == cause || leaf != nil && cause != nil && leaf.Error() == cause.Error() {
				counts[cause]++
				known = true
				break
			}
		}
		if !known {
			t.Errorf("unexpected failure leaf %v in %v", leaf, result)
		}
	}
	return counts
}

// The scheduler's Refresh has no explicit caller. Its exact failure reaches
// Close whether the flight stopped the Publisher itself or the scheduler
// stopped it after the result, beside an independent physical cleanup failure.
func TestScheduledRefreshFailureReachesCloseInEitherStopOrder(t *testing.T) {
	for _, order := range []string{"refresh-stopped-first", "scheduler-stopped-after-error"} {
		t.Run(order, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, join := newScheduledRefreshPublisher()
				defer join()
				cause := errors.New("original automatic Refresh failure")
				physical := errors.New("original registration cleanup failed")
				current := unregisteredPair(p.ctx)
				current.firstACK, current.cutoff = time.Now(), time.Now().Add(10*time.Minute)
				// This pair's registration cleanup already joined with a failure.
				current.closeOnce.Do(func() { current.cleanupErr = physical })
				p.current = current
				var refreshes atomic.Int32
				go p.watch()
				go p.schedule(func(context.Context) (string, error) {
					refreshes.Add(1)
					if order == "refresh-stopped-first" {
						// The flight's own failure stopped this Publisher before it returned.
						p.stopFlight()
					}
					return "", cause
				})
				// Each order stops through its own owner. An explicit Close that
				// raced ahead of the scheduler's own record would be a third stop.
				<-p.schedulerDone
				result := p.Close()
				if counts := requireCauses(t, result, append([]error{cause, physical}, absentRefreshOwnerNotices...)...); counts[cause] != 1 || counts[physical] != 1 {
					t.Fatalf("Close retained Refresh failure %d times and physical cleanup failure %d times: %v", counts[cause], counts[physical], result)
				}
				if cleanup, joined := p.CleanupResult(); !joined || !errors.Is(cleanup, physical) || errors.Is(cleanup, cause) {
					t.Fatal("cleanup receipt did not separate physical cleanup from the Refresh failure", cleanup, joined)
				}
				if repeated := p.Close(); repeated != result {
					t.Fatal("repeated Close changed the terminal result", repeated, result)
				}
				p.wake <- struct{}{}
				synctest.Wait()
				if refreshes.Load() != 1 {
					t.Fatal("stopped Publisher started another Refresh", refreshes.Load())
				}
			})
		})
	}
}

// A stop that does not come from the scheduler's Refresh owns its own
// cancellation: an explicit Close during a Refresh whose flight then fails
// through its own stop, and an idle Publisher, both stop without a Refresh
// failure. A candidate whose individual Refresh ended before its Receipt
// leaves the prior pair accepting until its original cutoff and causes no
// further REGISTER.
func TestScheduledRefreshStopWithoutRefreshFailure(t *testing.T) {
	for _, scenario := range []string{"external-stop-during-refresh", "retired-candidate-keeps-prior-pair", "idle-stop"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, join := newScheduledRefreshPublisher()
				defer join()
				now := time.Now()
				var refreshes atomic.Int32
				var wantRefreshes int32
				var keepCurrent, keepCandidate *registrationPair
				refresh := func(context.Context) (string, error) {
					refreshes.Add(1)
					return "", errors.New("no automatic Refresh is due")
				}
				entered, release := make(chan struct{}), make(chan struct{})
				if scenario == "external-stop-during-refresh" {
					current := unregisteredPair(p.ctx)
					current.firstACK, current.cutoff = now, now.Add(10*time.Minute)
					p.current = current
					wantRefreshes = 1
					refresh = func(ctx context.Context) (string, error) {
						refreshes.Add(1)
						close(entered)
						<-release
						// The flight fails through its own stop after the external one.
						p.stopFlight()
						return "", ctx.Err()
					}
				}
				if scenario == "retired-candidate-keeps-prior-pair" {
					current, candidate := unregisteredPair(p.ctx), unregisteredPair(p.ctx)
					current.firstACK, current.cutoff = now, now.Add(time.Minute)
					// The flight's preparation refused this candidate after its
					// REGISTER; its spent revision stays pending and retired.
					candidate.retired = true
					p.current, p.pending, p.revision = current, candidate, 2
					keepCurrent, keepCandidate = current, candidate
				}
				retained := func() bool {
					p.mu.Lock()
					defer p.mu.Unlock()
					// The prior pair keeps its acknowledgement and original cutoff;
					// the spent candidate stays retired and no revision is drawn.
					return !p.closed && p.failure == nil && p.current == keepCurrent && keepCurrent.firstACK.Equal(now) &&
						keepCurrent.cutoff.Equal(now.Add(time.Minute)) && p.pending == keepCandidate && keepCandidate.retired &&
						keepCandidate.registration == nil && p.revision == 2 && !p.flight
				}
				go p.watch()
				go p.schedule(refresh)
				var result error
				if scenario == "external-stop-during-refresh" {
					<-entered
					closed := make(chan error, 1)
					go func() { closed <- p.Close() }()
					synctest.Wait()
					select {
					case err := <-closed:
						t.Fatal("Close returned before the in-flight Refresh joined", err)
					default:
					}
					close(release)
					result = <-closed
				} else if scenario == "retired-candidate-keeps-prior-pair" {
					synctest.Wait()
					if !retained() {
						t.Fatal("retired candidate changed its prior pair or drew a new revision")
					}
					time.Sleep(50 * time.Second)
					synctest.Wait()
					if !retained() {
						t.Fatal("waiting prior pair changed before its cutoff or drew a new revision")
					}
					time.Sleep(20 * time.Second)
					<-p.schedulerDone
					closed := make(chan error, 1)
					go func() { closed <- p.Close() }()
					result = <-closed
				} else {
					synctest.Wait()
					result = p.Close()
				}
				if refreshes.Load() != wantRefreshes || errors.Is(result, context.Canceled) {
					t.Fatal("stop without a Refresh failure scheduled work or retained a cancellation", refreshes.Load(), result)
				}
				p.mu.Lock()
				failure := p.failure
				p.mu.Unlock()
				if failure != nil {
					t.Fatal("stop without a Refresh failure retained one", failure)
				}
				if _, joined := p.CleanupResult(); !joined {
					t.Fatal("Close returned before physical cleanup joined")
				}
				requireCauses(t, result, absentRefreshOwnerNotices...)
			})
		})
	}
}

func TestRefreshRegistrationCannotExtendItsOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now().UTC()
		after := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
		var config Config
		config.Deadline = after(600)
		config.Duty.RecordValidUntil = after(1200)
		config.Duty.Epoch.ValidUntil = after(1200)
		credentialEnd := after(3600)
		check := func(ctx context.Context, credential, want time.Time) {
			t.Helper()
			if got := config.registrationEnd(ctx, credential); !got.Equal(want) {
				t.Fatalf("REGISTER ends at %v, want %v", got, want)
			}
		}
		check(t.Context(), credentialEnd, after(600))
		time.Sleep(300 * time.Second)
		check(t.Context(), credentialEnd, after(600))
		// Compare an independently longer configuration at the same instant.
		longer := config
		longer.Deadline = after(1200)
		if got := longer.registrationEnd(t.Context(), credentialEnd); !got.Equal(after(900)) {
			t.Fatal("registration class limit", got)
		}
		ctx, cancel := context.WithDeadline(t.Context(), after(510))
		defer cancel()
		check(ctx, credentialEnd, after(510))
		check(t.Context(), after(520), after(520))
		config.Duty.RecordValidUntil = after(530)
		check(t.Context(), credentialEnd, after(530))
		config.Duty.Epoch.ValidUntil = after(525)
		check(t.Context(), credentialEnd, after(525))
	})
}
