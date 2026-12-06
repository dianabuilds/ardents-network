//go:build linux || darwin

package publisher

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	publicationruntime "github.com/dianabuilds/ardents-network/internal/domain/publication/runtime"
)

// These controls isolate composition retirement, not successful Publication,
// worker qualification, Instance authority or an installed journey.
func TestRetirementWaitsForOriginalPhysicalCloseAndRetainsFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		failure := errors.New("original physical cleanup failed")
		entered, release := make(chan struct{}), make(chan struct{})
		var closes atomic.Int32
		publication := &published{cancel: cancel, handle: Publication{owner: &publicationruntime.Publisher{}, close: func() error {
			closes.Add(1)
			close(entered)
			<-release
			return failure
		}}}
		done := make(chan error, 2)
		go func() { done <- publication.Close() }()
		<-entered
		if ctx.Err() == nil || !publication.retiring.Load() {
			t.Fatal("physical join started before retirement")
		}
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatal("Close returned before physical join", err)
		default:
		}
		go func() { done <- publication.Close() }()
		close(release)
		for range 2 {
			if err := <-done; !errors.Is(err, failure) {
				t.Fatal("original cleanup failure lost", err)
			}
		}
		if closes.Load() != 1 {
			t.Fatal("physical owner closed more than once", closes.Load())
		}
	})
}

func TestBodylessPublishRefusesBeforePublicationEffects(t *testing.T) {
	owner := New(Config{Context: t.Context()})

	if err := owner.Publish(t.Context()); err == nil {
		t.Fatal("unqualified snapshot accepted")
	}
	if owner.active != nil || owner.busy {
		t.Fatal("refusal changed publication state")
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestWithdrawKeepsPhysicalCancellationAndSetupDiagnostics(t *testing.T) {
	for _, physical := range []error{nil, context.Canceled} {
		setup := newPublicationSetup(t.Context())
		setup.cancel(errWithdrawSetup)
		original := withSetupCleanup(setupFailure{errPublicationAcknowledgement, context.Canceled}, physical)
		setup.finish(original)
		if !errors.Is(setup.result, errPublicationAcknowledgement) || !errors.Is(setup.result, context.Canceled) {
			t.Fatal("lost original setup diagnosis", setup.result)
		}
		if got := setup.withdrawalResult(); (got == nil) != (physical == nil) || got != setup.withdrawalResult() {
			t.Fatal("withdrawal changed physical receipt", got, physical)
		}
	}
}

// The Publication and worker provide their two results at finish. Exercise the
// real local Stream and require both observations to wait for the original join.
func TestPublishedByteStreamKeepsFullCloseAndJoinedCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stream := newPublishedByteStream(t.Context())
		closed, cleanup := make(chan error, 1), make(chan error, 1)
		go func() { closed <- stream.Close() }()
		go func() { cleanup <- stream.JoinedCleanup() }()
		<-stream.port.ctx.Done()
		synctest.Wait()
		select {
		case err := <-closed:
			t.Fatal("Close preceded the Publication join", err)
		case err := <-cleanup:
			t.Fatal("receipt preceded the Publication join", err)
		default:
		}
		refusal := bytePublicationFailure{phase: "Publisher stream admission failed", cause: context.Canceled}
		physical := errors.New("original worker cleanup")
		full := errors.Join(refusal, physical)
		stream.port.finish(full, physical)
		if <-closed != full || stream.Close() != full || <-cleanup != physical || stream.JoinedCleanup() != physical {
			t.Fatal("lost the original Publication result or joined physical receipt")
		}
		if outcome, ok := <-stream.Done(); !ok || outcome.Class == "" || outcome.Reason != refusal.phase {
			t.Fatal("joined cleanup changed the wire outcome", outcome)
		}
		if _, ok := <-stream.Done(); ok {
			t.Fatal("original Stream published more than one outcome")
		}
	})
}
