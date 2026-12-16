package bootstrap

import (
	"testing"
	"time"
)

func TestBootstrapPacingExactSharedDebit(t *testing.T) {
	for _, left := range []uint64{596, 1092, 1953, 12499} {
		now := time.Unix(123, 0)
		b := newBudget(now)
		terminal, err := b.holdTerminationLocked(now, now.Add(Lifetime))
		if err != nil {
			t.Fatal(err)
		}
		first, err := b.Adjacency().reserve(now, now.Add(Lifetime))
		if err != nil {
			t.Fatal(err)
		}
		other, err := b.Adjacency().reserve(now, now.Add(Lifetime))
		if err != nil {
			t.Fatal(err)
		}
		if err := first.charge(now, LaneBytes-b.held-left); err != nil {
			t.Fatal(err)
		}
		const frame = 16384
		wait, err := other.chargeLocked(now, frame)
		if err == nil || b.credit != left*creditScale || !wait.After(now) {
			t.Fatal("missing refusal or premature debit", err)
		}
		short, err := b.Adjacency().reserve(now, wait)
		if err != nil {
			t.Fatal(err)
		}
		if retry, err := short.chargeLocked(now, frame); err == nil || !retry.IsZero() {
			t.Fatal("wait would outlive the claim", retry, err)
		}
		short.ReleaseAfterJoin()
		if first.charge(wait.Add(-time.Nanosecond), frame) == nil {
			t.Fatal("early debit")
		}
		if err := first.charge(wait, frame); err != nil {
			t.Fatal(err)
		}
		if other.charge(wait, frame) == nil {
			t.Fatal("delay promised shared credit twice")
		}
		if err := terminal.emitLocked(wait); err != nil {
			t.Fatal(err)
		}
	}
}
