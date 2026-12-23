//go:build linux || darwin

package receiver

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// Supplied-fact boundary controls, not authenticated intake or installed proof.
// The native Descriptor driver separately supplies actual signed State/Startup.
func descriptorOuterView(t *testing.T, now time.Time, damage string) network.RuntimeView {
	t.Helper()
	b := network.ProfileBinding{Network: [32]byte{101}, Generation: [32]byte{102}, EpochDigest: [32]byte{103}, Digest: [32]byte{104}, Epoch: 1, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	if damage == "profile" {
		b.Digest[0]++
	}
	carrier := "ardents-carrier-tcp-tls-v2"
	if damage == "selected-quic" {
		// Not a damage: the same supplied facts on the other selected Carrier.
		carrier = "ardents-carrier-quic-v2"
	}
	p := network.ProfileFacts{ProfileBinding: b, IssuanceAuthorityKey: [32]byte{106}, IssuerNodeID: [32]byte{2}, IssuerDutyGeneration: 1, TokenKeys: []network.TokenKey{{WindowStart: now.Truncate(time.Hour), Class: 1, SPKI: [346]byte{1}}}}
	var records []network.NodeRecord
	var assignments []network.Assignment
	for id := byte(1); id <= 3; id++ {
		domain, subrole, name := uint8(2), uint8(5), "rendezvous"
		if id == 1 && damage == "join-duty" {
			subrole = 4
		}
		if id == 2 {
			subrole = 6
		}
		if id == 3 {
			domain, subrole, name = 1, 2, "initiator"
		}
		r := network.NodeRecord{NodeID: [32]byte{id}, RecordDigest: [32]byte{id + 60}, PublicKey: [32]byte{id + 20}, FamilyID: [32]byte{id + 40}, Generation: 1, Assignment: name, CarrierProfile: carrier, Endpoint: "127.0.0.1:2000", Capacity: 1, ValidFrom: b.NotBefore, ValidUntil: b.NotAfter, AssignmentNotAfter: b.NotAfter}
		if id == 1 && damage == "local-generation" {
			r.Generation++
		}
		if id == 3 {
			switch damage {
			case "peer-generation":
				r.Generation++
			case "peer-record":
				r.RecordDigest[0]++
			case "peer-key":
				r.PublicKey[0]++
			case "peer-family":
				r.FamilyID = [32]byte{41}
			case "peer-duty":
				subrole = 1
			case "peer-carrier":
				// Current State binds the Carrier into the Node Record. A peer
				// that moved to the other selected Carrier is a changed record.
				r.CarrierProfile = "ardents-carrier-quic-v2"
				r.RecordDigest[0]++
			}
		}
		records = append(records, r)
		assignments = append(assignments, network.Assignment{NodeID: r.NodeID, RecordDigest: r.RecordDigest, Generation: r.Generation, RoleDomain: domain, Subrole: subrole})
	}
	membership, err := network.BindMembership(b, assignments, records)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := network.BindAcceptedState(network.EpochFacts{Network: b.Network, Number: b.Epoch, Digest: b.EpochDigest, ValidFrom: b.NotBefore, ValidUntil: b.NotAfter}, b.Generation, p, membership)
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

// descriptorOuterPeerFixture supplies original facts on one selected Carrier
// and counts every observation the outer-peer check performs.
type descriptorOuterPeerFixture struct {
	receiver         *Receiver
	hello            ardp.Hello
	local, peer      network.Member
	view             network.RuntimeView
	observationError error
	calls            int
}

func newDescriptorOuterPeerFixture(t *testing.T, now time.Time, variant string) *descriptorOuterPeerFixture {
	t.Helper()
	original := descriptorOuterView(t, now, variant)
	duty, err := original.RetainDuty([32]byte{1}, now)
	if err != nil {
		t.Fatal(err)
	}
	local, err := original.Member(duty.NodeID, now)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := original.Member([32]byte{3}, now)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &descriptorOuterPeerFixture{hello: ardp.Hello{NetworkID: original.Profile().Network, StateGeneration: original.Profile().Generation, StateDigest: original.Profile().EpochDigest, ProfileDigest: original.Profile().Digest, RecipientNodeID: local.NodeID, RecipientDutyGeneration: local.DutyGeneration, Purpose: ardp.PurposeForwarding, Deadline: now.Add(time.Minute)}, local: local, peer: peer, view: original}
	fixture.receiver = &Receiver{config: ReceiverConfig{Authority: role.Authority{Duty: duty, Profile: original.Profile().ProfileBinding, Current: func() (network.RuntimeView, error) {
		fixture.calls++
		return fixture.view, fixture.observationError
	}}}}
	return fixture
}

func TestDescriptorOuterPeerUsesOneCoherentFreshViewPerFrame(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	fixture := newDescriptorOuterPeerFixture(t, now, "")
	for frame := range 2 {
		if err := fixture.receiver.checkOuterPeer(fixture.hello, fixture.peer, fixture.peer.PublicKey); err != nil || fixture.calls != frame+1 {
			t.Fatal("one coherent observation required at each fresh frame boundary", fixture.calls, err)
		}
	}
	lost := errors.New("original State observation lost after the preceding frame")
	for _, damage := range []string{"profile", "local-generation", "peer-generation", "peer-record", "peer-key", "peer-family", "peer-duty", "peer-carrier", "observer", "hello"} {
		fixture.view, fixture.observationError = descriptorOuterView(t, now, damage), nil
		request := fixture.hello
		if damage == "observer" {
			fixture.observationError = lost
		}
		if damage == "hello" {
			request.RecipientDutyGeneration++
		}
		before := fixture.calls
		err := fixture.receiver.checkOuterPeer(request, fixture.peer, fixture.peer.PublicKey)
		if err == nil || fixture.calls != before+1 || fixture.observationError != nil && !errors.Is(err, lost) {
			t.Fatal("a preceding accepting frame must not authorize changed original facts", damage, fixture.calls-before, err)
		}
	}
}

// Both selected Carriers supply the same coherent observation of one outer peer.
func TestDescriptorOuterPeerObservesEachSelectedCarrier(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for variant, carrier := range map[string]string{"": "ardents-carrier-tcp-tls-v2", "selected-quic": "ardents-carrier-quic-v2"} {
		fixture := newDescriptorOuterPeerFixture(t, now, variant)
		if fixture.local.CarrierProfile != carrier || fixture.peer.CarrierProfile != carrier {
			t.Fatal("fixture Carrier differs", variant, fixture.local.CarrierProfile, fixture.peer.CarrierProfile)
		}
		for frame := range 2 {
			if err := fixture.receiver.checkOuterPeer(fixture.hello, fixture.peer, fixture.peer.PublicKey); err != nil || fixture.calls != frame+1 {
				t.Fatal("one coherent observation required at each fresh frame boundary", carrier, fixture.calls, err)
			}
		}
	}
}

func TestOutgoingCarrierChecksBothOriginalDutiesAtEachFrame(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	f := newDescriptorOuterPeerFixture(t, now, "")
	peer, err := f.view.RetainDuty(f.peer.NodeID, now)
	if err != nil {
		t.Fatal(err)
	}
	a := f.receiver.config.Authority
	for i, condition := range []string{"", "peer-generation", "local-generation", "profile", ""} {
		f.view = descriptorOuterView(t, now, condition)
		err := a.CheckPeerDuty(peer, a.Profile)
		if (err == nil) != (condition == "") || f.calls != i+1 {
			t.Fatalf("%q: observation %d, err %v", condition, f.calls, err)
		}
	}
}
