package state_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
)

func TestOfflineAcceptRejectsCandidateConflictingWithPendingEpoch(t *testing.T) {
	genesis := newFixture(t)
	// Allow slow Source setup and storage up to the last whole second
	// before the rejected future Record becomes eligible at genesis + 60s.
	pending := futureFixture(t, genesis, genesis.now+59)
	conflicting := nextFixtureWithSeed(t, genesis, "offline-pending-conflict")
	config, closeSources := sourceEnvironment(t, genesis, pending, pending)
	defer closeSources()

	endpoint, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = endpoint.Close() })
	staged, err := endpoint.Refresh(context.Background())
	if err != nil {
		t.Fatalf("stage pending Epoch: %v", err)
	}
	if staged.PendingEpoch != pendingEpoch || staged.PendingDigest != pending.epochDigest {
		t.Fatalf("stage pending: epoch=%d pending=%d digestMatch=%t", staged.Epoch, staged.PendingEpoch, staged.PendingDigest == pending.epochDigest)
	}
	if err := endpoint.Close(); err != nil {
		t.Fatal(err)
	}

	offline := fixtureConfig(genesis, config.Root, time.Time{})
	// Reopen offline without rewinding the clock used to stage the pending Epoch.
	offline.Clock = config.Clock
	offline.ObserveClock = config.ObserveClock
	opened, err := state.Open(offline)
	if err != nil {
		t.Fatalf("open pending root offline: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	if _, err := opened.AcceptEpoch(context.Background(), conflicting.epoch, conflicting.inputs, conflicting.materializations); err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("conflicting offline accept returned %v", err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}

	restarted, err := state.Open(offline)
	if err != nil {
		t.Fatalf("reopen conflict root: %v", err)
	}
	defer restarted.Close()
	current, err := restarted.Current()
	if err != nil || !current.Conflicting || current.Epoch != genesisEpoch || current.Digest != genesis.epochDigest ||
		current.PendingEpoch != pendingEpoch || current.PendingDigest != pending.epochDigest {
		t.Fatalf("reopened conflict: epoch=%d pending=%d conflict=%t err=%v", current.Epoch, current.PendingEpoch, current.Conflicting, err)
	}
	if _, err := restarted.AcceptEpoch(context.Background(), pending.epoch, pending.inputs, pending.materializations); err == nil || !strings.Contains(err.Error(), "persistent") {
		t.Fatalf("accept after durable conflict returned %v", err)
	}
}

func TestReopenRefusesSignedPendingGenerationUnderWrongName(t *testing.T) {
	genesis := newFixture(t)
	pending := futureFixture(t, genesis, genesis.now+20)
	replacement := buildFixtureEpoch(t, genesis, pendingEpoch, genesis.epochDigest,
		sha256.Sum256([]byte("different-pending-assignment")),
		time.Unix(pending.now, 0).UTC(), time.Unix(genesis.now+3600, 0).UTC())
	if replacement.epochDigest == pending.epochDigest {
		t.Fatal("replacement did not change the signed Epoch digest")
	}
	config, closeSources := sourceEnvironment(t, genesis, pending, pending)
	defer closeSources()
	opened, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	staged, err := opened.Refresh(context.Background())
	if err != nil || staged.PendingDigest != pending.epochDigest {
		t.Fatalf("stage pending Epoch: snapshot=%+v err=%v", staged, err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
	currentPath := filepath.Join(config.Root, "current")
	controlPath := filepath.Join(config.Root, "distribution", "current")
	currentBefore, err := os.ReadFile(currentPath)
	if err != nil {
		t.Fatal(err)
	}
	controlBefore, err := os.ReadFile(controlPath)
	if err != nil {
		t.Fatal(err)
	}
	pendingPath := filepath.Join(config.Root, "generations", fmt.Sprintf("%x", pending.epochDigest), "epoch.bin")
	if err := os.WriteFile(pendingPath, replacement.epoch, 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := state.Open(config)
	if err == nil {
		_ = reopened.Close()
		t.Fatal("reopen accepted a different signed Epoch under the pending generation name")
	}
	if !strings.Contains(err.Error(), "generation identity") {
		t.Fatalf("reopen error = %v, want generation identity refusal", err)
	}
	currentAfter, currentErr := os.ReadFile(currentPath)
	controlAfter, controlErr := os.ReadFile(controlPath)
	if currentErr != nil || controlErr != nil || string(currentAfter) != string(currentBefore) || string(controlAfter) != string(controlBefore) {
		t.Fatalf("failed recovery changed durable pointers: current=%v control=%v", currentErr, controlErr)
	}
}

func TestOfflineAcceptStagesFutureSuccessorAndOnlySourceWavePromotesIt(t *testing.T) {
	genesis := newFixture(t)
	pending := futureFixture(t, genesis, genesis.now+20)
	config, closeSources := sourceEnvironment(t, genesis, pending, pending)
	defer closeSources()

	owner, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := owner.AcceptEpoch(t.Context(), pending.epoch, pending.inputs, pending.materializations)
	if err != nil {
		t.Fatal(err)
	}
	staged := receipt.Snapshot
	if !receipt.Pending || staged.Digest != genesis.epochDigest || staged.PendingDigest != pending.epochDigest ||
		staged.PendingEpoch != pendingEpoch || !staged.TrustedTime.IsZero() || staged.SourceAttempts != 0 {
		t.Fatalf("offline staging: %+v, %v", staged, err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}

	later := time.Unix(genesis.now+21, 0).UTC()
	config.Clock = advancingVerificationClock(later)
	config.ObserveClock = config.Clock
	reopened, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	repeatedReceipt, err := reopened.AcceptEpoch(t.Context(), pending.epoch, pending.inputs, pending.materializations)
	if err != nil {
		t.Fatal(err)
	}
	repeated := repeatedReceipt.Snapshot
	if repeated.Digest != genesis.epochDigest || repeated.PendingDigest != pending.epochDigest || !repeated.TrustedTime.IsZero() {
		t.Fatalf("offline replay promoted or lost the pending Epoch: %+v, %v", repeated, err)
	}
	activated, err := reopened.Refresh(t.Context())
	if err != nil || activated.Digest != pending.epochDigest || activated.PendingEpoch != 0 || activated.SourceAttempts != 2 {
		t.Fatalf("complete Source wave did not activate the retained Epoch: %+v, %v", activated, err)
	}
	replayedReceipt, err := reopened.AcceptEpoch(t.Context(), pending.epoch, pending.inputs, pending.materializations)
	if err != nil {
		t.Fatal(err)
	}
	replayed := replayedReceipt.Snapshot
	if activated.TrustedTime.IsZero() || !replayed.TrustedTime.Equal(activated.TrustedTime) {
		t.Fatalf("offline replay changed the Source's trusted floor: before=%v after=%v err=%v", activated.TrustedTime, replayed.TrustedTime, err)
	}
}

func TestSourceRefreshRefusesExpiredPendingEpoch(t *testing.T) {
	genesis := newFixture(t)
	validFrom := time.Unix(genesis.now, 0).UTC().Add(20 * time.Second)
	// The Sources must retain a current Epoch through their real disk setup.
	// The reader crosses the expiry explicitly after persisting the pending one.
	validUntil := validFrom.Add(5 * time.Minute)
	pending := buildFixtureEpoch(t, genesis, pendingEpoch, genesis.epochDigest,
		sha256.Sum256([]byte("expired-pending-assignment-seed")), validFrom, validUntil)
	pending.now = validFrom.Unix()
	config, closeSources := sourceEnvironment(t, genesis, pending, pending)
	defer closeSources()

	endpoint, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := endpoint.Refresh(context.Background()); err != nil {
		_ = endpoint.Close()
		t.Fatalf("stage pending Epoch: %v", err)
	}
	if err := endpoint.Close(); err != nil {
		t.Fatal(err)
	}

	expired := validUntil.Add(time.Second)
	config.Clock = advancingVerificationClock(expired)
	config.ObserveClock = config.Clock
	restarted, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if _, err := restarted.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "strictly current") {
		t.Fatalf("expired pending refresh returned %v", err)
	}
	current, err := restarted.Current()
	if err != nil || current.Epoch != genesisEpoch || current.PendingDigest != pending.epochDigest || current.Conflicting {
		t.Fatalf("expired pending snapshot=%+v err=%v", current, err)
	}
}

func TestSourceRefreshRejectsCandidateConflictingWithPendingEpoch(t *testing.T) {
	genesis := newFixture(t)
	pending := futureFixture(t, genesis, genesis.now+20)
	conflicting := nextFixtureWithSeed(t, genesis, "source-pending-conflict")
	now := time.Unix(genesis.now, 0).UTC()
	clientAuthority := makeTestAuthority(t, 0x81, "pending-client-root")
	client := makeTestLeaf(t, clientAuthority, 0x82, "pending-endpoint.test", false)
	firstAuthority := makeTestAuthority(t, 0x83, "pending-first-source-root")
	secondAuthority := makeTestAuthority(t, 0x84, "pending-second-source-root")
	firstServer := makeTestLeaf(t, firstAuthority, 0x85, "pending-first-source.test", true)
	secondServer := makeTestLeaf(t, secondAuthority, 0x86, "pending-second-source.test", true)
	addresses := availableAddresses(t, 4)
	first := openTestSource(t, pending, addresses[0], firstServer, clientAuthority.rootPEM, client.pin)
	second := openTestSource(t, pending, addresses[1], secondServer, clientAuthority.rootPEM, client.pin)
	t.Cleanup(func() { _ = first.Close() })
	t.Cleanup(func() { _ = second.Close() })

	config := fixtureConfig(genesis, t.TempDir(), now)
	installGenesis(t, config, genesis)
	config.Now = time.Time{}
	config.Clock = advancingVerificationClock(now)
	config.ObserveClock = config.Clock
	config.Source.ClientCertificate = client.certificate
	config.Source.OrderSeed = sha256.Sum256([]byte("pending-conflict-source-order"))
	config.Source.Sources = sourcePair(addresses[:2], firstAuthority, secondAuthority, firstServer, secondServer)
	endpoint, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = endpoint.Close() })
	if _, err := endpoint.Refresh(context.Background()); err != nil {
		t.Fatalf("stage pending Epoch: %v", err)
	}
	if err := endpoint.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	now = time.Unix(genesis.now+21, 0).UTC()
	config.Clock = advancingVerificationClock(now)
	config.ObserveClock = config.Clock

	replacementFirst := openTestSource(t, conflicting, addresses[2], firstServer, clientAuthority.rootPEM, client.pin)
	replacementSecond := openTestSource(t, conflicting, addresses[3], secondServer, clientAuthority.rootPEM, client.pin)
	t.Cleanup(func() { _ = replacementFirst.Close() })
	t.Cleanup(func() { _ = replacementSecond.Close() })
	config.Source.Sources = sourcePair(addresses[2:], firstAuthority, secondAuthority, firstServer, secondServer)
	restarted, err := state.Open(config)
	if err != nil {
		t.Fatalf("reopen pending root: %v", err)
	}
	t.Cleanup(func() { _ = restarted.Close() })
	if _, err := restarted.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("conflicting Source refresh returned %v", err)
	}
	if err := restarted.Close(); err != nil {
		t.Fatal(err)
	}

	conflicted, err := state.Open(config)
	if err != nil {
		t.Fatalf("reopen conflict root: %v", err)
	}
	defer conflicted.Close()
	current, err := conflicted.Current()
	if err != nil || !current.Conflicting || current.Epoch != genesisEpoch || current.PendingDigest != pending.epochDigest {
		t.Fatalf("reopened conflict snapshot=%+v err=%v", current, err)
	}
	if _, err := conflicted.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "persistent source conflict") {
		t.Fatalf("refresh after durable conflict returned %v", err)
	}
}

func installGenesis(t *testing.T, config state.Config, genesis fixture) {
	t.Helper()
	installed, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := installed.AcceptEpoch(context.Background(), genesis.epoch, genesis.inputs, genesis.materializations); err != nil {
		_ = installed.Close()
		t.Fatal(err)
	}
	if err := installed.Close(); err != nil {
		t.Fatal(err)
	}
}

func sourcePair(addresses []string, firstAuthority, secondAuthority, firstServer, secondServer testCertificate) [2]source.Source {
	return [2]source.Source{
		{Address: addresses[0], ServerName: "pending-first-source.test", Identity: sha256.Sum256([]byte("pending-first-source")),
			Family: "pending-first-source-family", EndpointHandle: "pending-first-source-handle", RootPEM: firstAuthority.rootPEM, LeafKeyDigest: firstServer.pin},
		{Address: addresses[1], ServerName: "pending-second-source.test", Identity: sha256.Sum256([]byte("pending-second-source")),
			Family: "pending-second-source-family", EndpointHandle: "pending-second-source-handle", RootPEM: secondAuthority.rootPEM, LeafKeyDigest: secondServer.pin},
	}
}

const (
	genesisEpoch = 1
	pendingEpoch = 2
)

// With the catalog at capacity the journal still names exactly one pending
// successor. This case also permits counting generation reads via Go coverage.
func TestReopenFullPendingChain(t *testing.T) {
	value := newFixture(t)
	root := t.TempDir()
	now := time.Unix(value.now, 0).UTC()
	var current [32]byte
	for n := uint64(1); n <= 64; n++ {
		if n > 1 {
			from := now.Add(-time.Second)
			if n == 64 {
				current = value.epochDigest
				from = now.Add(30 * time.Second)
			}
			value = buildFixtureEpoch(t, value, n, value.epochDigest, [32]byte{byte(n)}, from, now.Add(time.Hour))
		}
		if err := state.CommitRetainedGenerationForTest(root, fmt.Sprintf("%x", value.epochDigest), value.epoch, value.inputs, n == 63); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.CommitRetainedControlForTest(root, 63, current, value.epochDigest, now.Add(30*time.Second).Unix()); err != nil {
		t.Fatal(err)
	}
	cfg := fixtureConfig(value, root, now.Add(30*time.Second))
	opened, err := state.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	snapshot, err := opened.Current()
	if err != nil || snapshot.Epoch != 63 || snapshot.Digest != current || snapshot.PendingEpoch != 64 || snapshot.PendingDigest != value.epochDigest {
		t.Fatalf("current=%d pending=%d err=%v", snapshot.Epoch, snapshot.PendingEpoch, err)
	}
}

func TestReopenRequiresExactPendingGenerationAndTime(t *testing.T) {
	for _, missing := range []bool{true, false} {
		genesis := newFixture(t)
		pending := futureFixture(t, genesis, genesis.now+20)
		root := t.TempDir()
		for _, v := range []fixture{genesis, pending} {
			if missing && v.epochDigest == pending.epochDigest {
				continue
			}
			if err := state.CommitRetainedGenerationForTest(root, fmt.Sprintf("%x", v.epochDigest), v.epoch, v.inputs, v.epochDigest == genesis.epochDigest); err != nil {
				t.Fatal(err)
			}
		}
		from := pending.now
		if !missing {
			from++
		}
		if err := state.CommitRetainedControlForTest(root, 1, genesis.epochDigest, pending.epochDigest, from); err != nil {
			t.Fatal(err)
		}
		if s, err := state.Open(fixtureConfig(genesis, root, time.Unix(from, 0))); err == nil {
			s.Close()
			t.Fatalf("accepted invalid pending (missing=%t)", missing)
		} else if !strings.Contains(err.Error(), "pending Epoch") {
			t.Fatal(err)
		}
	}
}
