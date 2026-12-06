package state

import (
	"context"
	"errors"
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
