package runtime

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestPreparationRefusalRequiresOriginalRetiredReplacement(t *testing.T) {
	for _, reason := range []string{"ambiguous refusal", "initial publication", "pending changed", "current changed", "caller canceled", "past cutoff"} {
		t.Run(reason, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			caller, cancelCaller := context.WithCancel(t.Context())
			defer cancelCaller()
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
			case "caller canceled":
				cancelCaller()
			case "past cutoff":
				current.cutoff = now
			}
			cause := errors.New("preparation refused")
			if err := p.refusePreparation(caller, pair, current, reason != "ambiguous refusal", cause); err != cause || !p.closed || pair.retired {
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
		go func() { result <- p.refusePreparation(ctx, pair, current, true, cause) }()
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
