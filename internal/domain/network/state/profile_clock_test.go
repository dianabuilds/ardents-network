package state

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
)

func TestProfileIntakeRequiresConfirmedTime(t *testing.T) {
	for _, name := range []string{"missing", "no-wall", "past-floor", "expires-during-sample"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				owner, raw := closedProfileStoreFixture(t)
				clock := owner.config.clock
				switch name {
				case "missing":
					owner.config.observe = func() time.Time { return time.Time{} }
				case "no-wall":
					owner.config.clock = func() time.Time { return time.Time{} }
				case "past-floor":
					owner.distribution.TrustedTimeFloor = clock().Unix() + 4
				case "expires-during-sample":
					end := owner.current.Header.ValidUntil
					owner.config.clock = func() time.Time { return end.Add(-time.Second) }
					owner.config.observe = func() time.Time { time.Sleep(time.Second); return end }
				}
				if receipt, err := owner.AcceptClosedProfile(raw); err == nil || receipt != (ProfileReceipt{}) {
					t.Fatal("profile intake succeeded without current time", err)
				}
				record, data, err := owner.storage.LoadClosedProfile(owner.current.Header.Digest)
				if err != nil || record != (durable.ClosedProfileState{}) || len(data) != 0 {
					t.Fatal("refused intake changed history", err)
				}
				if name == "expires-during-sample" {
					return
				}
				fresh := func() time.Time { return clock().Add(4 * time.Second) }
				owner.config.clock, owner.config.observe = fresh, fresh
				if _, err := owner.AcceptClosedProfile(raw); err != nil {
					t.Fatal("fresh retry", err)
				}
			})
		})
	}
}

func TestProfileDuplicateCannotIgnoreClockLoss(t *testing.T) {
	owner, raw := closedProfileStoreFixture(t)
	first, err := owner.AcceptClosedProfile(raw)
	if err != nil {
		t.Fatal(err)
	}
	w, err := owner.CurrentRuntimeWitness()
	if err != nil {
		t.Fatal(err)
	}
	owner.config.observe = func() time.Time { return time.Time{} }
	if _, err := owner.AcceptClosedProfile(raw); err == nil {
		t.Fatal("repeated acceptance without corroboration")
	}
	if w.CheckCommit(w.View().ProfileBinding()) == nil {
		t.Fatal("lost evidence retained handoff")
	}
	owner.config.observe = owner.config.clock
	again, err := owner.AcceptClosedProfile(raw)
	if err != nil || first != again {
		t.Fatal("duplicate changed identity", err)
	}
	later, err := owner.CurrentRuntimeWitness()
	if err != nil || w.SameOriginal(later) {
		t.Fatal("revived a retired admission", err)
	}
}

func TestProfileConflictPreservedOnClockLoss(t *testing.T) {
	owner, first := closedProfileStoreFixture(t)
	original, err := owner.AcceptClosedProfile(first)
	if err != nil {
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, ed25519.SeedSize))
	member := owner.current.Candidates[0]
	second := testClosedProfile(t, key, owner.current.Snapshot.NetworkID, original.Generation, original.EpochDigest, owner.config.clock(),
		[]closedProfileNode{{nodeID: member.NodeID, recordDigest: member.RecordDigest, generation: member.RecordGeneration, domain: 2, subrole: 6}})
	owner.config.observe = func() time.Time { return time.Time{} }
	if _, err := owner.AcceptClosedProfile(second); err == nil {
		t.Fatal("accepted conflict")
	}
	stored, raw, err := owner.storage.LoadClosedProfile(original.Generation)
	if err != nil || stored.Conflict != sha256.Sum256(second) || stored.Accepted != original.Digest || !bytes.Equal(raw, first) {
		t.Fatal("lost signed conflict", err)
	}
	owner.config.observe = owner.config.clock
	if _, err := owner.CurrentRuntime(); err == nil {
		t.Fatal("clock recovery erased conflict")
	}
}

func TestProfileDuplicateRetiresAtFirstClockBoundary(t *testing.T) {
	for _, name := range []string{"before", "expiry", "malformed"} {
		t.Run(name, func(t *testing.T) {
			owner, raw := closedProfileStoreFixture(t)
			if _, err := owner.AcceptClosedProfile(raw); err != nil {
				t.Fatal(err)
			}
			w, err := owner.CurrentRuntimeWitness()
			if err != nil {
				t.Fatal(err)
			}
			p := w.View().ProfileBinding()
			clock := owner.config.clock
			switch name {
			case "expiry":
				owner.config.clock = func() time.Time { return p.NotAfter }
			case "before":
				owner.config.clock = func() time.Time { return p.NotBefore.Add(-time.Nanosecond) }
			case "malformed":
				raw = raw[:len(raw)-1]
			}
			if _, err := owner.AcceptClosedProfile(raw); err == nil {
				t.Fatal("invalid intake")
			}
			owner.config.clock = clock
			keep := name == "malformed"
			if (w.CheckCommit(p) == nil) != keep {
				t.Fatal("wrong handoff after rejected intake")
			}
			next, err := owner.CurrentRuntimeWitness()
			if err != nil || w.SameOriginal(next) != keep {
				t.Fatal("wrong original after fresh observation", err)
			}
		})
	}
}
