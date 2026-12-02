//go:build linux || darwin

package serving

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
)

// sourceLifetime is the exact original State contract used by supervision.
// It grants no policy callback or replacement State construction.
type sourceLifetime interface {
	Current() (state.Snapshot, error)
	Wait(context.Context) error
	Close() error
}

type sourceObservation struct {
	owner string
	err   error
}

// Supervise joins the original State and its readiness report before returning.
func Supervise(ctx context.Context, owner sourceLifetime, deny context.CancelFunc, report func(context.Context, Event) error) error {
	// Original cancellation starts the same physical Close even while an
	// observation is held. No callback or result notification is a join.
	closed := make(chan error, 1)
	var closeOnce sync.Once
	beginClose := func() { closeOnce.Do(func() { go func() { closed <- owner.Close() }() }) }
	callbackDone := make(chan struct{})
	stopCallback := context.AfterFunc(ctx, func() { deny(); beginClose(); close(callbackDone) })
	defer func() {
		if !stopCallback() {
			<-callbackDone
		}
	}()
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	observationCtx, stopObservation := context.WithCancel(ctx)
	defer stopObservation()
	waited := make(chan error, 1)
	go func() { waited <- owner.Wait(waitCtx) }()

	// One original observation at a time, retained through retirement. This
	// keeps denial/interrupt/notice independent of Current or output I/O.
	observing := make(chan sourceObservation, 1)
	go func() {
		_, err := owner.Current()
		category := "state"
		if err == nil {
			err = observationCtx.Err()
			category = "caller"
		}
		if err == nil {
			err = report(observationCtx, Event{Phase: "listening", Outcome: "original-source"})
			category = "output"
		}
		observing <- sourceObservation{category, err}
	}()
	var first error
	firstOwner := "caller"
	var waitErr error
	for first == nil {
		select {
		case <-ctx.Done():
			firstOwner = "caller"
			goto retire
		case observation := <-observing:
			observing = nil
			first, firstOwner = observation.err, observation.owner
			if first != nil && observation.owner == "state" && ctx.Err() != nil {
				first, firstOwner = nil, "caller"
				goto retire
			}
			if first == ctx.Err() && ctx.Err() != nil {
				first, firstOwner = nil, "caller"
				goto retire
			}
		case waitErr = <-waited:
			waited = nil
			firstOwner = "state"
			if waitErr == nil && ctx.Err() != nil {
				firstOwner = "caller"
				goto retire
			}
			first = waitErr
			if first == nil {
				first = errors.New("background work for Source ended")
			}
		}
	}
retire:
	deny()
	stopObservation()
	cancel()
	beginClose()
	var closeErr error
	// The failed notice covers *all* outstanding original users, not just
	// Close: Wait, Current and reporting may still hold the original State.
	notice := time.NewTimer(5 * time.Second)
	defer notice.Stop()
	unavailable := func() {
		first = errors.Join(first, errors.New("completion unavailable for Source"), report(context.Background(), Event{Phase: "retiring", Outcome: "completion-unavailable"}))
		if firstOwner == "caller" {
			firstOwner = "completion"
		}
	}
	for closed != nil || waited != nil || observing != nil {
		select {
		case closeErr = <-closed:
			closed = nil
		case waitErr = <-waited:
			waited = nil
		case observation := <-observing:
			observing = nil
			if observation.err != nil && observation.err != ctx.Err() && observation.err != observationCtx.Err() {
				// Our own cancellation can close State during Current. Its
				// real terminal failures are retained by the same Close/Wait.
				if !(observation.owner == "state" && ctx.Err() != nil) {
					if first == nil {
						firstOwner = observation.owner
					}
					first = errors.Join(first, observation.err)
				}
			}
		case <-notice.C:
			unavailable()
		}
	}
	if first == nil && waitErr == nil && closeErr == nil {
		return nil
	}
	if first == nil && firstOwner == "caller" {
		firstOwner = "state"
	}
	return &Terminal{FirstOwner: firstOwner, First: first, Wait: waitErr, StateClose: closeErr}
}
