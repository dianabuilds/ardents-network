//go:build linux || darwin

package serving

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
)

// These barriers model only the supervisor's physical join contract. They do
// not supply successful State authority, a listener, a process or manager facts.
type sourceRetirementBarriers struct {
	waitRelease, closeRelease chan struct{}
	waitErr, closeErr         error
}

func (*sourceRetirementBarriers) Current() (state.Snapshot, error) {
	return state.Snapshot{}, context.Canceled
}
func (b *sourceRetirementBarriers) Wait(context.Context) error { <-b.waitRelease; return b.waitErr }
func (b *sourceRetirementBarriers) Close() error               { <-b.closeRelease; return b.closeErr }

func TestSourceCancellationJoinsWaitAndCloseBeforeCompletion(t *testing.T) {
	for _, failure := range []string{"none", "wait", "close"} {
		t.Run(failure, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				late := errors.New("late original join failure")
				owner := &sourceRetirementBarriers{waitRelease: make(chan struct{}), closeRelease: make(chan struct{})}
				if failure == "wait" {
					owner.waitErr = late
				}
				if failure == "close" {
					owner.closeErr = late
				}
				joined := make(chan error, 1)
				go func() { joined <- Supervise(ctx, owner, func() {}, ignoreSourceEvent) }()
				synctest.Wait()
				select {
				case <-joined:
					t.Fatal("cancellation substituted for join")
				default:
				}
				close(owner.closeRelease)
				synctest.Wait()
				select {
				case <-joined:
					t.Fatal("Close alone completed before Wait joined")
				default:
				}
				close(owner.waitRelease)
				err := <-joined
				if failure == "none" && err != nil || failure != "none" && !errors.Is(err, late) {
					t.Fatal("original completion outcome lost", err)
				}
			})
		})
	}
}

// Failure fixtures isolate supervisor ordering, never successful State authority.
type failedSourceLifetime struct {
	currentErr, waitErr, closeErr error
	closed                        bool
}

type blockedSourceClose struct {
	failedSourceLifetime
	entered, release chan struct{}
}

func (owner *blockedSourceClose) Close() error {
	close(owner.entered)
	<-owner.release
	return owner.failedSourceLifetime.Close()
}

func TestSourceUnavailableJoinReportsWithoutReturningOriginalCustody(t *testing.T) {
	operation, cleanup := errors.New("original refusal"), errors.New("late physical close")
	owner := &blockedSourceClose{failedSourceLifetime: failedSourceLifetime{currentErr: operation, closeErr: cleanup}, entered: make(chan struct{}), release: make(chan struct{})}
	notice := make(chan struct{})
	admissionCtx, deny := context.WithCancel(t.Context())
	defer deny()
	joined := make(chan error, 1)
	go func() {
		joined <- Supervise(t.Context(), owner, deny, func(_ context.Context, event Event) error {
			if event.Phase == "retiring" && event.Outcome == "completion-unavailable" {
				close(notice)
			}
			return nil
		})
	}()
	<-owner.entered
	if admissionCtx.Err() != context.Canceled {
		close(owner.release)
		<-joined
		t.Fatal("physical join began before synchronous admission denial")
	}
	<-notice
	select {
	case <-joined:
		t.Fatal("notice or timeout substituted for original join")
	default:
	}
	close(owner.release)
	if err := <-joined; !errors.Is(err, operation) || !errors.Is(err, cleanup) {
		t.Fatal("late join erased original failures", err)
	}
}

func (f *failedSourceLifetime) Current() (state.Snapshot, error) {
	return state.Snapshot{}, f.currentErr
}
func (f *failedSourceLifetime) Wait(ctx context.Context) error {
	if f.waitErr != nil {
		return f.waitErr
	}
	<-ctx.Done()
	return nil
}
func (f *failedSourceLifetime) Close() error { f.closed = true; return f.closeErr }

func TestSourceSupervisionRetainsOperationAndCleanupFailures(t *testing.T) {
	operation, cleanup := errors.New("operation"), errors.New("independent cleanup")
	for _, mode := range []string{"output", "wait", "current"} {
		t.Run(mode, func(t *testing.T) {
			owner := &failedSourceLifetime{closeErr: cleanup}
			report := ignoreSourceEvent
			switch mode {
			case "output":
				report = func(context.Context, Event) error { return operation }
			case "wait":
				owner.waitErr = operation
			case "current":
				owner.currentErr = operation
			}
			err := Supervise(t.Context(), owner, func() {}, report)
			if !owner.closed || !errors.Is(err, operation) || !errors.Is(err, cleanup) {
				t.Fatal("original users or independent cause lost", owner.closed, err)
			}
		})
	}
}

func ignoreSourceEvent(context.Context, Event) error { return nil }
