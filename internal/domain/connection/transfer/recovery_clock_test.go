package transfer

import (
	"errors"
	"testing"
	"time"
)

func TestRecoveryClockRetainsLocalCutoff(t *testing.T) {
	start := time.Now()
	// Wall-only by construction, as when decoded from the original identity.
	end := start.Add(3 * time.Second).UTC()
	e, err := NewRecoveryEpisode(1, start, end)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := e.Begin(1, start.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	// Compare representation deliberately. Equal alone cannot detect loss
	// of the monotonic reading used by local timers and deadline checks.
	if ticket.Deadline() != start.Add(3*time.Second) || e.Deadline() != ticket.Deadline() {
		t.Fatal("signed cutoff discarded local elapsed deadline")
	}
	if e.CanRetry(time.Time{}) {
		t.Fatal("missing observation offered a retry")
	}
	if err := e.Commit(ticket, start.Add(3*time.Second-time.Nanosecond)); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryClockCannotReviveLateCommit(t *testing.T) {
	e, start := recoveryFixture(t)
	ticket, err := e.Begin(1, start.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Commit(ticket, ticket.Deadline()); !errors.Is(err, ErrRecoveryExhausted) {
		t.Fatal(err)
	}
	earlier := start.Add(2 * time.Second)
	if err := e.Commit(ticket, earlier); !errors.Is(err, ErrRecoveryExhausted) || !e.Owns(ticket) {
		t.Fatalf("late proposal revived or lost before join: %v", err)
	}
	failure := errors.New("physical join")
	if e.Reject(ticket, failure) != failure || e.CanRetry(earlier) {
		t.Fatal("lost failure or renewed retry budget")
	}
}

func TestRecoveryClockCannotReviveAfterCutoff(t *testing.T) {
	e, start := recoveryFixture(t)
	if err := e.Start(1, e.cutoff); !errors.Is(err, ErrRecoveryExhausted) {
		t.Fatal(err)
	}
	if ticket, err := e.Begin(1, start.Add(time.Second)); ticket != nil || !errors.Is(err, ErrRecoveryExhausted) {
		t.Fatal("reopened expired recovery")
	}
}

func TestRecoveryClockKeepsBothBounds(t *testing.T) {
	start := time.Now()
	early := start.Add(2 * time.Second)
	late := start.Add(5 * time.Second)
	for _, laterTimer := range []bool{false, true} {
		e, err := NewRecoveryEpisode(1, start, late.UTC())
		if err != nil {
			t.Fatal(err)
		}
		ticket, err := e.Begin(1, start)
		if err != nil {
			t.Fatal(err)
		}
		// Model the two orderings without changing the host clock.
		if laterTimer {
			e.cutoff = early.UTC()
		} else {
			ticket.deadline = early
			e.deadline = early
		}
		if e.ObserveProposal(ticket, early.Add(-time.Nanosecond)) != early.UTC() {
			t.Fatal("lost final usable instant")
		}
		if !e.ObserveProposal(ticket, early).IsZero() || !e.stopped {
			t.Fatal("expiry supplied a lookup deadline")
		}
	}
}

func TestRecoveryClockExpiryBeforeJoinIsFinal(t *testing.T) {
	e, start := recoveryFixture(t)
	ticket, err := e.Begin(1, start.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !e.ObserveProposal(ticket, ticket.Deadline()).IsZero() || !e.Owns(ticket) {
		t.Fatal("early check discarded the physical obligation")
	}
	failure := errors.New("physical join")
	if e.Reject(ticket, failure) != failure {
		t.Fatal("lost physical failure")
	}
	earlier := start.Add(2 * time.Second)
	if e.CanRetry(earlier) {
		t.Fatal("reoffered recovery after expiry during preparation")
	}
	if next, err := e.Begin(1, earlier); next != nil || !errors.Is(err, ErrRecoveryExhausted) {
		t.Fatal("reopened the proposal budget after join")
	}
}
