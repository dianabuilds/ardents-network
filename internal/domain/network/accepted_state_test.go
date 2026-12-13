package network_test

import (
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
)

func TestAcceptedStateRejectsMixedGenerationsAndProfiles(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	profile := membershipProfile(now)
	assignments, records := membershipInputs(now)
	// A current member may have a shorter interval than the independently
	// signed profile. Its work is bounded by its Record, not by rewriting the
	// profile or refusing all use before that member actually expires.
	records[0].ValidUntil = now.Add(30 * time.Second)
	membership, err := network.BindMembership(profile, assignments, records)
	if err != nil {
		t.Fatal(err)
	}
	epoch := network.EpochFacts{Network: profile.Network, Number: profile.Epoch, Digest: profile.EpochDigest, ValidFrom: profile.NotBefore, ValidUntil: profile.NotAfter}
	publicProfile := network.ProfileFacts{ProfileBinding: profile, IssuanceAuthorityKey: [32]byte{7},
		IssuerNodeID: records[0].NodeID, IssuerDutyGeneration: records[0].Generation,
		TokenKeys: []network.TokenKey{{WindowStart: now, Class: 1, SPKI: [346]byte{1}}}}
	for _, defect := range []string{"network", "generation", "Epoch digest", "Epoch number", "profile digest", "window"} {
		t.Run(defect, func(t *testing.T) {
			mixed := profile
			switch defect {
			case "network":
				mixed.Network = [32]byte{9}
			case "generation":
				mixed.Generation = [32]byte{9}
			case "Epoch digest":
				mixed.EpochDigest = [32]byte{9}
			case "Epoch number":
				mixed.Epoch++
			case "profile digest":
				mixed.Digest = [32]byte{9}
			case "window":
				mixed.NotAfter = epoch.ValidUntil.Add(time.Second)
			}
			mixedPublic := publicProfile
			mixedPublic.ProfileBinding = mixed
			if _, err := network.BindAcceptedState(epoch, profile.Generation, mixedPublic, membership); err == nil {
				t.Fatal("mixed authority accepted")
			}
		})
	}
	accepted, err := network.BindAcceptedState(epoch, profile.Generation, publicProfile, membership)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := accepted.Observe(network.TrustedTime{}); err == nil {
		t.Fatal("missing time observation accepted")
	}
	for _, instant := range []time.Time{profile.NotBefore.Add(-time.Nanosecond), profile.NotAfter} {
		observed, err := network.ConfirmTime(network.ClockEvidence{Wall: instant, Independent: instant}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := accepted.Observe(observed); err == nil {
			t.Fatal("unavailable profile observed")
		}
	}
	observed, err := network.ConfirmTime(network.ClockEvidence{Wall: now, Independent: now}, 0)
	if err != nil {
		t.Fatal(err)
	}
	view, err := accepted.Observe(observed)
	if err != nil {
		t.Fatal(err)
	}
	duty, err := view.RetainDuty(records[0].NodeID, now)
	if err != nil || duty.Epoch != epoch || duty.Generation != profile.Generation || duty.RecordGeneration != records[0].Generation {
		t.Fatalf("retained duty did not come from this observation: %+v / %v", duty, err)
	}
	if _, err := view.RetainDuty([32]byte{255}, now); err == nil {
		t.Fatal("retained unknown participant")
	}
	if _, err := (network.RuntimeView{}).RetainDuty(records[0].NodeID, now); err == nil {
		t.Fatal("retained duty from zero observation")
	}
	if err := view.MatchDuty(duty, now); err != nil {
		t.Fatalf("positive duty binding: %v", err)
	}
	for _, defect := range []string{"Epoch start", "Epoch end", "Record start", "Record end"} {
		t.Run(defect, func(t *testing.T) {
			changed := duty
			switch defect {
			case "Epoch start":
				changed.Epoch.ValidFrom = changed.Epoch.ValidFrom.Add(-time.Second)
			case "Epoch end":
				changed.Epoch.ValidUntil = changed.Epoch.ValidUntil.Add(time.Second)
			case "Record start":
				changed.RecordValidFrom = changed.RecordValidFrom.Add(-time.Second)
			case "Record end":
				changed.RecordValidUntil = changed.RecordValidUntil.Add(time.Second)
			}
			if err := view.MatchDuty(changed, now); err == nil {
				t.Fatal("caller altered an authenticated interval")
			}
		})
	}
	if err := view.MatchDuty(duty, records[0].ValidUntil); err == nil {
		t.Fatal("expired member retained duty authority under a live profile")
	}
	t.Run("independent observation times", func(t *testing.T) {
		expiry := records[0].ValidUntil
		clock, err := network.ConfirmTime(network.ClockEvidence{Wall: expiry, Independent: expiry}, 0)
		if err != nil {
			t.Fatal(err)
		}
		later, err := accepted.Observe(clock)
		if err != nil {
			t.Fatal(err)
		}
		// An earlier caller time must not revive a member that had expired
		// when the later view was created.
		if _, err := later.Member(duty.NodeID, now); err == nil {
			t.Fatal("expired member found by ID")
		}
		if _, err := later.MemberByKey(duty.PublicKey, now); err == nil {
			t.Fatal("expired member found by key")
		}
		if later.Members()[0].Current(now) || later.MatchDuty(duty, now) == nil {
			t.Fatal("expired member regained duty")
		}
		if !view.Members()[0].Current(now) || view.MatchDuty(duty, now) != nil {
			t.Fatal("later observation changed the earlier view")
		}
	})
	duty.RecordGeneration++
	if err := view.MatchDuty(duty, now); err == nil {
		t.Fatal("old assignment accepted")
	}
	if err := view.Check(profile.NotAfter); err == nil {
		t.Fatal("observation became a permanent lease")
	}
	if err := (network.RuntimeView{}).Check(now); err == nil {
		t.Fatal("zero observation accepted")
	}
}

func TestMatchDutyChecksProfileExpiryWhileEpochAndMemberAreCurrent(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	binding := membershipProfile(now)
	binding.NotAfter = now.Add(10 * time.Second)
	assignments, records := membershipInputs(now)
	membership, err := network.BindMembership(binding, assignments, records)
	if err != nil {
		t.Fatal(err)
	}
	epoch := network.EpochFacts{Network: binding.Network, Number: binding.Epoch, Digest: binding.EpochDigest, ValidFrom: binding.NotBefore, ValidUntil: now.Add(time.Minute)}
	profile := network.ProfileFacts{ProfileBinding: binding, IssuanceAuthorityKey: [32]byte{7},
		IssuerNodeID: records[0].NodeID, IssuerDutyGeneration: records[0].Generation,
		TokenKeys: []network.TokenKey{{WindowStart: now, Class: 1, SPKI: [346]byte{1}}}}
	accepted, err := network.BindAcceptedState(epoch, binding.Generation, profile, membership)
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
	duty, err := view.RetainDuty(records[0].NodeID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := view.MatchDuty(duty, binding.NotAfter.Add(-time.Nanosecond)); err != nil {
		t.Fatalf("before profile expiry: %v", err)
	}
	beforeExpiry := binding.NotAfter.Add(-time.Nanosecond)
	current, err := view.Member(duty.NodeID, beforeExpiry)
	if err != nil {
		t.Fatal(err)
	}
	if matched, err := view.MemberForDuty(duty, beforeExpiry); err != nil || matched != current {
		t.Fatalf("matching duty did not return the same current member: %v", err)
	}
	if _, err := membership.Observe(now).Member(duty.NodeID, binding.NotAfter); err != nil {
		t.Fatalf("member must remain current at profile expiry: %v", err)
	}
	if err := view.MatchDuty(duty, binding.NotAfter); err == nil {
		t.Fatal("matching an existing duty accepted the expired profile")
	}
	if matched, err := view.MemberForDuty(duty, binding.NotAfter); err == nil || matched != (network.Member{}) {
		t.Fatal("expired profile returned member facts", err)
	}
	changed := duty
	changed.RecordGeneration++
	if matched, err := view.MemberForDuty(changed, beforeExpiry); err == nil || matched != (network.Member{}) {
		t.Fatal("changed duty returned member facts", err)
	}
}

func TestRuntimeProfileOwnsCopiedInventoryAndExactIssuerBinding(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	binding := membershipProfile(now)
	assignments, records := membershipInputs(now)
	otherRecord := records[0]
	otherRecord.NodeID, otherRecord.RecordDigest, otherRecord.PublicKey = [32]byte{20}, [32]byte{21}, [32]byte{22}
	otherAssignment := assignments[0]
	otherAssignment.NodeID, otherAssignment.RecordDigest = otherRecord.NodeID, otherRecord.RecordDigest
	assignments = append(assignments, otherAssignment)
	records = append(records, otherRecord)
	// Profile authority survives one unavailable member. Issuance checks that
	// issuer's live assignment separately at its effect points.
	records[0].ValidUntil = now.Add(-time.Second)
	membership, err := network.BindMembership(binding, assignments, records)
	if err != nil {
		t.Fatal(err)
	}
	epoch := network.EpochFacts{Network: binding.Network, Number: binding.Epoch, Digest: binding.EpochDigest,
		ValidFrom: binding.NotBefore, ValidUntil: binding.NotAfter}
	profile := network.ProfileFacts{ProfileBinding: binding, IssuanceAuthorityKey: [32]byte{7},
		IssuerNodeID: records[0].NodeID, IssuerDutyGeneration: records[0].Generation,
		TokenKeys: []network.TokenKey{{WindowStart: now, Class: 1, SPKI: [346]byte{1}}}}
	for _, defect := range []string{"issuer", "duty", "authority", "missing keys", "unbounded keys"} {
		t.Run(defect, func(t *testing.T) {
			invalid := profile
			switch defect {
			case "issuer":
				invalid.IssuerNodeID = [32]byte{99}
			case "duty":
				invalid.IssuerDutyGeneration++
			case "authority":
				invalid.IssuanceAuthorityKey = [32]byte{}
			case "missing keys":
				invalid.TokenKeys = nil
			case "unbounded keys":
				invalid.TokenKeys = make([]network.TokenKey, 19)
			}
			if _, err := network.BindAcceptedState(epoch, binding.Generation, invalid, membership); err == nil {
				t.Fatal("unbound public profile accepted")
			}
		})
	}
	accepted, err := network.BindAcceptedState(epoch, binding.Generation, profile, membership)
	if err != nil {
		t.Fatal(err)
	}
	profile.TokenKeys[0].SPKI[0] = 99
	profile.TokenKeys[0].Class = 3
	observed, err := network.ConfirmTime(network.ClockEvidence{Wall: now, Independent: now}, 0)
	if err != nil {
		t.Fatal(err)
	}
	view, err := accepted.Observe(observed)
	if err != nil {
		t.Fatal(err)
	}
	public := view.Profile()
	if public.ProfileBinding != binding || public.IssuerNodeID != records[0].NodeID ||
		public.IssuerDutyGeneration != records[0].Generation || public.TokenKeys[0].SPKI[0] != 1 || public.TokenKeys[0].Class != 1 {
		t.Fatal("caller mutation changed accepted profile or its signed interval")
	}
	public.TokenKeys[0].SPKI[0] = 77
	public.TokenKeys = append(public.TokenKeys, network.TokenKey{})
	if again := view.Profile(); len(again.TokenKeys) != 1 || again.TokenKeys[0].SPKI[0] != 1 {
		t.Fatal("returned inventory aliases accepted authority")
	}
	if _, err := view.Member(profile.IssuerNodeID, now); err == nil {
		t.Fatal("expired issuer became a live member")
	}
	if _, err := view.Member(records[1].NodeID, now); err != nil {
		t.Fatalf("issuer expiry retired independent member: %v", err)
	}
}

// The identity accessors must return exactly the facts Profile() copies, and
// a caller mutating a returned Profile() copy cannot change later reads
// (audit NW-2 equivalence).
func TestRuntimeIdentityAccessorsEqualCopiedProfileFacts(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	binding := membershipProfile(now)
	assignments, records := membershipInputs(now)
	membership, err := network.BindMembership(binding, assignments, records)
	if err != nil {
		t.Fatal(err)
	}
	epoch := network.EpochFacts{Network: binding.Network, Number: binding.Epoch, Digest: binding.EpochDigest,
		ValidFrom: binding.NotBefore, ValidUntil: binding.NotAfter}
	keys := make([]network.TokenKey, 18)
	for i := range keys {
		keys[i] = network.TokenKey{WindowStart: now.Add(time.Duration(i) * time.Hour), Class: uint8(i%3 + 1), SPKI: [346]byte{byte(i)}}
	}
	profile := network.ProfileFacts{ProfileBinding: binding, IssuanceAuthorityKey: [32]byte{7},
		IssuerNodeID: records[0].NodeID, IssuerDutyGeneration: records[0].Generation, TokenKeys: keys}
	accepted, err := network.BindAcceptedState(epoch, binding.Generation, profile, membership)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := network.ConfirmTime(network.ClockEvidence{Wall: now, Independent: now}, 0)
	if err != nil {
		t.Fatal(err)
	}
	view, err := accepted.Observe(observed)
	if err != nil {
		t.Fatal(err)
	}
	public := view.Profile()
	if view.ProfileBinding() != public.ProfileBinding {
		t.Fatal("non-copying binding differs from the copied profile identity")
	}
	if view.IssuerNodeID() != public.IssuerNodeID {
		t.Fatal("non-copying issuer identity differs from the copied profile")
	}
	// Mutating the returned copy (identity fields and the full inventory)
	// must not reach the accepted value or later accessor reads.
	public.Network = [32]byte{99}
	public.Digest = [32]byte{99}
	public.NotAfter = now.Add(100 * time.Hour)
	public.IssuerNodeID = [32]byte{99}
	public.TokenKeys[0].SPKI[0] = 99
	public.TokenKeys = append(public.TokenKeys, network.TokenKey{})
	if view.ProfileBinding() != binding || view.IssuerNodeID() != records[0].NodeID {
		t.Fatal("caller mutation of a profile copy changed identity accessors")
	}
	again := view.Profile()
	if again.ProfileBinding != binding || again.IssuerNodeID != records[0].NodeID ||
		len(again.TokenKeys) != 18 || again.TokenKeys[0].SPKI[0] != 0 {
		t.Fatal("caller mutation of a profile copy changed the accepted profile")
	}
	// The zero observation exposes no identity, matching its invalid value.
	zero := network.RuntimeView{}
	if zero.ProfileBinding() != (network.ProfileBinding{}) || zero.IssuerNodeID() != [32]byte{} ||
		zero.ProfileBinding() != zero.Profile().ProfileBinding || zero.IssuerNodeID() != zero.Profile().IssuerNodeID {
		t.Fatal("zero observation exposed identity facts")
	}
}

func TestRecoveryDutiesBindAuthorityAndEveryMember(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	binding := membershipProfile(now)
	epoch := network.EpochFacts{Network: binding.Network, Number: binding.Epoch, Digest: binding.EpochDigest, ValidFrom: binding.NotBefore, ValidUntil: binding.NotAfter}
	bind := func(change string) network.AcceptedState {
		t.Helper()
		roles, records := membershipInputs(now)
		p := network.ProfileFacts{ProfileBinding: binding, IssuanceAuthorityKey: [32]byte{7},
			IssuerNodeID: records[0].NodeID, IssuerDutyGeneration: records[0].Generation,
			TokenKeys: []network.TokenKey{{WindowStart: now, Class: 1}}}
		switch change {
		case "authority":
			p.IssuanceAuthorityKey[0]++
		case "carrier":
			records[0].CarrierProfile = "ardents-carrier-quic-v2"
		case "family":
			records[0].FamilyID[0]++
		case "generation":
			records[0].Generation++
			roles[0].Generation++
			p.IssuerDutyGeneration++
		case "token window":
			p.TokenKeys[0].WindowStart = now.Add(time.Hour)
		}
		m, err := network.BindMembership(binding, roles, records)
		if err != nil {
			t.Fatal(err)
		}
		state, err := network.BindAcceptedState(epoch, binding.Generation, p, m)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	old := bind("")
	for _, change := range []string{"authority", "carrier", "family", "generation", "token window"} {
		next := bind(change)
		if old.SameRecoveryDuties(&next) != (change == "token window") {
			t.Errorf("unexpected recovery decision for %s", change)
		}
	}
	var empty network.AcceptedState
	if empty.SameRecoveryDuties(&empty) || old.SameRecoveryDuties(nil) {
		t.Fatal("unbound duties matched")
	}
}

func TestDelegatedStatePinsIssuerAndAuthorizationToDistinctDuties(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	binding := membershipProfile(now)
	roles, records := membershipInputs(now)
	records[0].Assignment = "rendezvous"
	roles[0].RoleDomain = 2
	roles[0].Subrole = 6
	auth := records[0]
	auth.NodeID = [32]byte{5}
	auth.FamilyID = [32]byte{6}
	auth.PublicKey = [32]byte{7}
	auth.RecordDigest = [32]byte{8}
	records = append(records, auth)
	roles = append(roles, network.Assignment{NodeID: auth.NodeID, RecordDigest: auth.RecordDigest, Generation: auth.Generation, RoleDomain: 2, Subrole: 7})
	profile := network.ProfileFacts{ProfileBinding: binding, IssuerNodeID: records[0].NodeID, IssuerDutyGeneration: 1, IssuanceAuthorityKey: [32]byte{10}, PermissionSignerKey: [32]byte{11}, ScheduleSignerKey: [32]byte{12}, AuthorizationNodeID: auth.NodeID, TokenKeys: []network.TokenKey{{WindowStart: now, Class: 1}}}
	epoch := network.EpochFacts{Network: binding.Network, Number: binding.Epoch, Digest: binding.EpochDigest, ValidFrom: binding.NotBefore, ValidUntil: binding.NotAfter}
	for _, defect := range []string{"valid", "shared-family", "shared-node-key", "schedule-is-transport", "wrong-role", "unknown-destination"} {
		t.Run(defect, func(t *testing.T) {
			r := append([]network.NodeRecord(nil), records...)
			a := append([]network.Assignment(nil), roles...)
			p := profile
			switch defect {
			case "shared-family":
				r[1].FamilyID = r[0].FamilyID
			case "shared-node-key":
				r[1].PublicKey = r[0].PublicKey
			case "schedule-is-transport":
				p.ScheduleSignerKey = r[0].PublicKey
			case "wrong-role":
				a[1].Subrole = 5
			case "unknown-destination":
				p.AuthorizationNodeID = [32]byte{99}
			}
			m, err := network.BindMembership(binding, a, r)
			if err != nil {
				t.Fatal(err)
			}
			_, err = network.BindAcceptedState(epoch, binding.Generation, p, m)
			if (err == nil) != (defect == "valid") {
				t.Fatal("unexpected mandate binding", err)
			}
		})
	}
}
