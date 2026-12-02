//go:build linux || darwin

package publisher

import (
	"context"
	"errors"
)

// publicationSetup reports the original result after every setup defer has run.
type publicationSetup struct {
	ctx    context.Context
	result error
	cancel context.CancelCauseFunc
	done   chan struct{}
}

var errWithdrawSetup = errors.New("Publication setup withdrawn")

func newPublicationSetup(parent context.Context) *publicationSetup {
	ctx, cancel := context.WithCancelCause(parent)
	return &publicationSetup{ctx: ctx, cancel: cancel, done: make(chan struct{})}
}

func (setup *publicationSetup) finish(result error) {
	setup.result = result
	close(setup.done)
}

func (setup *publicationSetup) withdrawalResult() error {
	<-setup.done
	if context.Cause(setup.ctx) == errWithdrawSetup && setupCancellationOnly(setup.result) {
		return nil
	}
	return setup.result
}

// Physical failure is an independent result even when its cause is itself
// context.Canceled (for example, the original worker's cleanup receipt).
type setupCleanupFailure struct{ error }

func (failure setupCleanupFailure) Unwrap() error { return failure.error }

func withSetupCleanup(work, physical error) error {
	if physical == nil {
		return work
	}
	return errors.Join(work, setupCleanupFailure{physical})
}

func setupCancellationOnly(err error) bool {
	if _, physical := err.(setupCleanupFailure); physical {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !setupCancellationOnly(child) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return setupCancellationOnly(wrapped.Unwrap())
	}
	return err == context.Canceled
}

// A diagnostic stage describes the original cause. It remains available to the
// command even when the withdrawal owner recognizes its own cancellation.
type setupFailure struct {
	stage, cause error
}

func (failure setupFailure) Error() string {
	return failure.stage.Error() + "\n" + failure.cause.Error()
}
func (failure setupFailure) Is(target error) bool { return target == failure.stage }
func (failure setupFailure) Unwrap() error        { return failure.cause }
