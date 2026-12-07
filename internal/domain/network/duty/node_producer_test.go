package duty

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
)

func TestNodeProducerCheckRetriesUnsyncedStagingRemoval(t *testing.T) {
	producer, config, failSync, syncs := openObservedNodeProducer(t)
	for range 3 {
		if err := producer.Check(); err != nil {
			t.Fatal(err)
		}
	}
	if *syncs != 0 {
		t.Fatalf("confirmed history triggered %d directory syncs", *syncs)
	}

	staging := filepath.Join(config.Root, ".stage-interrupted")
	if err := writeOwnedFixture(staging, []byte("interrupted")); err != nil {
		t.Fatal(err)
	}
	*failSync = true
	for range 2 {
		if err := producer.Check(); !errors.Is(err, errNodeDirectorySync) {
			t.Fatalf("check accepted an unsynced removal: %v", err)
		}
		if _, err := os.Stat(staging); !os.IsNotExist(err) {
			t.Fatalf("staging was not removed before sync: %v", err)
		}
	}
	*failSync = false
	for range 2 {
		if err := producer.Check(); err != nil {
			t.Fatal(err)
		}
	}
	if *syncs != 3 {
		t.Fatalf("two failures and one confirmation triggered %d directory syncs", *syncs)
	}
}

func TestNodeProducerCheckRecoversInterruptedPublication(t *testing.T) {
	for _, test := range []struct {
		name           string
		visibleCurrent bool
	}{
		{name: "missing current"},
		{name: "visible current before directory sync", visibleCurrent: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			producer, config, failSync, syncs := openObservedNodeProducer(t)
			previous := producer.original.current
			next := interruptForeignPublication(t, config, test.visibleCurrent)
			*syncs = 0
			*failSync = true
			for range 2 {
				if err := producer.Check(); !errors.Is(err, errNodeDirectorySync) {
					t.Fatalf("check accepted an unconfirmed generation: %v", err)
				}
				if producer.original.current != previous {
					t.Fatal("failed directory sync advanced the producer's generation")
				}
			}
			*failSync = false
			for range 2 {
				if err := producer.Check(); err != nil {
					t.Fatal(err)
				}
			}
			pointer, err := os.ReadFile(filepath.Join(config.Root, "current"))
			if err != nil || string(pointer) != next+"\n" || producer.original.current != next || *syncs != 3 {
				t.Fatalf("recovery current = %q, producer = %q, syncs = %d, err = %v", pointer, producer.original.current, *syncs, err)
			}
		})
	}
}

var errNodeDirectorySync = errors.New("directory sync failed")

func openObservedNodeProducer(t *testing.T) (*NodeProducer, Config, *bool, *int) {
	t.Helper()
	failSync, syncs := false, 0
	now := time.Unix(1800000000, 0).UTC()
	config := Config{
		Root:   filepath.Join(t.TempDir(), "roles"),
		Clock:  func() time.Time { return now },
		Create: true,
		syncDirectory: func(root string) error {
			syncs++
			if failSync {
				return errNodeDirectorySync
			}
			return durablefile.SyncDirectory(root)
		},
	}
	facts := NodeParticipation{Identity: [32]byte{1}, FamilyID: [32]byte{2}, Assignment: "initiator", EpochUntil: now.Add(time.Minute), RecordUntil: now.Add(2 * time.Minute)}
	producer, err := OpenNodeProducer(t.Context(), config, facts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		failSync = false
		if err := producer.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	if err := producer.Live(); err != nil {
		t.Fatal(err)
	}
	config.Create = false
	syncs = 0
	return producer, config, &failSync, &syncs
}

func interruptForeignPublication(t *testing.T, config Config, visibleCurrent bool) string {
	t.Helper()
	store, err := OpenOperation(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	pointer := filepath.Join(config.Root, "current")
	if err := os.Remove(pointer); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(pointer, 0700); err != nil {
		t.Fatal(err)
	}
	foreign := Duty{Identity: [32]byte{9}, Family: [32]byte{10}, Class: "direct-source", State: "live", NotAfter: config.Clock().Add(time.Minute)}
	if err := store.Replace([32]byte{11}, []Duty{foreign}); err == nil {
		t.Fatal("obstructed pointer replacement unexpectedly succeeded")
	}
	generation, next, present, err := loadWatermark(config.Root)
	if err != nil || !present || generation != store.state.Generation+1 || store.lease.directoryConfirmed() {
		t.Fatalf("failed replacement did not retain an unconfirmed successor: %d %q %t %v", generation, next, present, err)
	}
	if err := os.Remove(pointer); err != nil {
		t.Fatal(err)
	}
	if visibleCurrent {
		// Show the exact post-rename prefix without the final directory sync.
		staging := filepath.Join(config.Root, ".current-interrupted")
		if err := writeOwnedFixture(staging, []byte(next+"\n")); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(staging, pointer); err != nil {
			t.Fatal(err)
		}
	}
	return next
}

func TestOriginalRendezvousNodeProducerRetainsConflictThroughExpiredWorkJoin(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	config := Config{Root: filepath.Join(t.TempDir(), "roles"), Clock: func() time.Time { return now }, Create: true}
	facts := NodeParticipation{Identity: [32]byte{1}, FamilyID: [32]byte{2}, Assignment: "rendezvous", EpochUntil: now.Add(time.Minute), RecordUntil: now.Add(2 * time.Minute)}
	legacy, err := nodeParticipationRestriction(facts, NodeLive)
	if err != nil || legacy.Class != "route-rendezvous" {
		t.Fatal("legacy assignment classification changed", legacy, err)
	}
	producer, err := OpenNodeProducer(t.Context(), config, facts)
	if err != nil {
		t.Fatal(err)
	}
	if err := producer.Live(); err != nil {
		t.Fatal(err)
	}
	config.Create = false
	now = now.Add(3 * time.Minute)
	if err := producer.Check(); err == nil {
		t.Fatal("expired work admitted")
	}
	store, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.state.Duties) != 1 || store.state.Duties[0].Class != "node-duty" || store.state.Duties[0].NotAfter != facts.EpochUntil.Unix() {
		t.Fatal("duplicate fence or renewed assignment", store.state.Duties)
	}
	if conflict, err := store.Conflict(facts.Identity, facts.FamilyID); err != nil || !conflict {
		t.Fatal("physical join conflict expired", err)
	}
	foreign := [32]byte{9}
	if err := store.Replace(foreign, []Duty{{Identity: [32]byte{3}, Family: facts.FamilyID, Class: "direct-source", State: "live", NotAfter: now.Add(time.Minute)}}); !errors.Is(err, ErrLocalRoleConflict) {
		t.Fatal("Source crossed held Node join", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if fresh, err := OpenNodeProducer(t.Context(), config, facts); err == nil || fresh != nil {
		t.Fatal("expired original minted", err)
	}
	if err := producer.Close(context.Background()); err != nil {
		t.Fatal("original joined removal", err)
	}
	store, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if conflict, err := store.Conflict(facts.Identity, facts.FamilyID); err != nil || conflict {
		t.Fatal("joined producer did not release", err)
	}
	if err := store.Replace(foreign, []Duty{{Identity: [32]byte{3}, Family: facts.FamilyID, Class: "direct-source", State: "live", NotAfter: now.Add(time.Minute)}}); err != nil {
		t.Fatal("fresh Source refused after physical join", err)
	}
}

// These actual journal tests exercise local producer lifetime only. Supplied
// restriction facts do not establish authenticated State or Route admission.
func TestNodeProducerOriginalCallerAndForeignSourceRetention(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	config := Config{Root: filepath.Join(t.TempDir(), "roles"), Clock: func() time.Time { return now }, Create: true}
	store, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	source := [32]byte{7}
	sourceIdentity, sourceFamily := [32]byte{8}, [32]byte{9}
	if err := store.Replace(source, []Duty{{Identity: sourceIdentity, Family: sourceFamily, Class: "direct-source", State: "live", NotAfter: now.Add(time.Second)}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	config.Create = false
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	facts := NodeParticipation{Identity: [32]byte{1}, Family: "node-family", Assignment: "initiator", EpochUntil: now.Add(time.Minute), RecordUntil: now.Add(2 * time.Minute)}
	producer, err := OpenNodeProducer(ctx, config, facts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close(context.Background()) })
	if err := producer.Live(); err != nil {
		t.Fatal(err)
	}
	if err := producer.Check(); err != nil {
		t.Fatal(err)
	}
	// The producer does not hold a lease across its original runtime.
	store, err = OpenOperation(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	family := sha256.Sum256([]byte(facts.Family))
	if conflict, err := store.Conflict(facts.Identity, family); err != nil || !conflict {
		t.Fatalf("missing joined-use exclusion: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	copy := *producer
	cancel()
	if err := copy.Check(); err == nil {
		t.Fatal("canceled producer admitted work")
	}
	if err := copy.Live(); err == nil {
		t.Fatal("canceled producer recreated live record")
	}
	if err := copy.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := producer.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	store, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if conflict, err := store.Conflict(facts.Identity, family); err != nil || conflict {
		t.Fatalf("joined producer retained exclusion: %v", err)
	}
	now = now.Add(3 * time.Minute)
	if conflict, err := store.Conflict(sourceIdentity, sourceFamily); err != nil || !conflict {
		t.Fatalf("Node erased or expired foreign live Source: %v", err)
	}
}

func TestNodeProducerReopenCannotRollbackOrForkObservedGeneration(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	config := Config{Root: filepath.Join(t.TempDir(), "roles"), Clock: func() time.Time { return now }, Create: true}
	facts := NodeParticipation{Identity: [32]byte{1}, FamilyID: [32]byte{2}, Assignment: "initiator", EpochUntil: now.Add(time.Minute), RecordUntil: now.Add(2 * time.Minute)}
	producer, err := OpenNodeProducer(context.Background(), config, facts)
	if err != nil {
		t.Fatal(err)
	}
	if err := producer.Live(); err != nil {
		t.Fatal(err)
	}
	// Capture a fully coherent prior root, not malformed or partially synced
	// bytes. Later restore only this test-owned root after all leases close.
	entries, err := os.ReadDir(config.Root)
	if err != nil {
		t.Fatal(err)
	}
	prior := make(map[string][]byte)
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(config.Root, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		prior[entry.Name()] = raw
	}
	config.Create = false
	store, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Replace([32]byte{9}, []Duty{{Identity: [32]byte{10}, Family: [32]byte{11}, Class: "direct-source", State: "live", NotAfter: now.Add(time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := producer.Check(); err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(config.Root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := os.Remove(filepath.Join(config.Root, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	for name, raw := range prior {
		if err := writeOwnedFixture(filepath.Join(config.Root, name), raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := producer.Check(); err == nil {
		t.Fatal("coherent older history revived original producer")
	}
	store, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Replace([32]byte{12}, []Duty{{Identity: [32]byte{13}, Family: [32]byte{14}, Class: "direct-source", State: "live", NotAfter: now.Add(time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	if store.state.Generation != producer.original.generation || store.current == producer.original.current {
		t.Fatal("negative control did not create a coherent same-generation fork")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := producer.Check(); err == nil {
		t.Fatal("coherent same-generation fork revived original producer")
	}
	if err := producer.Live(); err == nil {
		t.Fatal("rolled-back history admitted live replacement")
	}
	if err := producer.Close(context.Background()); err == nil {
		t.Fatal("rolled-back history reported successful removal")
	}
	store, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if len(store.state.Duties) != 2 {
		t.Fatal("failed original cleanup changed restored history")
	}
}

func TestNodeProducerExpiryAndFailedCleanupRetainHistory(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	config := Config{Root: filepath.Join(t.TempDir(), "roles"), Clock: func() time.Time { return now }, Create: true}
	facts := NodeParticipation{Identity: [32]byte{1}, FamilyID: [32]byte{2}, Assignment: "initiator", EpochUntil: now.Add(time.Minute), RecordUntil: now.Add(2 * time.Minute)}
	producer, err := OpenNodeProducer(context.Background(), config, facts)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := OpenNodeProducer(context.Background(), config, facts); !errors.Is(err, ErrLocalRoleConflict) || duplicate != nil {
		t.Fatalf("duplicate original admitted: %v", err)
	}
	cleanup, cancel := context.WithCancel(context.Background())
	cancel()
	first := producer.Close(cleanup)
	if !errors.Is(first, context.Canceled) || producer.Close(context.Background()) != first {
		t.Fatal("failed cleanup became successful")
	}
	config.Create = false
	store, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if conflict, err := store.Conflict(facts.Identity, facts.FamilyID); err != nil || !conflict {
		t.Fatal("failed cleanup erased conflict", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	now = facts.EpochUntil
	if err := producer.Check(); err == nil {
		t.Fatal("expired/closed producer admitted work")
	}
	store, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if len(store.state.Duties) != 1 {
		t.Fatal("expiration erased retained journal without transaction")
	}
}

func TestLiveNodeProducerExpiryDeniesWorkWithoutReleasingConflict(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	config := Config{Root: filepath.Join(t.TempDir(), "roles"), Clock: func() time.Time { return now }, Create: true}
	facts := NodeParticipation{Identity: [32]byte{1}, FamilyID: [32]byte{2}, Assignment: "responder", EpochUntil: now.Add(time.Minute), RecordUntil: now.Add(2 * time.Minute)}
	producer, err := OpenNodeProducer(context.Background(), config, facts)
	if err != nil {
		t.Fatal(err)
	}
	if err := producer.Live(); err != nil {
		t.Fatal(err)
	}
	now = facts.EpochUntil
	if err := producer.Check(); err == nil {
		t.Fatal("live conflict extended expired work authority")
	}
	replacement := facts
	replacement.EpochUntil, replacement.RecordUntil = now.Add(time.Hour), now.Add(2*time.Hour)
	if newer, err := OpenNodeProducer(context.Background(), config, replacement); newer != nil || !errors.Is(err, ErrLocalRoleConflict) {
		if newer != nil {
			_ = newer.Close(context.Background())
		}
		t.Fatal("fresh producer pruned unjoined original", err)
	}
	store, err := OpenOperation(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	conflict, err := store.Conflict(facts.Identity, facts.FamilyID)
	if closeErr := store.Close(); err != nil || closeErr != nil || !conflict {
		t.Fatal("expiry or refused replacement lost original conflict", err, closeErr)
	}
	// Node composition separately proves that this owning release occurs only
	// after actual Route join. This component checks durable producer semantics.
	if err := producer.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	newer, err := OpenNodeProducer(context.Background(), config, replacement)
	if err != nil {
		t.Fatal("joined original prevented genuinely fresh producer", err)
	}
	if err := newer.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestNodeProducerConcurrentCopiesCloseOnce(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	config := Config{Root: filepath.Join(t.TempDir(), "roles"), Clock: func() time.Time { return now }, Create: true}
	facts := NodeParticipation{Identity: [32]byte{1}, FamilyID: [32]byte{2}, Assignment: "initiator", EpochUntil: now.Add(time.Minute), RecordUntil: now.Add(2 * time.Minute)}
	producer, err := OpenNodeProducer(context.Background(), config, facts)
	if err != nil {
		t.Fatal(err)
	}
	copy := *producer
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			if err := copy.Close(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	if producer.Check() == nil || producer.Live() == nil {
		t.Fatal("retired copy revived original")
	}
	config.Create = false
	store, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if len(store.state.Duties) != 0 {
		t.Fatal("joined original retained conflict")
	}
}

func TestNodeProducerExpiryDuringOriginalJournalReadRefusesHandoff(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	end := now.Add(time.Minute)
	armed, reads := false, 0
	config := Config{Root: filepath.Join(t.TempDir(), "roles"), Create: true, Clock: func() time.Time {
		if armed {
			reads++
			if reads == 2 {
				now = end
			}
		}
		return now
	}}
	facts := NodeParticipation{Identity: [32]byte{1}, FamilyID: [32]byte{2}, Assignment: "initiator", EpochUntil: end, RecordUntil: end.Add(time.Minute)}
	producer, err := OpenNodeProducer(context.Background(), config, facts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close(context.Background()) })
	if err := producer.Live(); err != nil {
		t.Fatal(err)
	}
	// Admission observes currentness first; the original durable Open then
	// observes expiration. The same unchanged fact must not become a permit
	// merely because it was current before journal I/O.
	armed = true
	if err := producer.Check(); err == nil || reads < 3 {
		t.Fatal("post-I/O expiry published successful original check", err)
	}
	armed = false
	config.Create = false
	store, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if len(store.state.Duties) != 1 {
		t.Fatal("refusal erased original conflict without join")
	}
}

func TestNodeProducerMissingHistoryCannotRecreateOriginal(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	config := Config{Root: filepath.Join(t.TempDir(), "roles"), Clock: func() time.Time { return now }, Create: true}
	facts := NodeParticipation{Identity: [32]byte{1}, Family: "node-family", Assignment: "initiator", EpochUntil: now.Add(time.Minute), RecordUntil: now.Add(2 * time.Minute)}
	producer, err := OpenNodeProducer(context.Background(), config, facts)
	if err != nil {
		t.Fatal(err)
	}
	config.Create = false
	store, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Remove(producer.original.producer); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := producer.Check(); err == nil {
		t.Fatal("removed original passed Check")
	}
	if err := producer.Live(); err == nil {
		t.Fatal("removed original recreated participation")
	}
	first := producer.Close(context.Background())
	if first == nil || producer.Close(context.Background()) != first {
		t.Fatal("cleanup lost original refusal")
	}
	store, err = Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if len(store.state.Duties) != 0 {
		t.Fatal("refusal recreated removed history")
	}
}
