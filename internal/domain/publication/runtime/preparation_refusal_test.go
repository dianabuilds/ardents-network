package runtime

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestPreparationRefusalRequiresOriginalRetiredReplacement(t *testing.T) {
	for _, reason := range []string{"ambiguous refusal", "initial publication", "pending changed", "current changed", "publisher canceled", "past cutoff"} {
		t.Run(reason, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			now := time.Now()
			current := &registrationPair{firstACK: now, cutoff: now.Add(time.Minute)}
			pair := &registrationPair{ctx: ctx}
			p := &Publisher{ctx: ctx, cancel: cancel, retirement: make(chan struct{}), pending: pair, current: current}
			switch reason {
			case "initial publication":
				p.current, current = nil, nil
			case "pending changed":
				p.pending = &registrationPair{}
			case "current changed":
				p.current = &registrationPair{}
			case "publisher canceled":
				cancel()
			case "past cutoff":
				current.cutoff = now
			}
			cause := errors.New("preparation refused")
			if err := p.refusePreparation(pair, current, reason != "ambiguous refusal", cause); err != cause || !p.closed || pair.retired {
				t.Fatal("ambiguous or unowned replacement survived preparation refusal", err)
			}
		})
	}
}

func TestPreparationRefusalJoinsSpentRevisionBeforeStoppingOnCleanupFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		current := &registrationPair{firstACK: time.Now(), cutoff: time.Now().Add(time.Minute)}
		physical := errors.New("original cleanup failed")
		work := errors.New("registration reader stopped")
		entered, release := make(chan struct{}), make(chan struct{})
		pair := &registrationPair{ctx: ctx, stopCaller: func() bool { return true }, closeErr: work, cleanupErr: physical}
		pair.cancel = func() { close(entered); <-release }
		p := &Publisher{ctx: ctx, cancel: cancel, retirement: make(chan struct{}), current: current, pending: pair, revision: 2}
		cause := errors.New("first Receipt refused")
		result := make(chan error, 1)
		go func() { result <- p.refusePreparation(pair, current, true, cause) }()
		<-entered
		p.mu.Lock()
		if !pair.retired || p.closed || p.pending != pair || p.current != current || p.revision != 2 {
			t.Fatal("flight lost the spent replacement before its join")
		}
		p.mu.Unlock()
		close(release)
		if err := <-result; !p.closed || !errors.Is(err, cause) || !errors.Is(err, physical) {
			t.Fatal("failed join lost the preparation or physical failure", err)
		}
		if joinedWork, cleanup := p.closeRegistration(pair); joinedWork != work || cleanup != physical {
			t.Fatal("drain lost the original registration results", joinedWork, cleanup)
		}
	})
}

func TestRetiredCandidateJoinsAfterSetupCancellation(t *testing.T) {
	for _, when := range []string{"before claim", "during join"} {
		t.Run(when, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				parent, stopPublisher := context.WithCancel(t.Context())
				defer stopPublisher()
				setup, cancelSetup := context.WithCancel(parent)
				defer cancelSetup()
				cutoff := time.Now().Add(time.Minute)
				current := &registrationPair{ctx: parent, firstACK: time.Now(), cutoff: cutoff}
				joining, release := make(chan struct{}), make(chan struct{})
				pair := &registrationPair{ctx: setup, stopCaller: func() bool { return true }}
				pair.cancel = func() { close(joining); <-release }
				p := &Publisher{ctx: parent, cancel: stopPublisher, retirement: make(chan struct{}), pending: pair, current: current, revision: 2}
				cause := errors.New("first Receipt refused")
				result := make(chan error, 1)
				if when == "before claim" {
					cancelSetup()
				}
				go func() { result <- p.refusePreparation(pair, current, true, cause) }()
				select {
				case <-joining:
				case err := <-result:
					t.Fatal("returned without joining the spent candidate", err)
				}
				cancelSetup()
				p.mu.Lock()
				retained := !p.closed && p.current == current && current.cutoff == cutoff && p.pending == pair && pair.retired && p.revision == 2
				p.mu.Unlock()
				close(release)
				err := <-result
				if !retained {
					t.Fatal("setup cancellation retired the Publisher during candidate cleanup")
				}
				// This component fixture has no acknowledged Registration. Only
				// the missing current owner after a clean join should now stop it.
				if !p.closed || err == cause || !errors.Is(err, cause) || errors.Is(err, context.Canceled) {
					t.Fatal("missing current owner did not independently refuse retention", err)
				}
				if work, physical := p.closeRegistration(pair); work != nil || physical != nil {
					t.Fatal("canceled setup changed the candidate's clean join", work, physical)
				}
			})
		})
	}
}
