package selection

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
)

// A live Forward grant cannot extend selection for unrelated terminal OPENs.
// The two destination duties and Network remain valid across the local cutoff.
func TestPaidDestinationsKeepOriginalSelectionCutoff(t *testing.T) {
	start := time.Unix(1900000000, 0).UTC()
	viewAt := func(at time.Time) network.RuntimeView {
		view, _, _ := rendezvousModelAt(t, start, at, func(p *network.ProfileFacts, nodes []network.NodeRecord, duties []network.Assignment) {
			p.PermissionSignerKey = [32]byte{110}
			p.ScheduleSignerKey = [32]byte{111}
			p.AuthorizationNodeID = nodes[10].NodeID
			duties[10].Subrole = 7
		})
		return view
	}
	view := viewAt(start)
	root := ownedRootFixture(t)
	owner, err := Open(Config{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"), Domain: 1,
		Current: func() (network.RuntimeView, error) { return view, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := owner.Close(); err != nil {
			t.Error(err)
		}
	})
	leg, err := owner.Select()
	if err != nil {
		t.Fatal(err)
	}
	if !leg.NotAfter.Equal(start.Add(30 * time.Minute)) {
		t.Fatal("fixture needs the original Interior selection cutoff")
	}
	for _, offset := range []time.Duration{-time.Second, 0, time.Second} {
		at := leg.NotAfter.Add(offset)
		view = viewAt(at)
		for _, id := range [][32]byte{leg.Entry.NodeID, leg.Interior.NodeID, view.AuthorizationNodeID(), view.IssuerNodeID()} {
			if _, err := view.Member(id, at); err != nil {
				t.Fatal("Network duty expired before the selection check", err)
			}
		}
		if err := leg.CheckRetainedDuties(view, at); err != nil {
			t.Fatal("expired selection invalidated unchanged receiving duties", err)
		}
		changed := leg
		changed.InteriorMember.RecordDigest[0] ^= 1
		if err := changed.CheckRetainedDuties(view, at); err == nil {
			t.Fatal("changed original Interior accepted for continued use")
		}
		_, signerErr := leg.AuthorizationDuty(view)
		_, issuerErr := leg.IssuerDuty(view)
		want := offset < 0
		if (signerErr == nil) != want || (issuerErr == nil) != want {
			t.Fatalf("paid destination selection at cutoff%+v: signer %v, issuer %v", offset, signerErr, issuerErr)
		}
	}
	renewed, err := owner.SelectContext(t.Context())
	if err != nil {
		t.Fatal("scheduled selection", err)
	}
	if !renewed.NotAfter.After(leg.NotAfter) {
		t.Fatal("payment selection retained expired bounds")
	}
	if _, err := renewed.AuthorizationDuty(view); err != nil {
		t.Fatal("new selection refused signer", err)
	}
	if _, err := renewed.IssuerDuty(view); err != nil {
		t.Fatal("new selection refused issuer", err)
	}
}
