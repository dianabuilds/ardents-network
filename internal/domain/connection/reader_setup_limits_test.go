//go:build connection_limits

package connection

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLimitedInitiatorSetupSubmitsBeforeJoin(t *testing.T) {
	var order []string
	err := runInitiatorRouteSetup(t.Context(), func() error {
		t.Error("successful setup interrupted its physical acquisition")
		return nil
	}, func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		order = append(order, "submit")
		return nil
	}, func() error {
		order = append(order, "join")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != "submit" || order[1] != "join" {
		t.Fatalf("isolated setup order %v", order)
	}
}

func TestLimitedInitiatorSetupSubmissionFailureSkipsJoin(t *testing.T) {
	submissionFailure := errors.New("matching Submission refused")
	cleanupFailure := errors.New("original acquisition cleanup failed")
	joined := false
	interrupted := false
	err := runInitiatorRouteSetup(t.Context(), func() error {
		interrupted = true
		return cleanupFailure
	}, func(context.Context) error {
		return submissionFailure
	}, func() error {
		joined = true
		return nil
	})
	if joined {
		t.Fatal("failed Submission still opened JOIN")
	}
	if !interrupted {
		t.Fatal("failed Submission did not interrupt its acquisition")
	}
	if !errors.Is(err, submissionFailure) || !errors.Is(err, cleanupFailure) {
		t.Fatalf("want Submission refusal and acquisition cleanup, got %v", err)
	}
	projected, ok := errors.AsType[initiatorSetupFailure](err)
	if !ok || !errors.Is(projected.SetupFailureCause(), submissionFailure) || errors.Is(projected.SetupFailureCause(), cleanupFailure) {
		t.Fatalf("setup refusal did not isolate the Submission cause: %v", err)
	}
}

func TestLimitedInitiatorSetupJoinFailureInterruptsAcquisition(t *testing.T) {
	joinFailure := errors.New("JOIN refused")
	interrupted := false
	err := runInitiatorRouteSetup(t.Context(), func() error {
		interrupted = true
		return nil
	}, func(context.Context) error {
		return nil
	}, func() error {
		return joinFailure
	})
	if !interrupted {
		t.Fatal("failed JOIN did not interrupt its acquisition")
	}
	if !errors.Is(err, joinFailure) {
		t.Fatalf("want JOIN refusal, got %v", err)
	}
	projected, ok := errors.AsType[initiatorSetupFailure](err)
	if !ok || !errors.Is(projected.SetupFailureCause(), joinFailure) {
		t.Fatalf("setup refusal did not isolate the JOIN cause: %v", err)
	}
}

func TestLimitedInitiatorSetupCancellationSkipsJoin(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	joined := false
	interrupted := make(chan struct{})
	err := runInitiatorRouteSetup(ctx, func() error {
		close(interrupted)
		return nil
	}, func(ctx context.Context) error {
		cancel()
		<-ctx.Done()
		return ctx.Err()
	}, func() error {
		joined = true
		return nil
	})
	if joined {
		t.Fatal("canceled Submission still opened JOIN")
	}
	select {
	case <-interrupted:
	default:
		t.Fatal("canceled setup did not interrupt its acquisition")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want canceled setup, got %v", err)
	}
}

func TestLimitedInitiatorSetupExpiryBetweenExchangesSkipsJoin(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	expired := errors.New("original setup expired")
	joined := false
	interrupted := make(chan struct{})
	err := runInitiatorRouteSetup(ctx, func() error {
		close(interrupted)
		return nil
	}, func(context.Context) error {
		cancel(expired)
		return nil
	}, func() error {
		joined = true
		return nil
	})
	if joined {
		t.Fatal("expired setup still opened JOIN")
	}
	select {
	case <-interrupted:
	default:
		t.Fatal("expired setup did not interrupt its acquisition")
	}
	if !errors.Is(err, expired) {
		t.Fatalf("want original expiry cause, got %v", err)
	}
}

func TestLimitedInitiatorSetupRetainsStoppedDiagnostics(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	original := errors.New("original setup expired")
	stopped := errors.New("submission cleanup failed")
	err := runInitiatorRouteSetup(ctx, func() error { return nil }, func(ctx context.Context) error {
		cancel(original)
		return errors.Join(ctx.Err(), stopped)
	}, func() error {
		t.Error("expired Submission opened JOIN")
		return nil
	})
	if !errors.Is(err, original) || !strings.Contains(err.Error(), stopped.Error()) {
		t.Fatalf("lost original setup cause or stopped diagnostic: %v", err)
	}
	projected, ok := errors.AsType[initiatorSetupFailure](err)
	if !ok || !errors.Is(projected.SetupFailureCause(), original) {
		t.Fatalf("stopped diagnostic replaced the original setup cause: %v", err)
	}
}

func TestLimitedInitiatorSetupJoinObservesSetupDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	interrupted := make(chan struct{})
	joined := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- runInitiatorRouteSetup(ctx, func() error {
			close(interrupted)
			return nil
		}, func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}, func() error {
			close(joined)
			return nil
		})
	}()
	err := <-done
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want deadline exceeded, got %v", err)
	}
	select {
	case <-joined:
		t.Fatal("timed-out Submission opened JOIN")
	default:
	}
	<-interrupted
}
