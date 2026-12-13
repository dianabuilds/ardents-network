package state

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestQueuedRuntimeCancellation(t *testing.T) {
	for _, scenario := range []string{"sole waiter", "live neighbor", "already admitted"} {
		t.Run(scenario, func(t *testing.T) {
			owner, raw := closedProfileStoreFixture(t)
			if _, err := owner.AcceptClosedProfile(raw); err != nil {
				t.Fatal(err)
			}
			original, err := owner.CurrentRuntimeWitness()
			if err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				first, second := make(chan struct{}), make(chan struct{})
				clock := owner.config.observe
				reads := 0
				owner.config.observe = func() time.Time {
					reads++
					switch reads {
					case 1:
						<-first
					case 2:
						<-second
					}
					return clock()
				}

				observe := func(ctx context.Context) <-chan error {
					done := make(chan error, 1)
					go func() {
						witness, err := owner.currentRuntimeWitness(ctx)
						if err == nil && !witness.SameOriginal(original) {
							err = errors.New("observation replaced the original witness")
						}
						done <- err
					}()
					synctest.Wait()
					return done
				}
				leader := observe(t.Context())
				caller, cancel := context.WithCancel(t.Context())
				defer cancel()
				request := observe(caller)
				var neighbor <-chan error
				if scenario == "live neighbor" {
					neighbor = observe(t.Context())
				}
				if owner.pendingRead == nil || reads != 1 {
					t.Fatal("request did not queue behind the held observation")
				}
				if scenario == "already admitted" {
					close(first)
					synctest.Wait()
				}
				cancel()
				synctest.Wait()
				if scenario == "already admitted" {
					if reads != 2 || len(request) != 0 {
						t.Error("admitted caller did not join its physical observation")
					}
					if owner.mu.TryLock() {
						owner.mu.Unlock()
						t.Error("admitted caller released the State close fence")
					}
					close(second)
					if err := <-request; err != nil {
						t.Error(err)
					}
				} else {
					select {
					case err := <-request:
						if !errors.Is(err, context.Canceled) {
							t.Errorf("queued caller returned %v", err)
						}
					default:
						t.Error("queued caller still waiting after cancellation")
					}
					if reads != 1 || (owner.pendingRead != nil) != (neighbor != nil) {
						t.Error("pending round does not match remaining demand")
					}
					close(first)
					close(second)
				}
				if err := <-leader; err != nil {
					t.Error(err)
				}
				if neighbor != nil {
					if err := <-neighbor; err != nil {
						t.Error(err)
					}
				}
				synctest.Wait()
				want := 2
				if scenario == "sole waiter" {
					want = 1
				}
				if reads != want {
					t.Errorf("physical observations = %d, want %d", reads, want)
				}
			})
		})
	}
}

// Signal when the observation has passed PermitWork and obtained its
// cancellation channel. The writer cannot finish until the test releases it.
type runtimeCaller struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (c *runtimeCaller) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestRuntimeCancellationBeforeStateRead(t *testing.T) {
	for _, scenario := range []string{"source commit", "waiting writer with live neighbor"} {
		t.Run(scenario, func(t *testing.T) {
			owner, raw := closedProfileStoreFixture(t)
			if _, err := owner.AcceptClosedProfile(raw); err != nil {
				t.Fatal(err)
			}
			next, expired, err := proposeSourceCycle(owner.distribution, owner.config.clock(), [32]byte{1})
			if err != nil || expired {
				t.Fatalf("propose Source cycle: expired=%v err=%v", expired, err)
			}
			clock := owner.config.observe
			reads := 0
			owner.config.observe = func() time.Time {
				reads++
				if !owner.distribution.CycleActive {
					t.Error("observation overtook Source commit")
				}
				return clock()
			}
			pending := scenario == "waiting writer with live neighbor"
			if pending {
				owner.mu.RLock()
			}
			held, release := make(chan struct{}), make(chan struct{})
			committed := make(chan error, 1)
			go func() {
				owner.mu.Lock()
				defer owner.mu.Unlock()
				committed <- owner.commitDistributionWithControl(next, func(name string, data []byte) error {
					close(held)
					<-release
					return owner.storage.CommitControl(name, data)
				})
			}()
			if pending {
				// Prove the writer is queued behind the original read, before it
				// has entered the commit callback.
				for owner.mu.TryRLock() {
					owner.mu.RUnlock()
					runtime.Gosched()
				}
			} else {
				<-held
			}

			observe := func(ctx context.Context) <-chan error {
				c := &runtimeCaller{Context: ctx, entered: make(chan struct{})}
				result := make(chan error, 1)
				go func() { _, err := owner.CurrentRuntimeContext(c); result <- err }()
				<-c.entered
				return result
			}
			ctx, cancel := context.WithCancel(t.Context())
			request := observe(ctx)
			var neighbor <-chan error
			if pending {
				neighbor = observe(t.Context())
			}
			cancel()
			select {
			case err := <-request:
				if err != context.Canceled {
					t.Errorf("withdrawal: %v", err)
				}
				request = nil
			case <-time.After(time.Second):
				t.Error("canceled observation waited for the State writer")
			}
			if pending {
				owner.mu.RUnlock()
				<-held
			}
			if len(neighbor) != 0 {
				t.Error("live caller returned before publication")
			}
			close(release)
			if err := <-committed; err != nil {
				t.Error(err)
			}
			if request != nil {
				<-request
			}
			want := 0
			if neighbor != nil {
				want++
				if err := <-neighbor; err != nil {
					t.Error(err)
				}
			}
			owner.mu.Lock()
			defer owner.mu.Unlock()
			if reads != want || owner.readingProfile || owner.pendingRead != nil {
				t.Errorf("observations=%d want %d, active=%v queued=%v", reads, want, owner.readingProfile, owner.pendingRead != nil)
			}
		})
	}
}
