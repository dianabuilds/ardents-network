package selection

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route"
)

// Real selection roots, supplied Network facts. The successor offers two
// different eligible Entry nodes so either CSPRNG order exercises rotation.
func rotationView(t *testing.T, start, observed time.Time, successor bool) network.RuntimeView {
	t.Helper()
	view, _, _ := rendezvousModelAt(t, start, observed, func(p *network.ProfileFacts, rows []network.NodeRecord, assignments []network.Assignment) {
		p.NotAfter = start.Add(12 * time.Hour)
		for i := range rows {
			rows[i].ValidUntil, rows[i].AssignmentNotAfter = p.NotAfter, p.NotAfter
		}
		if successor {
			p.Epoch++
			p.Generation[0]++
			p.EpochDigest[0]++
			p.Digest[0]++
			for i := range 2 {
				rows[i].NodeID[0] += 20
				rows[i].PublicKey[0] += 20
				rows[i].RecordDigest[0] += 20
				assignments[i].NodeID, assignments[i].RecordDigest = rows[i].NodeID, rows[i].RecordDigest
			}
		}
	})
	return view
}

func TestSelectionScheduledEntryRotation(t *testing.T) {
	for _, scenario := range []string{"first call", "cancel and reopen", "v1 overhang"} {
		t.Run(scenario, func(t *testing.T) {
			start := time.Unix(1900000000, 0).UTC()
			end := start.Add(6 * time.Hour)
			late := end.Add(-10 * time.Minute)
			view := rotationView(t, start, start, false)
			root := ownedRootFixture(t)
			var cancel context.CancelFunc
			observations := 0
			config := Config{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"), Domain: 1,
				Current: func() (network.RuntimeView, error) {
					if cancel != nil {
						observations++
						if observations == 2 {
							cancel()
						}
					}
					return view, nil
				}}
			open := func() *Owner {
				t.Helper()
				owner, err := Open(t.Context(), config)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := owner.Close(); err != nil {
						t.Error(err)
					}
				})
				return owner
			}
			owner := open()
			if _, err := owner.SelectContext(t.Context()); err != nil {
				t.Fatal(err)
			}
			original := owner.entries.state.Sets[0]
			if original.NotAfter != end || !original.Members[0].NotAfter.After(end) {
				t.Fatal("fixture needs the full set to expire before its first Node")
			}
			view = rotationView(t, start, late, false)
			if _, err := owner.SelectContext(t.Context()); err != nil {
				t.Fatal(err)
			}
			if scenario == "v1 overhang" {
				// Encode the v1 record written before the Entry deadline was
				// applied. It contains member bindings but no parent set horizon.
				old := owner.interior.record
				old.Set.NotAfter = late.Add(30 * time.Minute)
				if err := owner.interior.commit(t.Context(), old); err != nil {
					t.Fatal(err)
				}
			}
			if err := owner.Close(); err != nil {
				t.Fatal(err)
			}
			owner = open()
			before := owner.interior.record
			if before.Set.Chosen != late || before.Entries != [2]route.Member{route.Member(original.Members[0]), route.Member(original.Members[1])} {
				t.Fatal("reopened the wrong Interior choice")
			}
			if scenario != "v1 overhang" && before.Set.NotAfter != end {
				t.Errorf("durable Interior exceeds Entry horizon by %v", before.Set.NotAfter.Sub(end))
			}
			leg, err := owner.SelectContext(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if leg.NotAfter != end || leg.Check(view, end) == nil || owner.interior.record != before {
				t.Errorf("retained Leg exceeds Entry horizon by %v or changed durable history", leg.NotAfter.Sub(end))
			}
			view = rotationView(t, start, end, true)
			if scenario == "cancel and reopen" {
				var ctx context.Context
				ctx, cancel = context.WithCancel(t.Context())
				_, err := owner.SelectContext(ctx)
				cancel()
				cancel = nil
				committed := owner.entries.state
				if !errors.Is(err, context.Canceled) || observations != 2 || committed.Generation != 3 || committed.Sets[0].Chosen != end || owner.interior.record != before {
					t.Fatal("cancellation crossed the Entry/Interior commit boundary", err)
				}
				if err := owner.Close(); err != nil {
					t.Fatal(err)
				}
				owner = open()
				if owner.entries.state != committed || owner.interior.record != before {
					t.Fatal("reopen lost the committed Entry or changed Interior")
				}
			}
			if scenario == "v1 overhang" {
				for _, at := range []time.Time{end, before.Set.NotAfter.Add(-time.Second)} {
					view = rotationView(t, start, at, true)
					if _, err := owner.SelectContext(t.Context()); err == nil || owner.interior.record != before || owner.entries.state.Generation != 3 {
						t.Fatal("v1 mismatch changed a retained generation or issued a Leg", err)
					}
				}
				view = rotationView(t, start, before.Set.NotAfter, true)
			}
			leg, err = owner.SelectContext(t.Context())
			if err != nil {
				t.Fatal("first selection at the recorded boundary", err)
			}
			next := owner.entries.state.Sets[0]
			wantPair := [2]route.Member{route.Member(next.Members[0]), route.Member(next.Members[1])}
			if owner.entries.state.Generation != 3 || next.Chosen != end || next.Members == original.Members ||
				owner.interior.record.Generation != before.Generation+1 || owner.interior.record.Entries != wantPair ||
				leg.Entry.NodeID != wantPair[0].NodeID || leg.Interior.NodeID != owner.interior.record.Set.Members[0].NodeID {
				t.Fatal("rotation did not use the already committed Entry pair")
			}
		})
	}
}
