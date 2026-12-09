package state

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/journal"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
)

func TestActiveDecisionCapacityRefusalDoesNotPublish(t *testing.T) {
	s, current := newControlCommitFixture(t, false)
	for i := 1; i <= 63; i++ {
		g := durable.Generation{Name: fmt.Sprintf("%064x", i), Epoch: []byte("synthetic epoch")}
		if g.Name == current.Snapshot.Generation {
			t.Fatal("fixture name collision")
		}
		if err := s.storage.CommitState(g); err != nil {
			t.Fatal(err)
		}
	}
	next := current
	next.Snapshot.Generation = fmt.Sprintf("%064x", 64)
	next.EpochBytes = []byte("synthetic successor")
	next.Header.Digest = sha256.Sum256(next.EpochBytes)
	before := s.distribution
	controlCalled := false
	err := s.commitActiveDecisionWithControl(&next, before, func(string, []byte) error { controlCalled = true; return nil })
	if !errors.Is(err, durable.ErrStateGenerationCapacity) || errors.Is(err, durable.ErrPointerSyncUncertain) || controlCalled || s.current.Header.Digest != current.Header.Digest || !reflect.DeepEqual(s.distribution, before) {
		t.Fatalf("capacity result: err=%v control=%t current=%x", err, controlCalled, s.current.Header.Digest)
	}
}

func TestUncertainControlCommitRetiresLiveStateAndRetainsFloor(t *testing.T) {
	s, current := newControlCommitFixture(t, false)
	canceled := false
	s.workCancel = func() { canceled = true }
	before := s.distribution
	next := before
	next.Sequence++
	next.TrustedTimeFloor++
	failure := fmt.Errorf("%w: injected after control pointer replacement", durable.ErrPointerSyncUncertain)
	err := s.commitDistributionWithControl(next, func(name string, raw []byte) error {
		if err := s.storage.CommitControl(name, raw); err != nil {
			return err
		}
		return failure
	})
	if !errors.Is(err, durable.ErrPointerSyncUncertain) || !s.closed || !canceled || s.distribution.Sequence != before.Sequence {
		t.Fatalf("uncertain control commit: err=%v closed=%t canceled=%t in-memory sequence=%d", err, s.closed, canceled, s.distribution.Sequence)
	}
	if _, err := s.Current(); err == nil {
		t.Fatal("Current served a predecessor after uncertain control commit")
	}
	request := source.Message{Operation: "latest", NetworkDigest: source.NetworkDigest(s.config.networkID)}
	if response := s.resolveDistributionRequest(context.Background(), request); response.Status != "busy" || len(response.Payload) != 0 {
		t.Fatalf("Source response after uncertain control commit: %+v", response)
	}
	if err := s.commitDistribution(next); err == nil {
		t.Fatal("retired State wrote another Source-cycle step")
	}
	if err := s.Wait(context.Background()); !errors.Is(err, durable.ErrPointerSyncUncertain) {
		t.Fatalf("Wait lost terminal control failure: %v", err)
	}
	_, raw, err := s.storage.LoadControl()
	if err != nil {
		t.Fatal(err)
	}
	stored, err := journal.Decode(raw)
	if err != nil {
		t.Fatal("decode visible durable floor:", err)
	}
	if stored.Sequence != next.Sequence || stored.TrustedTimeFloor != next.TrustedTimeFloor {
		t.Fatalf("visible durable floor: sequence=%d trusted=%d", stored.Sequence, stored.TrustedTimeFloor)
	}
	if err := s.Close(); !errors.Is(err, durable.ErrPointerSyncUncertain) {
		t.Fatalf("Close lost terminal control failure: %v", err)
	}
	storage, err := openTestDurableRoot(s.config.root)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	reopened := &State{config: s.config, storage: storage, current: &current}
	if err := reopened.reconcileDistributionJournal(); err != nil {
		t.Fatal(err)
	}
	if reopened.distribution.Sequence != next.Sequence || reopened.distribution.TrustedTimeFloor != next.TrustedTimeFloor {
		t.Fatal("reopen did not retain the visible control floor")
	}
}

func TestFailedNewConflictControlCommitRetiresPriorDecision(t *testing.T) {
	s, current := newControlCommitFixture(t, true)
	before := s.distribution
	beforeName, beforeRaw, err := s.storage.LoadControl()
	if err != nil {
		t.Fatal(err)
	}
	canceled := false
	s.workCancel = func() { canceled = true }
	next := before
	next.Sequence++
	next.Conflicting = true
	failure := errors.New("injected pre-pointer conflict commit failure")
	err = s.commitDistributionWithControl(next, func(string, []byte) error { return failure })
	if !errors.Is(err, failure) || !s.closed || !canceled ||
		s.distribution.Sequence != before.Sequence || s.distribution.Conflicting != before.Conflicting {
		t.Fatalf("failed conflict commit: err=%v closed=%t canceled=%t state=%+v", err, s.closed, canceled, s.distribution)
	}
	if _, err := s.Current(); err == nil {
		t.Fatal("Current served the predecessor after a verified conflict could not be persisted")
	}
	for _, operation := range []string{"latest", "by-digest"} {
		request := source.Message{Operation: operation, NetworkDigest: source.NetworkDigest(s.config.networkID), ObjectDigest: current.Header.Digest}
		response := s.resolveDistributionRequest(context.Background(), request)
		if response.Status != "busy" || response.ObjectDigest != [32]byte{} || len(response.Payload) != 0 {
			t.Fatalf("%s Source response after failed conflict: %+v", operation, response)
		}
	}
	if _, err := s.AcceptEpoch(context.Background(), nil, nil, nil); err == nil {
		t.Fatal("retired owner admitted another offline candidate")
	}
	if _, err := s.Refresh(context.Background()); err == nil {
		t.Fatal("retired owner started another manual Source wave")
	}
	if err := s.Wait(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("Wait lost the failed conflict cause: %v", err)
	}
	name, raw, err := s.storage.LoadControl()
	if err != nil || name != beforeName || !bytes.Equal(raw, beforeRaw) {
		t.Fatalf("failed conflict changed the durable control floor: name=%q err=%v", name, err)
	}
	currentName, _, err := s.storage.LoadState()
	if err != nil || currentName != current.Snapshot.Generation {
		t.Fatalf("failed conflict changed the authenticated current generation: %q, %v", currentName, err)
	}
	family := sha256.Sum256([]byte(current.Snapshot.DeclaredFamily))
	protected, err := duty.ReadConflict(s.config.localRoles, s.config.clock, current.Snapshot.NodeID, family)
	if err != nil || !protected {
		t.Fatalf("retired Source lost its guard before Close: protected=%t err=%v", protected, err)
	}
	if err := s.Close(); !errors.Is(err, failure) {
		t.Fatalf("Close lost the failed conflict cause: %v", err)
	}
}

func TestFailedOrdinaryControlCommitRemainsRetryable(t *testing.T) {
	s, current := newControlCommitFixture(t, false)
	before := s.distribution
	next := before
	next.Sequence++
	failure := errors.New("injected ordinary pre-pointer failure")
	if err := s.commitDistributionWithControl(next, func(string, []byte) error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("ordinary control failure = %v", err)
	}
	if s.closed || s.distribution.Sequence != before.Sequence {
		t.Fatalf("ordinary control failure retired owner: closed=%t state=%+v", s.closed, s.distribution)
	}
	if snapshot, err := s.Current(); err != nil || snapshot.Digest != current.Header.Digest {
		t.Fatalf("ordinary control failure lost prior current: %+v, %v", snapshot, err)
	}
	if err := s.commitDistribution(next); err != nil || s.distribution.Sequence != next.Sequence {
		t.Fatalf("ordinary control retry: state=%+v err=%v", s.distribution, err)
	}
}

func TestOfflineVerifiedPendingConflictCommitFailureRetiresOwner(t *testing.T) {
	s, competing, _ := newVerifiedPendingConflictFixture(t)
	failure := errors.New("injected offline conflict pre-pointer failure")
	before := s.distribution
	name, raw, err := s.storage.LoadControl()
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.acceptWithConflictCommit(context.Background(), competing.Raw, competing.Inputs, competing.Materials[:1],
		func(string, []byte) error { return failure })
	if !errors.Is(err, failure) || !s.closed || s.distribution.Sequence != before.Sequence {
		t.Fatalf("verified offline conflict failure: err=%v closed=%t state=%+v", err, s.closed, s.distribution)
	}
	assertFailedVerifiedConflict(t, s, failure, name, raw)
}

func TestOfflineVerifiedCurrentConflictCommitFailureRetiresOwner(t *testing.T) {
	s, competing, _ := newVerifiedConflictFixture(t, false)
	failure := errors.New("injected current conflict pre-pointer failure")
	before := s.distribution
	name, raw, err := s.storage.LoadControl()
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.acceptWithConflictCommit(context.Background(), competing.Raw, competing.Inputs, competing.Materials[:1],
		func(string, []byte) error { return failure })
	if !errors.Is(err, failure) || !s.closed || s.distribution.Sequence != before.Sequence {
		t.Fatalf("verified current conflict failure: err=%v closed=%t", err, s.closed)
	}
	assertFailedVerifiedConflict(t, s, failure, name, raw)
}

func TestManualSourceVerifiedPendingConflictCommitFailureRetiresOwner(t *testing.T) {
	s, _, competing := newVerifiedPendingConflictFixture(t)
	failure := errors.New("injected Source conflict pre-pointer failure")
	wave := s.distribution
	wave.Sequence++
	wave.CycleID++
	wave.CycleActive = true
	wave.CyclePurpose = journal.Refresh
	wave.CycleStarted = s.config.now.Unix()
	wave.CycleDeadline = s.config.now.Add(15 * time.Second).Unix()
	wave.CycleSeed = sha256.Sum256([]byte("manual Source conflict cycle"))
	wave.SourceOrder = [2]byte{0, 1}
	wave.Attempts[0], wave.Attempts[1] = journal.AttemptInFlight, journal.AttemptInFlight
	if err := s.commitDistribution(wave); err != nil {
		t.Fatal(err)
	}
	before := s.distribution
	name, raw, err := s.storage.LoadControl()
	if err != nil {
		t.Fatal(err)
	}
	s.refreshing = true
	_, err = s.completeSourceWaveWithConflictCommit(s.config.now, s.current, []sourceResult{
		{slot: 0, decision: competing, observations: [4]byte{journal.OutcomeValid}},
		{slot: 1, decision: competing, observations: [4]byte{0, journal.OutcomeValid}},
	}, func(string, []byte) error { return failure })
	if !errors.Is(err, failure) || !s.closed || s.refreshing || s.distribution.Sequence != before.Sequence {
		t.Fatalf("verified Source conflict failure: err=%v closed=%t refreshing=%t state=%+v", err, s.closed, s.refreshing, s.distribution)
	}
	assertFailedVerifiedConflict(t, s, failure, name, raw)
}

func assertFailedVerifiedConflict(t *testing.T, s *State, failure error, name string, raw []byte) {
	t.Helper()
	if _, err := s.Current(); err == nil {
		t.Fatal("retired State served the predecessor")
	}
	for _, operation := range []string{"latest", "by-digest"} {
		request := source.Message{Operation: operation, NetworkDigest: source.NetworkDigest(s.config.networkID), ObjectDigest: s.current.Header.Digest}
		response := s.resolveDistributionRequest(context.Background(), request)
		if response.Status != "busy" || response.ObjectDigest != [32]byte{} || len(response.Payload) != 0 {
			t.Fatalf("retired %s Source response: %+v", operation, response)
		}
	}
	if err := s.Wait(context.Background()); !errors.Is(err, failure) {
		t.Fatalf("Wait lost failed conflict cause: %v", err)
	}
	retainedName, retainedRaw, err := s.storage.LoadControl()
	if err != nil || retainedName != name || !bytes.Equal(retainedRaw, raw) {
		t.Fatalf("failed conflict changed durable control: name=%q err=%v", retainedName, err)
	}
	if err := s.Close(); !errors.Is(err, failure) {
		t.Fatalf("Close lost failed conflict cause: %v", err)
	}
}

func newVerifiedPendingConflictFixture(t *testing.T) (*State, networkfixture.Epoch, epoch.Decision) {
	t.Helper()
	return newVerifiedConflictFixture(t, true)
}

func newVerifiedConflictFixture(t *testing.T, pending bool) (*State, networkfixture.Epoch, epoch.Decision) {
	t.Helper()
	now := time.Unix(1_800_000_100, 0).UTC()
	networkID := sha256.Sum256([]byte("verified pending conflict commit network"))
	authority := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x69}, ed25519.SeedSize))
	public := authority.Public().(ed25519.PublicKey)
	recordKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x47}, ed25519.SeedSize))
	record, err := networkfixture.BuildRecord(networkfixture.RecordSpec{
		NetworkID: networkID, NodeID: [32]byte{0x47}, Generation: 1,
		ValidFrom: now.Add(-time.Minute), ValidUntil: now.Add(time.Hour),
		Family: "conflict-test-family", Endpoint: "127.0.0.1:4101", Carrier: "ardents-carrier-tcp-tls-v2", Capability: 2, Capacity: 3, PrivateKey: recordKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	build := func(number uint64, previous [32]byte, from time.Time, seed string) networkfixture.Epoch {
		t.Helper()
		built, err := networkfixture.BuildEpoch(networkfixture.EpochSpec{
			NetworkID: networkID, Number: number, Previous: previous,
			ValidFrom: from, ValidUntil: now.Add(30 * time.Minute),
			Inputs: [][]byte{record.Raw}, Accepted: []networkfixture.Record{record},
			AssignmentSeed: sha256.Sum256([]byte(seed)), Domains: []string{"initiator", "introduction", "rendezvous", "responder"},
			Profile: "ardents-route-v3", Version: 3,
			Authorities: []ed25519.PrivateKey{authority},
		})
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	genesis := build(1, [32]byte{}, now.Add(-time.Minute), "genesis")
	s, err := Open(Config{Root: t.TempDir(), NetworkID: networkID,
		Authorities:            map[[32]byte]ed25519.PublicKey{sha256.Sum256(public): public},
		ClosedProfileAuthority: public,
		Threshold:              1, Now: now, ClockObservation: now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.AcceptEpoch(context.Background(), genesis.Raw, genesis.Inputs, genesis.Materials[:1]); err != nil {
		t.Fatalf("accept signed genesis: %v", err)
	}
	if !pending {
		competing := build(1, [32]byte{}, now.Add(-time.Minute), "competing current")
		verification := s.config
		verification.now = now
		decision, err := authenticateDecision(verification, competing.Raw, competing.Inputs, competing.Materials[:1], true)
		if err != nil {
			t.Fatal(err)
		}
		return s, competing, decision
	}
	staged := build(2, genesis.Digest, now.Add(20*time.Second), "pending")
	competing := build(2, genesis.Digest, now.Add(-time.Minute), "competing")
	verify := func(candidate networkfixture.Epoch, at time.Time) epoch.Decision {
		t.Helper()
		verification := s.config
		verification.now = at
		decision, err := verifyDecision(verification, epochPredecessor(s.current), candidate.Raw, candidate.Inputs, candidate.Materials[:1], true)
		if err != nil {
			t.Fatalf("verify signed successor: %v", err)
		}
		return decision
	}
	pendingDecision := verify(staged, now.Add(20*time.Second))
	competingDecision := verify(competing, now)
	if err := stageGeneration(s.storage, &pendingDecision); err != nil {
		t.Fatal(err)
	}
	state := s.distribution
	state.Sequence++
	state.PendingDigest, state.PendingValidFrom = staged.Digest, pendingDecision.Header.ValidFrom.Unix()
	if err := s.commitDistribution(state); err != nil {
		t.Fatal(err)
	}
	s.pendingDecision = &pendingDecision
	return s, competing, competingDecision
}

func TestPersistedConflictKeepsDiagnosticSnapshotButRefusesSource(t *testing.T) {
	s, current := newControlCommitFixture(t, true)
	requests := []source.Message{
		{Operation: "latest", NetworkDigest: source.NetworkDigest(s.config.networkID)},
		{Operation: "by-digest", NetworkDigest: source.NetworkDigest(s.config.networkID), ObjectDigest: current.Header.Digest},
	}
	for _, request := range requests {
		response := s.resolveDistributionRequest(context.Background(), request)
		if response.Status != "ok" || response.ObjectDigest != current.Header.Digest || len(response.Payload) == 0 {
			t.Fatalf("healthy %s Source response: %+v", request.Operation, response)
		}
	}
	next := s.distribution
	next.Sequence++
	next.Conflicting = true
	if err := s.commitDistribution(next); err != nil {
		t.Fatal(err)
	}
	if snapshot, err := s.Current(); err != nil || !snapshot.Conflicting || snapshot.Freshness != "conflicting" {
		t.Fatalf("persisted conflict diagnostic: %+v, %v", snapshot, err)
	}
	assertBusy := func(owner *State) {
		t.Helper()
		for _, request := range requests {
			response := owner.resolveDistributionRequest(context.Background(), request)
			if response.Status != "busy" || response.ObjectDigest != [32]byte{} || len(response.Payload) != 0 {
				t.Fatalf("conflicting %s Source response: %+v", request.Operation, response)
			}
		}
	}
	assertBusy(s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	storage, err := openTestDurableRoot(s.config.root)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	reopened := &State{config: s.config, storage: storage, current: &current}
	if err := reopened.reconcileDistributionJournal(); err != nil {
		t.Fatal(err)
	}
	if snapshot, err := reopened.Current(); err != nil || !snapshot.Conflicting || snapshot.Freshness != "conflicting" {
		t.Fatalf("recovered conflict diagnostic: %+v, %v", snapshot, err)
	}
	assertBusy(reopened)
}

func TestActiveControlCommitFailureKeepsCorrectSourceDuty(t *testing.T) {
	for _, test := range []struct {
		name      string
		uncertain bool
		active    bool
	}{
		{name: "before pointer replacement"},
		{name: "before pointer replacement with handler", active: true},
		{name: "after pointer replacement", uncertain: true},
		{name: "after pointer replacement with handler", uncertain: true, active: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, current := newControlCommitFixture(t, true)
			if test.active {
				s.activeSource = 1
			}
			successor := current
			successor.Header.Number++
			successor.Header.Digest = sha256.Sum256([]byte("control-commit-successor"))
			successor.Header.ValidUntil = current.Header.ValidUntil.Add(time.Hour)
			successor.Snapshot.Epoch++
			successor.Snapshot.Digest = successor.Header.Digest
			successor.Snapshot.Generation = hex.EncodeToString(successor.Header.Digest[:])
			successor.Snapshot.NodeID = sha256.Sum256([]byte("new-serving-source"))
			successor.Snapshot.DeclaredFamily = "new-serving-family"
			successor.Snapshot.ValidUntil = current.Snapshot.ValidUntil.Add(time.Hour)
			next := s.distribution
			next.Sequence++
			failure := errors.New("injected before control pointer replacement")
			commit := func(name string, raw []byte) error { return failure }
			if test.uncertain {
				failure = fmt.Errorf("%w: injected after control pointer replacement", durable.ErrPointerSyncUncertain)
				commit = func(name string, raw []byte) error {
					if err := s.storage.CommitControl(name, raw); err != nil {
						return err
					}
					return failure
				}
			}
			if err := s.commitActiveDecisionWithControl(&successor, next, commit); !errors.Is(err, failure) {
				t.Fatalf("active commit failure = %v, want %v", err, failure)
			}
			clock := s.config.clock
			oldFamily := sha256.Sum256([]byte(current.Snapshot.DeclaredFamily))
			newFamily := sha256.Sum256([]byte(successor.Snapshot.DeclaredFamily))
			oldProtected, err := duty.ReadConflict(s.config.localRoles, clock, current.Snapshot.NodeID, oldFamily)
			if err != nil {
				t.Fatal(err)
			}
			newProtected, err := duty.ReadConflict(s.config.localRoles, clock, successor.Snapshot.NodeID, newFamily)
			if err != nil {
				t.Fatal(err)
			}
			if test.uncertain {
				if !s.closed || oldProtected != test.active || !newProtected {
					t.Fatalf("uncertain Source guard: closed=%t old=%t successor=%t", s.closed, oldProtected, newProtected)
				}
				if _, err := s.Current(); err == nil {
					t.Fatal("uncertain owner served predecessor State")
				}
				request := source.Message{Operation: "latest", NetworkDigest: source.NetworkDigest(s.config.networkID)}
				if response := s.resolveDistributionRequest(context.Background(), request); response.Status != "busy" {
					t.Fatalf("uncertain owner served Source: %q", response.Status)
				}
				roles, err := duty.Open(duty.Config{Root: s.config.localRoles, Clock: clock})
				if err != nil {
					t.Fatal(err)
				}
				collision := duty.Duty{Identity: successor.Snapshot.NodeID, Family: newFamily,
					Class: "node-duty", State: "live", NotAfter: successor.Snapshot.ValidUntil}
				replaceErr := roles.Replace([32]byte{88}, []duty.Duty{collision})
				closeErr := roles.Close()
				if !errors.Is(replaceErr, duty.ErrLocalRoleConflict) || closeErr != nil {
					t.Fatalf("successor collision guard: replace=%v close=%v", replaceErr, closeErr)
				}
				if err := s.Close(); !errors.Is(err, durable.ErrPointerSyncUncertain) {
					t.Fatalf("Close lost uncertain commit cause: %v", err)
				}
			} else {
				if s.closed || !oldProtected || newProtected {
					t.Fatalf("pre-pointer Source guard: closed=%t old=%t successor=%t", s.closed, oldProtected, newProtected)
				}
				if snapshot, err := s.Current(); err != nil || snapshot.Digest != current.Header.Digest {
					t.Fatalf("pre-pointer Current changed: %+v, %v", snapshot, err)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func newControlCommitFixture(t *testing.T, serving bool) (*State, epoch.Decision) {
	t.Helper()
	decision, networkID := sourceResolverGoldenDecision(t)
	root := t.TempDir()
	storage, err := openTestDurableRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_100, 0).UTC()
	s := &State{storage: storage, current: &decision,
		config: config{root: root, networkID: networkID, clock: func() time.Time { return now }, observe: func() time.Time { return now }, anchorWall: now, anchorMono: time.Now(),
			localRoles: filepath.Join(t.TempDir(), "roles"), sourceInfo: source.Details{Serving: serving}}}
	if err := persistDecision(storage, &decision, true); err != nil {
		_ = storage.Close()
		t.Fatal(err)
	}
	initial := journal.Record{Sequence: 1, EpochFloor: decision.Header.Number, EpochDigest: decision.Header.Digest}
	if err := s.commitDistribution(initial); err != nil {
		_ = storage.Close()
		t.Fatal(err)
	}
	if serving {
		if err := s.retainSourceServer(); err != nil {
			_ = storage.Close()
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, decision
}
