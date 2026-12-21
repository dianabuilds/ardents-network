//go:build connection_limits

package connection

import (
	"context"
	"errors"
)

// runInitiatorRouteSetup keeps the isolated profile's Submission lane and
// JOIN reservation on the same original Source Prefix. The classified JOIN
// reservation requires no live sibling child on the Interior Session and
// refuses any new sibling while it is held, so the Submission exchange
// completes and its Control lane returns before JOIN opens. The interrupted
// setup contract and error attribution match runInitiatorSetupFlights.
func runInitiatorRouteSetup(setup context.Context, interrupt func() error, submit func(context.Context) error, openJoin func() error) error {
	ctx, cancel := context.WithCancelCause(setup)
	defer cancel(nil)
	interrupted := make(chan struct{})
	var interruption error
	stop := context.AfterFunc(ctx, func() {
		defer close(interrupted)
		interruption = interrupt()
	})
	submission := errors.Join(submit(ctx))
	if submission != nil {
		cancel(submission)
	} else {
		submission = nil
	}
	var joined error
	if submission == nil && ctx.Err() == nil {
		joined = errors.Join(openJoin())
		if joined != nil {
			cancel(joined)
		} else {
			joined = nil
		}
	}
	if ctx.Err() == nil && stop() {
		// The original setup may expire while we disarm its callback.
		if cause := context.Cause(setup); cause != nil {
			return initiatorSetupFailure{cause: cause, cleanup: interrupt()}
		}
		return nil
	}
	<-interrupted
	cause := context.Cause(ctx)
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
