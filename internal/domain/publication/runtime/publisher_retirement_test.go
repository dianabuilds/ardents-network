package runtime

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
)

// No successful authority or stream is supplied: only the already retired
// original owner may report that an idle acquisition obtained no work.
func TestIdleAcquisitionStopRetainsOriginalOwnerAndFailures(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	original := &Publisher{ctx: ctx, closed: true}
	original.self = original
	other := &Publisher{ctx: ctx, closed: true}
	other.self = other
	for _, acquire := range []func(context.Context) error{
		func(ctx context.Context) error {
			_, err := original.NextStream(ctx, executionruntime.StreamContract{})
			return err
		},
		func(ctx context.Context) error { _, err := original.NextAuthentication(ctx); return err },
	} {
		err := acquire(t.Context())
		if !original.StreamAcquisitionStopped(err) || other.StreamAcquisitionStopped(err) {
			t.Fatal("idle retirement lost its exact owner", err)
		}
		failure := errors.New("physical retirement failed")
		if original.StreamAcquisitionStopped(errors.Join(err, failure)) || original.StreamAcquisitionStopped(context.Canceled) {
			t.Fatal("generic cancellation or joined failure became an idle stop")
		}
		if err := acquire(ctx); !errors.Is(err, context.Canceled) || original.StreamAcquisitionStopped(err) {
			t.Fatal("idle retirement erased original caller loss", err)
		}
	}
}

// This fixture supplies no accepting authority. It tests refusal before a
// copied handle can cancel original users or start a physical cleanup wait.
func TestCopiedPublisherCannotRetireOrAcquireOriginal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	original := &Publisher{ctx: ctx, cancel: cancel}
	original.self = original
	copied := &Publisher{self: original, ctx: ctx, cancel: cancel}
	if source, err := copied.CurrentSource(t.Context()); source != nil || err == nil {
		t.Fatal("copied Publisher acquired the original Source", err)
	}
	copied.cleanupJoined.Store(true)
	copied.watcherDone = make(chan struct{})
	close(copied.watcherDone)
	if _, joined := copied.CleanupResult(); joined {
		t.Fatal("copied local completion supplied an original cleanup receipt")
	}
	if err := copied.Close(); err == nil {
		t.Fatal("copied Publisher entered original physical retirement")
	}
	if err := copied.Withdraw(t.Context()); err == nil {
		t.Fatal("copied Publisher withdrew original Publication")
	}
	if _, err := copied.NextStream(t.Context(), executionruntime.StreamContract{}); err == nil {
		t.Fatal("copy acquired an original stream")
	}
	if _, err := copied.Link(t.Context()); err == nil {
		t.Fatal("copy returned original accepting Link")
	}
	if _, err := copied.Publish(t.Context()); err == nil {
		t.Fatal("copy admitted original publication effects")
	}
	if ctx.Err() != nil || original.closed || original.flight || copied.closed || copied.flight {
		t.Fatal("copy changed original lifetime or admitted work", ctx.Err())
	}
}

// This isolates cancellation ownership; it supplies no registration, ACK or
// accepting Publication. The installed scenario checks the real handoff.
func TestRegistrationSetupCallerTransfer(t *testing.T) {
	for _, canceledBefore := range []bool{false, true} {
		t.Run(map[bool]string{false: "after-transfer", true: "before-transfer"}[canceledBefore], func(t *testing.T) {
			parent, stopParent := context.WithCancel(t.Context())
			defer stopParent()
			caller, stopCaller := context.WithCancel(t.Context())
			defer stopCaller()
			child, stopChild := context.WithCancel(parent)
			defer stopChild()
			pair := &registrationPair{ctx: child, cancel: stopChild, callerCallback: make(chan struct{})}
			pair.stopCaller = context.AfterFunc(caller, func() { defer close(pair.callerCallback); stopChild() })
			if canceledBefore {
				stopCaller()
			}
			pair.joinCaller()
			stopCaller()
			pair.joinCaller() // Later joined cleanup must not wait on a stopped callback.
			if canceledBefore && child.Err() == nil {
				t.Fatal("winning setup cancellation was lost")
			}
			if !canceledBefore && child.Err() != nil {
				t.Fatal("completed setup caller canceled retained pair")
			}
			stopParent()
			if child.Err() == nil {
				t.Fatal("transfer detached original Publisher lifetime")
			}
		})
	}
}

// Reproduce a scheduler tick already selected when withdrawal sealed admission.
// The runtime's original watcher completion is held until both callers are
// waiting; neither may cancel the context funding the original owning request.
func TestRetirementWaitersLeaveClaimedRegistrationsWithWithdraw(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		pairCtx, stopPair := context.WithCancel(ctx)
		defer stopPair()
		prior := &registrationPair{ctx: pairCtx, cancel: stopPair, stopCaller: func() bool { return true }}
		p := &Publisher{ctx: ctx, cancel: cancel, predecessor: prior, retirement: make(chan struct{}), watcherDone: make(chan struct{})}
		p.self = p
		p.withdrawLocked(t.Context())
		done := make(chan error, 2)
		go func() { done <- p.Withdraw(t.Context()) }()
		go func() { done <- p.Close() }()
		p.retirePredecessor(prior)
		synctest.Wait()
		if ctx.Err() != nil || pairCtx.Err() != nil || p.predecessor != prior {
			t.Fatal("waiter or stale timer interrupted the owning withdrawal")
		}
		select {
		case <-done:
			t.Fatal("returned before original cleanup")
		default:
		}
		p.closeErr = errors.New("original withdrawal failed")
		close(p.watcherDone)
		first, second := <-done, <-done
		if first != p.closeErr || second != p.closeErr || p.Withdraw(ctx) != p.closeErr {
			t.Fatal("terminal result changed between callers")
		}
	})
}

func TestRetiredPredecessorRetainsPhysicalOnlyFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	physical := errors.New("joined registration cleanup failed")
	pair := &registrationPair{cleanupErr: physical}
	// Downstream Close and CleanupResult are separate receipts. Exercise the
	// upper owner's handoff with a completed pair whose work result was nil.
	pair.closeOnce.Do(func() {})
	p := &Publisher{ctx: ctx, cancel: cancel, predecessor: pair, retirement: make(chan struct{})}
	p.retirePredecessor(pair)
	if p.predecessor != nil || !p.closed || ctx.Err() == nil || !errors.Is(p.cleanupErr, physical) {
		t.Fatal("evicted predecessor lost physical refusal", p.cleanupErr)
	}
}

func TestWithdrawalLeavesJoiningPredecessorWithScheduler(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	prior := &registrationPair{cancel: func() { close(entered); <-release }, stopCaller: func() bool { return true }}
	p := &Publisher{ctx: ctx, cancel: cancel, predecessor: prior, retirement: make(chan struct{})}
	schedulerDone := make(chan struct{})
	go func() { defer close(schedulerDone); p.retirePredecessor(prior) }()
	<-entered
	p.mu.Lock()
	if !prior.retired || p.predecessor != prior {
		t.Error("released predecessor slot before join")
	}
	p.withdrawLocked(t.Context())
	p.mu.Unlock()
	// The scheduler owns this pair. An attempt to send on its absent
	// registration here would be refused and retained as a withdrawal error.
	p.finishWithdrawal()
	close(release)
	<-schedulerDone
	if p.failure != nil || p.predecessor != nil {
		t.Fatal("withdrawal reused scheduler's registration", p.failure)
	}
}
