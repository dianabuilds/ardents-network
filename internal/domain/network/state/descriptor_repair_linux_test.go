package state

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
)

// State owns the producer, while Store owns the stage and its directory sync.
// Exercise State's side of that boundary against the original on-disk fence.
func TestDescriptorRepairRetainsProducerUntilStageRepairSucceeds(t *testing.T) {
	input := retainedDescriptorProducer(t)
	stateBefore := repairHistoryBytes(t, input.Root)
	producerBefore := repairHistoryBytes(t, input.LocalRoleStateRoot)
	run := func(stageError error) error {
		return RepairRetainedNodeDutyProducer(t.Context(), input, "descriptor", func() error { return nil },
			func(network [32]byte) error {
				if network != input.NetworkID {
					t.Fatal("stage repair received another Network")
				}
				return stageError
			})
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if err := run(syscall.EIO); !errors.Is(err, syscall.EIO) {
			t.Fatalf("repair attempt %d lost stage refusal: %v", attempt, err)
		}
		if !reflect.DeepEqual(producerBefore, repairHistoryBytes(t, input.LocalRoleStateRoot)) {
			t.Fatalf("repair attempt %d changed original live producer", attempt)
		}
	}
	if err := run(nil); err != nil {
		t.Fatal("confirmed stage repair", err)
	}
	if err := run(syscall.EIO); !errors.Is(err, ErrDescriptorRepairUnavailable) || errors.Is(err, syscall.EIO) {
		t.Fatal("repair after producer removal", err)
	}
	if !reflect.DeepEqual(stateBefore, repairHistoryBytes(t, input.Root)) {
		t.Fatal("repair changed signed State history")
	}
}

func retainedDescriptorProducer(t *testing.T) Config {
	t.Helper()
	now := time.Unix(1_800_000_100, 0).UTC()
	hour := now.Truncate(time.Hour)
	authority := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	public := authority.Public().(ed25519.PublicKey)
	input := Config{
		Root: t.TempDir(), NetworkID: [32]byte{1},
		Authorities: map[[32]byte]ed25519.PublicKey{sha256.Sum256(public): public}, Threshold: 1,
		ClosedProfileAuthority: public, Clock: func() time.Time { return now },
		ClockObservation: now, LocalRoleStateRoot: filepath.Join(t.TempDir(), "roles"),
	}
	descriptorID := [32]byte{6}
	nodes := []networkfixture.ClosedNode{
		{RecordSpec: networkfixture.RecordSpec{
			NodeID: [32]byte{4}, Generation: 1, PrivateKey: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{8}, ed25519.SeedSize)),
			ValidFrom: hour, ValidUntil: hour.Add(2 * time.Hour), Endpoint: "127.0.0.1:4601",
			Carrier: "ardents-carrier-tcp-tls-v2", Capability: 2, Capacity: 8,
		}, RoleDomain: 2, Subrole: 6},
		{RecordSpec: networkfixture.RecordSpec{
			NodeID: descriptorID, Generation: 1, PrivateKey: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, ed25519.SeedSize)),
			ValidFrom: hour, ValidUntil: hour.Add(2 * time.Hour), Endpoint: "127.0.0.1:4602",
			Carrier: "ardents-carrier-tcp-tls-v2", Capability: 2, Capacity: 8,
		}, RoleDomain: 2, Subrole: 5},
	}
	signed, err := networkfixture.BuildClosed(networkfixture.ClosedSpec{
		NetworkID: input.NetworkID, Seed: [32]byte{2}, IssuanceAuthority: [32]byte{3}, Number: 1,
		NotBefore: hour, NotAfter: hour.Add(2 * time.Hour), Authority: authority, Nodes: nodes,
	})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err := owner.AcceptEpoch(t.Context(), signed.Epoch.Raw, signed.Epoch.Inputs, signed.Epoch.Materials[:1]); err != nil {
		t.Fatal("accept genuinely signed Epoch", err)
	}
	if _, err := owner.AcceptClosedProfile(signed.Profile); err != nil {
		t.Fatal("accept genuinely signed profile", err)
	}
	view, err := owner.CurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	m, err := view.Member(descriptorID, view.ObservedAt())
	if err != nil {
		t.Fatal(err)
	}
	producer, err := duty.OpenNodeProducer(t.Context(), duty.Config{Root: input.LocalRoleStateRoot, Clock: input.Clock, Create: true}, duty.NodeParticipation{
		Identity: m.NodeID, FamilyID: m.FamilyID, Assignment: m.Assignment,
		EpochUntil: hour.Add(2 * time.Hour), RecordUntil: m.NotAfter(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(producer.Live(), owner.Close()); err != nil {
		t.Fatal(err)
	}
	return input
}
