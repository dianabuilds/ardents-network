//go:build linux

package receive_test

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	rolequic "github.com/dianabuilds/ardents-network/internal/domain/route/transport/quic"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	networkinputs "github.com/dianabuilds/ardents-network/tests/networkfixture"
)

// receivingFixtureCarriers are the selected Carriers; every receiving scenario
// that iterates them runs once on each.
var receivingFixtureCarriers = []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC}

// openRouteReceivingFixture signs the receiving topology on one Carrier and
// reserves each endpoint on that Carrier's protocol.
func openRouteReceivingFixture(t *testing.T, profile transport.CarrierProfile, domain byte, introduction, publication bool, configure ...func(*networkfixture.ClosedSpec, map[[32]byte]func(), map[[32]byte]tls.Certificate)) (*networkinputs.SignedAdmission, funding.AdmissionAuthority, *atomic.Bool, map[[32]byte]func(), map[[32]byte]tls.Certificate) {
	t.Helper()
	reservations := make(map[[32]byte]func())
	certificates := make(map[[32]byte]tls.Certificate)
	fixture, authority, clockUnavailable := openReceivingFixtureState(t, func(spec *networkfixture.ClosedSpec) {
		carrier, tcp := string(profile), profile == transport.ClosedCarrierTCP
		processfixture.AddRouteFixtureNodes(t, spec, reservations, certificates, "127.0.0.1", carrier, tcp, domain, introduction, false)
		if publication {
			processfixture.AddPublicationFixtureNodes(t, spec, reservations, certificates, "127.0.0.1", carrier, tcp, false)
		}
		for _, extend := range configure {
			extend(spec, reservations, certificates)
		}
	})
	return fixture, authority, clockUnavailable, reservations, certificates
}

func openReceivingFixtureState(t *testing.T, configure func(*networkfixture.ClosedSpec)) (*networkinputs.SignedAdmission, funding.AdmissionAuthority, *atomic.Bool) {
	t.Helper()
	processfixture.WaitAdmissionHour(t)
	clockUnavailable := new(atomic.Bool)
	fixture := networkinputs.OpenSignedAdmission(t, configure)
	if err := fixture.State.Close(); err != nil {
		t.Fatal(err)
	}
	fixture.StopClock()
	config := fixture.Config
	config.ClockObservationFile = ""
	config.ObserveClock = func() time.Time {
		if clockUnavailable.Load() {
			return time.Time{}
		}
		return time.Now()
	}
	stateOwner, err := state.OpenRetained(config)
	if err != nil {
		t.Fatal(err)
	}
	fixture.State = stateOwner
	authority := funding.NetworkAdmissionAuthority(stateOwner.CurrentRuntime, stateOwner.Close, stateOwner.CurrentRuntimeWitness)
	return fixture, authority, clockUnavailable
}

// One of the two signed Entry duties expires first. Only the clock inputs
// are controlled across the boundary; both Epochs and profiles go through State.
func shortEntryState(t *testing.T) (*issuerReceivingNetwork, time.Time, func()) {
	t.Helper()
	var end time.Time
	signed := networkinputs.OpenSignedAdmission(t, func(spec *networkfixture.ClosedSpec) {
		processfixture.AddRouteFixtureNodes(t, spec, make(map[[32]byte]func()), make(map[[32]byte]tls.Certificate),
			"127.0.0.1", string(transport.ClosedCarrierTCP), true, 1, false, false)
		end = time.Now().UTC().Truncate(time.Second).Add(time.Minute)
		spec.Nodes[1].ValidUntil = end
	})
	if err := signed.State.Close(); err != nil {
		t.Fatal(err)
	}
	signed.StopClock()
	var atBoundary atomic.Bool
	config := signed.Config
	config.ClockObservationFile = ""
	config.Clock = func() time.Time {
		if atBoundary.Load() {
			return end
		}
		return time.Now()
	}
	config.ObserveClock = config.Clock
	owner, err := state.OpenRetained(config)
	if err != nil {
		t.Fatal(err)
	}
	signed.State = owner
	facts, _, err := signed.ObserveIssuer()
	if err != nil {
		t.Fatal(err)
	}
	return &issuerReceivingNetwork{SignedAdmission: signed, profile: facts}, end, func() { atBoundary.Store(true) }
}

func receivingFixtureStock(t *testing.T, fixture *networkinputs.SignedAdmission, authority funding.AdmissionAuthority, perMember uint32, introduction bool) *stock.Owner {
	t.Helper()
	facts, now, err := authority.ObserveFacts()
	if err != nil {
		t.Fatal(err)
	}
	role, maxima := admission.AllocationUser, [3]uint32{0, 4 * perMember, 0}
	if introduction {
		role, maxima[2] = admission.AllocationPublisher, 1
	}
	holder := processfixture.OpenPermittedStock(t, t.TempDir(), role, maxima,
		authority.ObserveFacts, facts, fixture.Spec.Authority, now)
	view, err := fixture.State.CurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	var challenges []token.ClosedTokenContext
	for i := byte(12); i < 16; i++ {
		id := [32]byte{i}
		member, err := view.Member(id, view.ObservedAt())
		if err != nil {
			t.Fatalf("fixture Forwarder %d unavailable: %v", i, err)
		}
		challenge := token.ClosedTokenContext{
			NetworkID: facts.NetworkID, ProfileDigest: facts.Digest, IssuerNodeID: facts.IssuerNodeID, ReceiverNodeID: id,
			ReceiverDutyGeneration: member.DutyGeneration, Class: uint8(admission.ForwardClass), WindowStart: now.UTC().Truncate(time.Hour),
		}
		for range perMember {
			challenges = append(challenges, challenge)
		}
	}
	batches := [][]token.ClosedTokenContext{challenges}
	if introduction {
		member, err := view.Member([32]byte{16}, view.ObservedAt())
		if err != nil {
			t.Fatal(err)
		}
		batches = append(batches, []token.ClosedTokenContext{{
			NetworkID: facts.NetworkID, ProfileDigest: facts.Digest, IssuerNodeID: facts.IssuerNodeID, ReceiverNodeID: member.NodeID,
			ReceiverDutyGeneration: member.DutyGeneration, Class: uint8(admission.RegistrationClass), WindowStart: now.UTC().Truncate(time.Hour),
		}})
	}
	for index, contexts := range batches {
		attempt, err := holder.Begin(stock.IssuanceIntent{Challenges: contexts,
			Selection: stock.ExchangeBinding{ID: [32]byte{byte(31 + index)}, ProfileDigest: facts.Digest}, Bootstrap: true, Deadline: facts.NotAfter})
		if err != nil {
			t.Fatal(err)
		}
		batch, _, err := attempt.Request()
		if err != nil {
			t.Fatal(err)
		}
		issued := issuer.IssueCurrent(t.Context(), fixture.Plan, batch, quota.Bootstrap, fixture.ObserveIssuer)
		if issued.Outcome != "issued-offline" {
			t.Fatal(issued.Outcome)
		}
		if err := attempt.Complete(issued.Response, nil); err != nil {
			t.Fatal(err)
		}
	}
	return holder
}

func openReceivingFixtureBudget(t *testing.T) *hosting.Budget {
	t.Helper()
	budget, err := hosting.Open(processfixture.ProcessBudget(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := budget.Close(); err != nil {
			t.Error(err)
		}
	})
	return budget
}

func reserveReceivingFixtureWork(ctx context.Context, budget *hosting.Budget, deadline time.Time) (func() error, error) {
	hold, err := budget.Reserve(ctx, hosting.ReservationRequest{
		Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10},
		WorkUntil: deadline, HoldUntil: deadline.Add(time.Second),
	})
	if err != nil {
		return nil, err
	}
	return hold.ReleaseJoined, nil
}

// openFixtureNodeCarrier and openFixtureRoleEndpoint select the authenticated
// profile's actual adapter, without fallback, exactly as production dispatch does.
func openFixtureNodeCarrier(ctx context.Context, request transport.ClosedNodeCarrierRequest) (transport.Carrier, error) {
	switch request.CarrierProfile {
	case transport.ClosedCarrierTCP:
		return roletls.OpenNode(ctx, request)
	case transport.ClosedCarrierQUIC:
		return rolequic.OpenNode(ctx, request)
	}
	return nil, errors.New("closed Node Carrier profile is unsupported")
}

func openFixtureRoleEndpoint(ctx context.Context, request transport.ClosedRoleCarrierRequest) (net.Conn, error) {
	switch request.CarrierProfile {
	case transport.ClosedCarrierTCP:
		return roletls.OpenEndpoint(ctx, request)
	case transport.ClosedCarrierQUIC:
		return rolequic.OpenEndpoint(ctx, request)
	}
	return nil, errors.New("closed role carrier profile is unsupported")
}
