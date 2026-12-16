//go:build linux || darwin

package session_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/session"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// Use fixed Network facts and real selection journals. No admission or dial
// is needed to observe a choice committed before the operation returns.
func TestPrefixCancellationPreservesSelection(t *testing.T) {
	view := prefixSelectionView(t)
	for _, path := range []string{"Prefix", "Bootstrap", "JOIN"} {
		for _, stage := range []string{"opening Entry", "borrowing Interior", "before Entry", "after Entry", "after Interior"} {
			t.Run(path+"/"+stage, func(t *testing.T) {
				checkPrefixCancellation(t, view, path, stage)
			})
		}
	}
}

// Keep derived interruption pending while the original caller is
// already canceled. Neither parent nor opening may authorize a write.
func TestJoinSelectionChecksOriginalCallers(t *testing.T) {
	view := prefixSelectionView(t)
	for _, path := range []string{"JOIN parent", "JOIN opening"} {
		for _, stage := range []string{"before Entry", "after Entry"} {
			t.Run(path+"/"+stage, func(t *testing.T) {
				checkPrefixCancellation(t, view, path, stage)
			})
		}
	}
}

func checkPrefixCancellation(t *testing.T, view network.RuntimeView, path, stage string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plan := funding.Plan{
		EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"),
		Domain: 1, Deadline: time.Now().UTC().Add(time.Minute).Truncate(time.Second),
	}
	if path == "Prefix" {
		plan.Domain = 3
	}

	calls := 0
	current := func() (network.RuntimeView, error) {
		calls++
		return view, nil
	}
	open := func() *selection.Owner {
		t.Helper()
		owner, err := selection.Open(t.Context(), selection.Config{
			EntryRoot: plan.EntryRoot, InteriorRoot: plan.InteriorRoot, Domain: plan.Domain, Current: current,
		})
		if err != nil {
			t.Fatal(err)
		}
		return owner
	}
	if err := open().Close(); err != nil {
		t.Fatal(err)
	}
	entry := selectionFloor(t, plan.EntryRoot)
	interior := selectionFloor(t, plan.InteriorRoot)
	if !strings.HasPrefix(entry, "1 ") || !strings.HasPrefix(interior, "1 ") {
		t.Fatal("expected empty histories")
	}

	// Count setup separately. Selection observes before each write and
	// once more after both. Cancel synchronously inside that observation.
	setupCalls := calls
	at := map[string]int{
		"opening Entry": 1, "borrowing Interior": 2,
		"before Entry": setupCalls + 1, "after Entry": setupCalls + 2, "after Interior": setupCalls + 3,
	}[stage]
	calls = 0
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	observe := func() (network.RuntimeView, error) {
		v, err := current()
		if calls == at {
			cancel()
		}
		return v, err
	}
	authority := funding.Observe(observe, nil, funding.PresentationGuard(observe))
	holder := &stock.Owner{}
	var p session.Prefix
	switch path {
	case "Prefix":
		p, err = session.OpenPrefix(ctx, plan, authority, holder)
	case "Bootstrap":
		p, err = session.OpenBootstrap(ctx, plan, authority, holder)
	case "JOIN", "JOIN parent", "JOIN opening":
		parent, opening := t.Context(), ctx
		switch {
		case at <= setupCalls:
			parent = ctx
		case path == "JOIN parent":
			parent, opening = channel.WithRequest(ctx, t.Context()), t.Context()
		case path == "JOIN opening":
			opening = channel.WithRequest(ctx, t.Context())
		}
		var owner session.JoinContext
		owner, err = session.OpenJoinContext(parent, plan, authority, holder)
		if err == nil {
			p, err = owner.Open(opening)
			if closeErr := owner.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
		}
	}
	if p.Retained() || !errors.Is(err, context.Canceled) {
		t.Errorf("expected canceled opening without Prefix, got %v", err)
	}
	if calls != at {
		t.Errorf("observations = %d, canceled at %d", calls, at)
	}

	// Reacquisition proves both leases were released. Compare the full
	// content-addressed floors before and after independent selection.
	reopened := open()
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	}()
	gotEntry := selectionFloor(t, plan.EntryRoot)
	gotInterior := selectionFloor(t, plan.InteriorRoot)
	wantEntry := stage == "after Entry" || stage == "after Interior"
	wantInterior := stage == "after Interior"
	if (gotEntry != entry) != wantEntry || (gotInterior != interior) != wantInterior {
		t.Fatalf("reopened Entry/Interior generations = %s/%s", strings.Fields(gotEntry)[0], strings.Fields(gotInterior)[0])
	}
	if _, err := reopened.SelectContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	finalEntry := selectionFloor(t, plan.EntryRoot)
	finalInterior := selectionFloor(t, plan.InteriorRoot)
	if !strings.HasPrefix(finalEntry, "2 ") || !strings.HasPrefix(finalInterior, "2 ") {
		t.Fatal("retry did not complete both choices")
	}
	if wantEntry && finalEntry != gotEntry || wantInterior && finalInterior != gotInterior {
		t.Fatal("retry changed a committed choice")
	}
}

func selectionFloor(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "watermark"))
	if err != nil || len(strings.Fields(string(data))) != 2 {
		t.Fatal("selection watermark unavailable", err)
	}
	return string(data)
}

func prefixSelectionView(t *testing.T) network.RuntimeView {
	t.Helper()
	now := time.Unix(1900000000, 0).UTC()
	p := network.ProfileBinding{Network: [32]byte{1}, Generation: [32]byte{2}, EpochDigest: [32]byte{3}, Digest: [32]byte{4}, Epoch: 1, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour)}
	var assignments []network.Assignment
	var records []network.NodeRecord
	for _, domain := range []uint8{1, 3} {
		name := "initiator"
		if domain == 3 {
			name = "responder"
		}
		for _, subrole := range []uint8{1, 1, 2, 2} {
			id := byte(len(records) + 1)
			r := network.NodeRecord{NodeID: [32]byte{id}, RecordDigest: [32]byte{id + 20}, PublicKey: [32]byte{id + 40}, FamilyID: [32]byte{id + 60}, Generation: 1, Capacity: 1, Assignment: name, CarrierProfile: "ardents-carrier-tcp-tls-v2", ValidFrom: p.NotBefore, ValidUntil: p.NotAfter, AssignmentNotAfter: p.NotAfter}
			records = append(records, r)
			assignments = append(assignments, network.Assignment{NodeID: r.NodeID, RecordDigest: r.RecordDigest, Generation: 1, RoleDomain: domain, Subrole: subrole})
		}
	}
	members, err := network.BindMembership(p, assignments, records)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := network.BindAcceptedState(network.EpochFacts{Network: p.Network, Number: p.Epoch, Digest: p.EpochDigest, ValidFrom: p.NotBefore, ValidUntil: p.NotAfter}, p.Generation, network.ProfileFacts{ProfileBinding: p, IssuanceAuthorityKey: [32]byte{7}, IssuerNodeID: records[0].NodeID, IssuerDutyGeneration: 1, TokenKeys: []network.TokenKey{{WindowStart: now, Class: 1, SPKI: [346]byte{1}}}}, members)
	if err != nil {
		t.Fatal(err)
	}
	clock, err := network.ConfirmTime(network.ClockEvidence{Wall: now, Independent: now}, 0)
	if err != nil {
		t.Fatal(err)
	}
	view, err := accepted.Observe(clock)
	if err != nil {
		t.Fatal(err)
	}
	return view
}
