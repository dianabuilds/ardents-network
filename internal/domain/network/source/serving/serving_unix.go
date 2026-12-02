//go:build linux || darwin

package serving

import (
	"context"
	"crypto/ed25519"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
)

// Run serves one original Source invocation and waits for its physical join.
func Run(ctx context.Context, planPath string, retained bool, report func(context.Context, Event) error) (outcome Outcome) {
	if ctx == nil || ctx.Err() != nil || report == nil {
		return Invalid
	}
	config, err := ReadConfig(ctx, planPath)
	if err != nil {
		if report(context.Background(), Event{Phase: "refused", Outcome: "failed", Failure: err}) != nil {
			return Invalid
		}
		return Refused
	}
	var operation error
	var completion state.SourceCompletion
	completionRetained := false
	phase := "refused"
	defer func() {
		// Every State user and its original Wait have joined before this point,
		// including partial Open failure.
		if key, ok := config.Source.ServeCertificate.PrivateKey.(ed25519.PrivateKey); ok {
			clear(key)
		}
		var reportErr error
		if operation != nil {
			var terminal *Terminal
			if !errors.As(operation, &terminal) {
				terminal = &Terminal{FirstOwner: "state", First: operation}
			}
			outcome = Refused
			reportErr = report(context.Background(), Event{Phase: phase, Outcome: "failed", Failure: terminal})
			if reportErr != nil {
				outcome = Invalid
			}
		} else if outcome == Canceled {
			reportErr = report(context.Background(), Event{Phase: "joined", Outcome: "canceled"})
			if reportErr != nil {
				outcome = Invalid
			}
		}
		if completionRetained {
			terminal := errors.Join(operation, reportErr)
			if err := completion.Finish(terminal); err != nil && terminal == nil {
				outcome = Refused
				if report(context.Background(), Event{Phase: "completion", Outcome: "failed", Failure: &Terminal{FirstOwner: "state", StateClose: err}}) != nil {
					outcome = Invalid
				}
			}
		}
	}()
	admissionCtx, deny := context.WithCancel(ctx)
	defer deny()
	config.PermitWork = admissionCtx.Err
	openState := state.Open
	if retained {
		openState = state.OpenRetained
	}
	owner, err := openState(config)
	// State and its transport own defensive key copies after Open. Clear the
	// command's original only after every State user has joined below.
	if err != nil {
		operation = &Terminal{FirstOwner: "state", First: err}
		return Refused
	}
	completion, err = owner.RetainSourceCompletion()
	if err != nil {
		operation = errors.Join(err, owner.Close())
		return Refused
	}
	completionRetained = true
	operation = Supervise(ctx, owner, deny, report)
	phase = "joined"
	return Canceled
}
