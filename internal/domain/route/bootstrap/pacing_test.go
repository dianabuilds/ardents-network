package bootstrap

import (
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/channel"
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
		err = other.charge(now, frame)
		wait, ok := err.(*channel.BootstrapDelay)
		if !ok || b.credit != left*creditScale || !wait.Until.After(now) {
			t.Fatal("missing refusal or premature debit", err)
		}
		if first.charge(wait.Until.Add(-time.Nanosecond), frame) == nil {
			t.Fatal("early debit")
		}
		if err := first.charge(wait.Until, frame); err != nil {
			t.Fatal(err)
		}
		if other.charge(wait.Until, frame) == nil {
			t.Fatal("delay promised shared credit twice")
		}
		if err := terminal.emitLocked(wait.Until); err != nil {
			t.Fatal(err)
		}
	}
}
