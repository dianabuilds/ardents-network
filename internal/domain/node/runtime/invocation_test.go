package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestNodeTimeoutRetainsOriginalCompletion(t *testing.T) {
	joined := make(chan InvocationCompletion, 1)
	timeout := make(chan time.Time, 1)
	notified := make(chan struct{})
	type observed struct {
		result   InvocationCompletion
		timedOut bool
	}
	done := make(chan observed, 1)
	go func() {
		result, timedOut := awaitNodeCompletion(joined, timeout, func(context.Context) { close(notified) })
		done <- observed{result, timedOut}
	}()
	timeout <- time.Now()
	<-notified
	select {
	case <-done:
		t.Fatal("timeout returned before the original completion")
	case <-time.After(25 * time.Millisecond):
	}
	joined <- InvocationCompletion{Outcome: "failed", CleanupOwner: "participation"}
	select {
	case result := <-done:
		if !result.timedOut || result.result.Outcome != "failed" || result.result.CleanupOwner != "participation" {
			t.Fatal("original completion was lost", result)
		}
	case <-time.After(time.Second):
		t.Fatal("actual completion did not release the waiter")
	}
}

func TestNodeCompletionBeforeTimeoutKeepsOriginalResult(t *testing.T) {
	joined := make(chan InvocationCompletion, 1)
	joined <- InvocationCompletion{Outcome: "canceled"}
	result, timedOut := awaitNodeCompletion(joined, make(chan time.Time), func(context.Context) { t.Error("unexpected timeout notice") })
	if timedOut || result.Outcome != "canceled" {
		t.Fatal("completed original was not retained", result, timedOut)
	}
}

func TestNodeTimeoutNoticeSurvivesImmediatePhysicalJoin(t *testing.T) {
	joined := make(chan InvocationCompletion, 1)
	timeout := make(chan time.Time, 1)
	entered, proceed, reported := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	done := make(chan InvocationCompletion, 1)
	go func() {
		result, _ := awaitNodeCompletion(joined, timeout, func(ctx context.Context) {
			close(entered)
			<-proceed
			reported <- ctx.Err()
		})
		done <- result
	}()
	timeout <- time.Now()
	<-entered
	joined <- InvocationCompletion{Outcome: "failed", CleanupOwner: "hosting"}
	close(proceed)
	if err := <-reported; err != nil {
		t.Fatalf("physical join canceled the deadline notice: %v", err)
	}
	if result := <-done; result.CleanupOwner != "hosting" {
		t.Fatalf("late result lost: %+v", result)
	}
}

func TestNodeAnnouncementDeadlineRemainsFailure(t *testing.T) {
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	role := invocationTestRole{serving: ctx, stopped: make(chan struct{}), joined: make(chan struct{})}
	close(role.joined)
	result := SuperviseInvocation(ctx, role, time.Second, func(context.Context) error { return ctx.Err() }, func(context.Context) {}, func() error { return nil })
	if !errors.Is(result.AnnouncementError, context.DeadlineExceeded) {
		t.Fatalf("announcement deadline lost: %+v", result)
	}
}

type invocationTestRole struct {
	serving context.Context
	stopped chan struct{}
	joined  chan struct{}
}

func (r invocationTestRole) Stop()                                    { close(r.stopped) }
func (r invocationTestRole) Retirement() (context.Context, time.Time) { return r.serving, time.Time{} }
func (r invocationTestRole) Close() error                             { <-r.joined; return nil }
func (r invocationTestRole) JoinedOutcome() string                    { return "canceled" }
func (r invocationTestRole) JoinedFailureOwners() (string, string)    { return "", "" }

func TestInvocationRetainsAuthorityUntilPhysicalJoin(t *testing.T) {
	// Virtual time advances only after the stop worker blocks on physical join.
	// Host scheduling delay must not race the one-millisecond retirement timer.
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		role := invocationTestRole{serving: ctx, stopped: make(chan struct{}), joined: make(chan struct{})}
		join := sync.OnceFunc(func() { close(role.joined) })
		defer join()
		unavailable := make(chan struct{})
		released := make(chan struct{})
		result := make(chan InvocationCompletion, 1)
		go func() {
			result <- SuperviseInvocation(ctx, role, time.Millisecond, func(context.Context) error {
				cancel()
				return nil
			}, func(context.Context) {
				close(unavailable)
			}, func() error {
				close(released)
				return nil
			})
		}()
		select {
		case <-unavailable:
		case <-time.After(time.Second):
			t.Fatal("supervisor did not announce retirement timeout")
		}
		select {
		case <-role.stopped:
		default:
			t.Fatal("supervisor reported retirement before stopping the role")
		}
		select {
		case <-released:
			t.Fatal("timeout released authority before physical join")
		default:
		}
		join()
		select {
		case completion := <-result:
			if !completion.TimedOut || completion.Outcome != "canceled" {
				t.Fatalf("lost original joined completion: %+v", completion)
			}
		case <-time.After(time.Second):
			t.Fatal("physical join did not release the supervisor")
		}
		select {
		case <-released:
		default:
			t.Fatal("authority remained held after physical join")
		}
	})
}

func TestRetirementFiltersPreserveOriginalJoinedOperationalFailure(t *testing.T) {
	notice := errors.New("original retirement notice")
	operational := errors.Join(errors.New("original native operation failed"), errors.New("original native custody lost"))
	if got := originalRetirementResult(operational, notice); got != operational {
		t.Error("unrelated retirement filtering replaced the original operational error identity")
	}
	retained := originalRetirementResult(errors.Join(notice, operational), notice)
	if got := originalRetirementResult(retained, operational); got != nil {
		t.Error("sequential filters misclassified original operational failure as physical cleanup", got)
	}
	physical := errors.New("independent actual physical failure")
	retained = originalRetirementResult(errors.Join(notice, operational, physical), notice)
	retained = originalRetirementResult(retained, operational)
	if !errors.Is(retained, physical) {
		t.Fatal("sequential filters erased independent physical failure", retained)
	}
	wrapped := fmt.Errorf("actual physical wrapper: %w", operational)
	retained = originalRetirementResult(errors.Join(notice, wrapped), notice)
	if got := originalRetirementResult(retained, operational); !errors.Is(got, wrapped) {
		t.Fatal("operational filtering erased an independent physical wrapper", got)
	}
}

func TestOriginalRetirementNoticeCannotErasePhysicalCleanupFailure(t *testing.T) {
	notice := errors.New("original local admission retired")
	foreign := errors.New("physical close failed")
	if originalRetirementResult(errors.Join(notice, errors.Join(notice)), notice) != nil {
		t.Fatal("local denial notice reported as physical cleanup failure")
	}
	for _, physical := range []error{foreign, context.Canceled, fmt.Errorf("physical join: %w", context.Canceled), fmt.Errorf("physical join: %w", notice), errors.New(notice.Error())} {
		retained := originalRetirementResult(errors.Join(notice, physical), notice)
		if !errors.Is(retained, physical) {
			t.Fatal("actual foreign or wrapped physical result suppressed", physical)
		}
	}
}
