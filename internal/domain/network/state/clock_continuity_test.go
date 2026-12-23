package state

import (
	"crypto/ed25519"
	"crypto/sha256"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state/journal"
)

func TestInitialClockReadDoesNotAdvanceOpening(t *testing.T) {
	key, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		first := true
		input := Config{Root: root, Threshold: 1, ClosedProfileAuthority: key,
			Authorities:  map[[32]byte]ed25519.PublicKey{sha256.Sum256(key): key},
			ObserveClock: time.Now, Clock: func() time.Time {
				if first {
					first = false
					time.Sleep(time.Second)
				}
				return time.Now()
			}}
		resolved, err := validateConfig(input)
		if err != nil {
			t.Fatal(err)
		}
		defer resolved.source.Close()
		got, err := trustedNow(resolved, journal.Record{})
		if err != nil || !got.Equal(time.Now()) {
			t.Fatalf("initial read counted twice: observed %v, actual %v, error %v", got, time.Now(), err)
		}
	})
}

func TestRuntimeWitnessExpiresOnLocalElapsedBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner, raw := closedProfileStoreFixture(t)
		if _, err := owner.AcceptClosedProfile(raw); err != nil {
			t.Fatal(err)
		}
		witness, err := owner.CurrentRuntimeWitness()
		if err != nil {
			t.Fatal(err)
		}
		view := witness.View()
		remaining := view.Profile().NotAfter.Sub(view.ObservedAt())
		if remaining <= time.Second {
			t.Fatal("fixture lacks validity")
		}
		owner.config.clock = func() time.Time { t.Fatal("callback during local commit"); return time.Time{} }
		owner.config.observe = owner.config.clock
		time.Sleep(remaining - time.Nanosecond)
		if err := witness.CheckCommit(view.ProfileBinding()); err != nil {
			t.Fatal("early refusal", err)
		}
		time.Sleep(time.Nanosecond)
		if err := witness.CheckCommit(view.ProfileBinding()); err == nil {
			t.Fatal("local calendar behind confirmed observation kept expired witness live")
		}
		if !witness.original.retired.Load() {
			t.Fatal("expired handoff did not retire the original admission")
		}
	})
}

func TestOfflineSnapshotLosesFreshnessWithClockEvidence(t *testing.T) {
	owner, _ := closedProfileStoreFixture(t)
	before, err := owner.Current()
	if err != nil || before.Freshness != "fresh" {
		t.Fatalf("positive control: %q %v", before.Freshness, err)
	}
	// The local calendar still lands inside the signed Epoch. Losing
	// corroboration must not leave a fresh status for an offline owner.
	clock := owner.config.clock
	calls := 0
	owner.config.clock = func() time.Time { calls++; return clock() }
	owner.config.observe = func() time.Time { return time.Time{} }
	after, err := owner.Current()
	if err != nil || after.Freshness != "clock-uncertain" || after.Digest != before.Digest || calls != 1 {
		t.Fatalf("offline observation: %q samples=%d error=%v", after.Freshness, calls, err)
	}
	owner.config.observe = clock
	recovered, err := owner.Current()
	if err != nil || recovered.Freshness != "fresh" || recovered.Digest != before.Digest {
		t.Fatalf("restored observation: %q %v", recovered.Freshness, err)
	}
}

func TestClosedRuntimeRejectsClockIOAcrossExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner, raw := closedProfileStoreFixture(t)
		if _, err := owner.AcceptClosedProfile(raw); err != nil {
			t.Fatal(err)
		}
		original, err := owner.CurrentRuntimeWitness()
		if err != nil {
			t.Fatal(err)
		}
		now := original.View().Profile().NotAfter.Add(-time.Second)
		owner.config.clock = func() time.Time { return now }
		owner.config.observe = func() time.Time {
			time.Sleep(time.Second)
			now = now.Add(time.Second)
			return now
		}
		if _, err := owner.CurrentRuntimeWitness(); err == nil {
			t.Fatal("clock I/O crossed profile expiry")
		}
		if original.CheckCommit(original.View().ProfileBinding()) == nil {
			t.Fatal("failed observation did not retire witness")
		}
	})
}
