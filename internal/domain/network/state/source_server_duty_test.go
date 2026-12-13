package state_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	duty2 "github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	source2 "github.com/dianabuilds/ardents-network/internal/domain/network/source"
	state2 "github.com/dianabuilds/ardents-network/internal/domain/network/state"
)

func TestServingSourceDutyTracksAcceptedSuccessor(t *testing.T) {
	genesis := newFixture(t)
	successor := nextFixture(t, genesis)
	config := advancingServingSourceConfig(t, genesis)
	serving, err := state2.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := serving.Close(); err != nil {
			t.Error(err)
		}
	}()
	original, err := serving.Current()
	if err != nil {
		t.Fatal(err)
	}
	afterOriginal := original.ValidUntil.Add(time.Minute)
	family := sha256.Sum256([]byte(original.SourceFamily))
	if conflict, err := duty2.ReadConflict(config.LocalRoleStateRoot, func() time.Time { return afterOriginal }, original.SourceNodeID, family); err != nil || !conflict {
		t.Fatalf("initial Source duty after its Epoch = %t, %v; want held until Close", conflict, err)
	}

	advancedReceipt, err := serving.AcceptEpoch(context.Background(), successor.epoch, successor.inputs, successor.materializations)
	if err != nil {
		t.Fatal(err)
	}
	advanced := advancedReceipt.Snapshot
	if advanced.SourceNodeID != original.SourceNodeID || advanced.SourceFamily != original.SourceFamily || !afterOriginal.Before(advanced.ValidUntil) {
		t.Fatalf("successor did not retain and extend the serving Source: before=%+v after=%+v", original, advanced)
	}
	if conflict, err := duty2.ReadConflict(config.LocalRoleStateRoot, func() time.Time { return afterOriginal }, advanced.SourceNodeID, family); err != nil || !conflict {
		t.Fatalf("serving Source duty after accepted successor = %t, %v; want retained", conflict, err)
	}
}

func TestServingSourceDutyProtectsRealResponseAfterEpochExpiry(t *testing.T) {
	genesis := newFixture(t)
	now := time.Unix(genesis.now, 0).UTC()
	config := fixtureConfig(genesis, t.TempDir(), now)
	installSourceGenesis(t, genesis, config)

	clientAuthority := makeTestAuthority(t, 0x81, "expiry-client-root")
	client := makeTestLeaf(t, clientAuthority, 0x82, "expiry-client.test", false)
	serverAuthority := makeTestAuthority(t, 0x83, "expiry-server-root")
	server := makeTestLeaf(t, serverAuthority, 0x84, "expiry-server.test", true)
	otherAuthority := makeTestAuthority(t, 0x85, "other-source-root")
	other := makeTestLeaf(t, otherAuthority, 0x86, "other-source.test", true)
	var unixClock atomic.Int64
	unixClock.Store(now.Unix())
	clock := func() time.Time { return time.Unix(unixClock.Load(), 0).UTC() }
	config.Now = time.Time{}
	config.Clock = clock
	config.Source.ServeAddress = availableAddresses(t, 1)[0]
	config.Source.ServeCertificate = server.certificate
	config.Source.ServeClientRootPEM = clientAuthority.rootPEM
	config.Source.ServeClientKeyDigests = [][32]byte{client.pin}
	serving, err := state2.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := serving.Close(); err != nil {
			t.Error(err)
		}
	}()
	current, err := serving.Current()
	if err != nil {
		t.Fatal(err)
	}
	clientPlan, _, err := source2.New(source2.Config{Sources: [2]source2.Source{
		{Address: config.Source.ServeAddress, ServerName: "expiry-server.test", Identity: genesis.accepted[0].nodeID,
			Family: genesis.accepted[0].family, EndpointHandle: "expiry-server", RootPEM: serverAuthority.rootPEM, LeafKeyDigest: server.pin},
		{Address: "127.0.0.1:4109", ServerName: "other-source.test", Identity: sha256.Sum256([]byte("other-source")),
			Family: "other-source-family", EndpointHandle: "other-source", RootPEM: otherAuthority.rootPEM, LeafKeyDigest: other.pin},
	}, ClientCertificate: client.certificate, VerificationClock: clock}, nil)
	if err != nil {
		t.Fatal(err)
	}
	unixClock.Store(current.ValidUntil.Add(time.Minute).Unix())
	response, err := clientPlan.Fetch(t.Context(), 0, source2.Message{Operation: "latest", NetworkDigest: source2.NetworkDigest(config.NetworkID)})
	if err != nil {
		t.Fatalf("real Source response after Epoch expiry: %v", err)
	}
	if response.Status != "ok" || response.ObjectDigest != current.Digest || len(response.Payload) == 0 {
		t.Fatalf("real Source response after Epoch expiry: status=%q digest=%x payload=%d", response.Status, response.ObjectDigest, len(response.Payload))
	}
	family := sha256.Sum256([]byte(genesis.accepted[0].family))
	if protected, err := duty2.ReadConflict(config.LocalRoleStateRoot, clock, genesis.accepted[0].nodeID, family); err != nil || !protected {
		t.Fatalf("Source served while its identity/family guard was unavailable: protected=%t err=%v", protected, err)
	}
}

// A successor whose serving identity or family conflicts with another local
// role must not publish its new State decision.
func TestServingSourceDutyRejectsConflictingSuccessor(t *testing.T) {
	genesis := newFixture(t)
	config := advancingServingSourceConfig(t, genesis)
	serving, err := state2.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := serving.Close(); err != nil {
			t.Error(err)
		}
	}()
	original, err := serving.Current()
	if err != nil {
		t.Fatal(err)
	}
	marker, endpoint, capacity := byte(0x11), "127.0.0.1:4101", uint16(5)
	if original.SourceNodeID == sha256.Sum256([]byte{0x4e, 0x21}) {
		marker, endpoint, capacity = 0x21, "127.0.0.1:4102", 3
	} else if original.SourceNodeID != sha256.Sum256([]byte{0x4e, 0x11}) {
		t.Fatalf("unexpected fixture Source identity %x", original.SourceNodeID)
	}
	const nextFamily = "source-successor-family"
	replacement := makeRecord(t, genesis.networkID, marker, nextFamily, endpoint, capacity)
	successor := genesis
	successor.inputs = append([][]byte(nil), genesis.inputs...)
	successor.accepted = append([]fixtureRecord(nil), genesis.accepted...)
	for index, record := range successor.accepted {
		if record.nodeID != original.SourceNodeID {
			continue
		}
		for inputIndex, input := range successor.inputs {
			if bytes.Equal(input, record.bytes) {
				successor.inputs[inputIndex] = replacement.bytes
			}
		}
		successor.accepted[index] = replacement
	}
	now := time.Unix(genesis.now, 0).UTC()
	successor = buildFixtureEpoch(t, successor, 2, genesis.epochDigest, sha256.Sum256([]byte("source-duty-conflict")),
		now.Add(-30*time.Second), now.Add(time.Hour))
	roles, err := duty2.Open(duty2.Config{Root: config.LocalRoleStateRoot, Clock: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	conflict := duty2.Duty{Identity: [32]byte{99}, Family: sha256.Sum256([]byte(nextFamily)),
		Class: "node-duty", State: "live", NotAfter: now.Add(2 * time.Hour)}
	if err := roles.Replace([32]byte{88}, []duty2.Duty{conflict}); err != nil {
		_ = roles.Close()
		t.Fatal(err)
	}
	if err := roles.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := serving.AcceptEpoch(context.Background(), successor.epoch, successor.inputs, successor.materializations); !errors.Is(err, duty2.ErrLocalRoleConflict) {
		t.Fatalf("conflicting Source successor accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(config.Root, "generations", hex.EncodeToString(successor.epochDigest[:]))); !os.IsNotExist(err) {
		t.Fatalf("conflicting Source successor staged a durable generation: %v", err)
	}
	current, err := serving.Current()
	if err != nil || current.Epoch != original.Epoch || current.Digest != original.Digest {
		t.Fatalf("conflicting Source successor changed current State: %+v, %v", current, err)
	}
	if protected, err := duty2.ReadConflict(config.LocalRoleStateRoot, func() time.Time { return now }, original.SourceNodeID,
		sha256.Sum256([]byte(original.SourceFamily))); err != nil || !protected {
		t.Fatalf("original Source duty lost after refusal: %t, %v", protected, err)
	}
}

func TestServingSourceDutyTracksSourceWaveSuccessor(t *testing.T) {
	genesis := newFixture(t)
	successor := nextFixture(t, genesis)
	config, closeSources := sourceEnvironment(t, genesis, successor, successor)
	defer closeSources()
	config = configureSourceServer(t, config)
	serving, err := state2.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := serving.Close(); err != nil {
			t.Error(err)
		}
	}()
	original, err := serving.Current()
	if err != nil {
		t.Fatal(err)
	}
	advanced, err := serving.Refresh(context.Background())
	if err != nil || advanced.Epoch != 2 {
		t.Fatalf("Source wave successor = %+v, %v", advanced, err)
	}
	afterOriginal := original.ValidUntil.Add(time.Minute)
	if protected, err := duty2.ReadConflict(config.LocalRoleStateRoot, func() time.Time { return afterOriginal },
		advanced.SourceNodeID, sha256.Sum256([]byte(advanced.SourceFamily))); err != nil || !protected {
		t.Fatalf("Source wave lost the serving duty after predecessor expiry: %t, %v", protected, err)
	}
}

func TestServingSourceRetiresWhenDutyRootDisappears(t *testing.T) {
	genesis := newFixture(t)
	successor := nextFixture(t, genesis)
	config := advancingServingSourceConfig(t, genesis)
	serving, err := state2.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := serving.Close(); err != nil {
			t.Error(err)
		}
	}()
	held := config.LocalRoleStateRoot + "-held"
	if err := os.Rename(config.LocalRoleStateRoot, held); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Rename(held, config.LocalRoleStateRoot); err != nil {
			t.Error(err)
		}
	}()
	if _, err := serving.AcceptEpoch(context.Background(), successor.epoch, successor.inputs, successor.materializations); err == nil {
		t.Fatal("successor accepted without local Source duty root")
	}
	if _, err := serving.Current(); err == nil {
		t.Fatal("Source owner remained usable without its local collision guard")
	}
}

func installedServingSourceConfig(t *testing.T, genesis fixture) state2.Config {
	t.Helper()
	now := time.Unix(genesis.now, 0).UTC()
	config := fixtureConfig(genesis, t.TempDir(), now)
	installSourceGenesis(t, genesis, config)
	return configureSourceServer(t, config)
}

func advancingServingSourceConfig(t *testing.T, genesis fixture) state2.Config {
	t.Helper()
	// Keep one clock across durable genesis acceptance, reopen and succession.
	now := time.Unix(genesis.now, 0).UTC()
	config := fixtureConfig(genesis, t.TempDir(), now)
	config.Now = time.Time{}
	config.Clock = advancingVerificationClock(now)
	config.ObserveClock = config.Clock
	installSourceGenesis(t, genesis, config)
	return configureSourceServer(t, config)
}

func installSourceGenesis(t *testing.T, genesis fixture, config state2.Config) {
	t.Helper()
	installed, err := state2.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := installed.AcceptEpoch(t.Context(), genesis.epoch, genesis.inputs, genesis.materializations); err != nil {
		_ = installed.Close()
		t.Fatal(err)
	}
	if err := installed.Close(); err != nil {
		t.Fatal(err)
	}
}

func configureSourceServer(t *testing.T, config state2.Config) state2.Config {
	configured, _, _ := configureSourceServerWithClient(t, config)
	return configured
}

func configureSourceServerWithClient(t *testing.T, config state2.Config) (state2.Config, testCertificate, []byte) {
	t.Helper()
	clientAuthority := makeTestAuthority(t, 0x61, "source-duty-client-root")
	client := makeTestLeaf(t, clientAuthority, 0x62, "source-duty-client.test", false)
	serverAuthority := makeTestAuthority(t, 0x71, "source-duty-server-root")
	server := makeTestLeaf(t, serverAuthority, 0x72, "source-duty-server.test", true)
	config.Source.ServeAddress = availableAddresses(t, 1)[0]
	config.Source.ServeCertificate = server.certificate
	config.Source.ServeClientRootPEM = clientAuthority.rootPEM
	config.Source.ServeClientKeyDigests = [][32]byte{client.pin}
	return config, client, serverAuthority.rootPEM
}

func TestServingSourceDutyKeepsOpeningRoleRootAfterChdir(t *testing.T) {
	genesis := newFixture(t)
	successor := nextFixture(t, genesis)
	config := advancingServingSourceConfig(t, genesis)
	openingDirectory := t.TempDir()
	laterDirectory := t.TempDir()
	t.Chdir(openingDirectory)
	// Configuration admits only absolute clean paths (G7, #772); the opening
	// root is fixed at Open and must survive a later working-directory change.
	config.LocalRoleStateRoot = filepath.Join(openingDirectory, "roles")

	serving, err := state2.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	current, err := serving.Current()
	if err != nil {
		_ = serving.Close()
		t.Fatal(err)
	}
	roleRoot := filepath.Join(openingDirectory, "roles")
	clock := func() time.Time { return time.Unix(genesis.now, 0).UTC() }
	family := sha256.Sum256([]byte(genesis.accepted[0].family))
	if conflict, err := duty2.ReadConflict(roleRoot, clock, genesis.accepted[0].nodeID, family); err != nil || !conflict {
		_ = serving.Close()
		t.Fatalf("serving Source duty at opening root = %t, %v; want retained", conflict, err)
	}

	t.Chdir(laterDirectory)
	advancedReceipt, err := serving.AcceptEpoch(context.Background(), successor.epoch, successor.inputs, successor.materializations)
	if err != nil {
		_ = serving.Close()
		t.Fatalf("accept after working directory changed: %v", err)
	}
	advanced := advancedReceipt.Snapshot
	afterOriginal := current.ValidUntil.Add(time.Minute)
	if conflict, err := duty2.ReadConflict(roleRoot, func() time.Time { return afterOriginal }, advanced.SourceNodeID,
		sha256.Sum256([]byte(advanced.SourceFamily))); err != nil || !conflict {
		_ = serving.Close()
		t.Fatalf("successor Source duty at opening root = %t, %v; want retained", conflict, err)
	}
	if err := serving.Close(); err != nil {
		t.Fatalf("close after working directory changed: %v", err)
	}
	if conflict, err := duty2.ReadConflict(roleRoot, clock, advanced.SourceNodeID,
		sha256.Sum256([]byte(advanced.SourceFamily))); err != nil || conflict {
		t.Fatalf("serving Source duty after close = %t, %v; want released", conflict, err)
	}
}
