package connection

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/publication"
	"github.com/dianabuilds/ardents-network/internal/domain/route/capsule"
)

func TestDetachedInitiatorSourceRefusesWithoutOwnerEffects(t *testing.T) {
	for _, source := range []*InitiatorSource{nil, {}} {
		if owner, err := source.AuthenticateInitial(); err == nil || owner != nil {
			t.Fatal("detached Source supplied authenticated state")
		}
	}
	if source, err := NewInitiatorSource(InitiatorSourceConfig{}); err == nil || source != nil {
		t.Fatal("missing original owners supplied a Source")
	}
	original := &InitiatorSource{}
	original.self = original
	copied := InitiatorSource{self: original}
	if err := copied.Close(); err == nil {
		t.Fatal("copied Source could retire the original")
	}
	if owner, err := copied.AuthenticateInitial(); err == nil || owner != nil {
		t.Fatal("copied Source could authenticate an Attachment")
	}
}

func TestAttachmentSetupKeepsEarlierOriginalBounds(t *testing.T) {
	now := time.Date(2026, 10, 14, 0, 0, 0, 500000000, time.UTC)
	for _, test := range []struct {
		name   string
		caller time.Duration
		bounds []time.Duration
		want   time.Duration
	}{
		{name: "sender ceiling", caller: time.Minute, want: 29 * time.Second},
		{name: "caller", caller: 7 * time.Second, want: 7 * time.Second},
		{name: "work-safety", caller: time.Minute, bounds: []time.Duration{12 * time.Second, 50 * time.Second}, want: 12 * time.Second},
		{name: "registration", caller: time.Minute, bounds: []time.Duration{50 * time.Second, 9 * time.Second}, want: 9 * time.Second},
		{name: "recovery", caller: time.Minute, bounds: []time.Duration{4 * time.Second, 50 * time.Second, 40 * time.Second}, want: 4 * time.Second},
		{name: "expired", caller: time.Minute, bounds: []time.Duration{-time.Second}, want: -time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithDeadline(context.Background(), now.Add(test.caller))
			defer cancel()
			bounds := make([]time.Time, len(test.bounds))
			for i, bound := range test.bounds {
				bounds[i] = now.Add(bound)
			}
			got := attachmentSetupDeadline(ctx, now, bounds...)
			want := now.Add(test.want).Truncate(time.Second)
			if !got.Equal(want) {
				t.Fatalf("setup bound %v, want %v", got, want)
			}
			if got.After(now.Add(test.caller)) {
				t.Fatal("rounding extended original caller")
			}
		})
	}
}

func TestAttachmentSetupDeadlineKeepsReceiverCeilingAcrossClockSkew(t *testing.T) {
	sent := time.Date(2026, 10, 14, 0, 0, 0, 5_000_000, time.UTC)
	received := sent.Add(-200 * time.Millisecond).Add(50 * time.Millisecond)
	deadline := attachmentSetupDeadline(t.Context(), sent)
	if !received.Before(deadline) || deadline.After(received.Add(30*time.Second)) {
		t.Fatalf("deadline is %v from receipt, want a live deadline within 30s", deadline.Sub(received))
	}
}

func TestInitiatorSetupSubmissionAndJoinOverlap(t *testing.T) {
	submissionStarted := make(chan struct{})
	joinStarted := make(chan struct{})
	err := runInitiatorSetupFlights(t.Context(), func() error {
		t.Error("successful setup interrupted its physical acquisition")
		return nil
	}, func(context.Context) error {
		close(submissionStarted)
		<-joinStarted
		return nil
	}, func() error {
		close(joinStarted)
		<-submissionStarted
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInitiatorSetupCancellationJoinsBothFlights(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	interrupted := make(chan struct{})
	submissionRetired := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- runInitiatorSetupFlights(ctx, func() error {
			close(interrupted)
			return nil
		}, func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			close(submissionRetired)
			return ctx.Err()
		}, func() error {
			<-interrupted
			return context.Canceled
		})
	}()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost", err)
	}
	select {
	case <-submissionRetired:
	default:
		t.Fatal("canceled setup returned before submission joined")
	}
}

func TestInitiatorSetupSubmissionRefusalWaitsForAcquisitionJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		submissionFailure := errors.New("matching Submission refused")
		cleanupFailure := errors.New("original acquisition cleanup failed")
		interrupted := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- runInitiatorSetupFlights(t.Context(), func() error {
				close(interrupted)
				<-release
				return cleanupFailure
			}, func(context.Context) error {
				return submissionFailure
			}, func() error {
				<-interrupted
				return context.Canceled
			})
		}()

		<-interrupted
		synctest.Wait()
		select {
		case err := <-done:
			close(release)
			t.Fatal("returned before original Acquisition joined", err)
		default:
		}
		close(release)
		err := <-done
		if !errors.Is(err, submissionFailure) || !errors.Is(err, cleanupFailure) || errors.Is(err, context.Canceled) {
			t.Fatal("want the original Submission refusal and physical cleanup failure", err)
		}
		projected, ok := errors.AsType[initiatorSetupFailure](err)
		if !ok || !errors.Is(projected.SetupFailureCause(), submissionFailure) || errors.Is(projected.SetupFailureCause(), cleanupFailure) {
			t.Fatal("setup refusal does not isolate the original cause", err)
		}
	})
}

func TestInitiatorSetupJoinFailureWaitsForSubmissionRetirement(t *testing.T) {
	joinFailure := errors.New("JOIN refused")
	submissionFailure := errors.New("late submission cleanup failed")
	retiring := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseSubmission := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseSubmission()
	done := make(chan error, 1)
	go func() {
		done <- runInitiatorSetupFlights(t.Context(), func() error { return nil }, func(ctx context.Context) error {
			<-ctx.Done()
			close(retiring)
			<-release
			return errors.Join(ctx.Err(), submissionFailure)
		}, func() error { return joinFailure })
	}()
	<-retiring
	select {
	case err := <-done:
		t.Fatal("returned before submission joined", err)
	default:
	}
	releaseSubmission()
	err := <-done
	if !errors.Is(err, joinFailure) || errors.Is(err, context.Canceled) {
		t.Fatal("want the original JOIN refusal", err)
	}
	if !strings.Contains(err.Error(), submissionFailure.Error()) {
		t.Fatal("lost the stopped Submission cleanup diagnostic", err)
	}
}

func TestMissingOriginalReaderCannotConstructLogicalBinding(t *testing.T) {
	for _, operation := range []*executionruntime.Operation{nil, {}} {
		source := &InitiatorSource{config: InitiatorSourceConfig{Operation: operation}}
		binding, _, err := prepareInitiator(context.Background(), source, publication.Proof{}, [32]byte{}, capsule.Request{}, time.Now().Add(time.Minute))
		if err == nil || binding != nil {
			t.Fatal("missing original Reader supplied logical context")
		}
	}
	if owner, err := AuthenticateInitiator(context.Background(), nil, nil); err == nil || owner != nil {
		t.Fatal("missing Reader/JOIN supplied authenticated initial state")
	}
}

// runInitiatorSetupFlights models two independent setup exchanges for
// cancellation and failure-order tests. Runtime setup is sequential.
// JOIN keeps its original physical caller: canceling this setup must interrupt
// the exact acquisition, not shorten a successfully transferred stream.
func runInitiatorSetupFlights(setup context.Context, interrupt func() error, submit func(context.Context) error, openJoin func() error) error {
	ctx, cancel := context.WithCancelCause(setup)
	defer cancel(nil)
	interrupted := make(chan struct{})
	var interruption error
	stop := context.AfterFunc(ctx, func() {
		defer close(interrupted)
		interruption = interrupt()
	})
	// Give each flight an identifiable error even when both return the
	// same underlying cause.
	submitted := make(chan error, 1)
	go func() {
		err := errors.Join(submit(ctx))
		if err != nil {
			cancel(err)
		}
		submitted <- err
	}()
	joined := errors.Join(openJoin())
	if joined != nil {
		cancel(joined)
	}
	submission := <-submitted
	if ctx.Err() == nil && stop() {
		// The original setup may expire while we disarm its callback.
		if cause := context.Cause(setup); cause != nil {
			return initiatorSetupFailure{cause: cause, cleanup: interrupt()}
		}
		return nil
	}
	<-interrupted
	cause := context.Cause(ctx)
	// Keep later failures visible in diagnostics. Their cancellation or
	// refusal class cannot replace the first cause at the setup boundary.
	if submission == cause {
		submission = nil
	}
	if joined == cause {
		joined = nil
	}
	if original := context.Cause(setup); original != nil && !errors.Is(cause, original) {
		cause = errors.Join(cause, original)
	}
	return initiatorSetupFailure{cause: cause, cleanup: interruption, stopped: errors.Join(submission, joined)}
}
