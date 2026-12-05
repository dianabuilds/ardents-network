package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	duty2 "github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/journal"
)

func TestFailedSourceGuardReleaseRetiresState(t *testing.T) {
	blockedRoot := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blockedRoot, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	state := &State{config: config{
		root: t.TempDir(), localRoles: blockedRoot, clock: func() time.Time { return now }, observe: func() time.Time { return now }, anchorWall: now, anchorMono: time.Now(),
		sourceInfo: source.Details{Configured: true, Identities: [2][32]byte{{1}, {2}}, Families: [2]string{"first", "second"}},
	}}
	state.distribution.CycleID = 1
	state.distribution.CycleDeadline = time.Now().Add(time.Hour).Unix()
	if err := state.releaseSourceWaveLocked(); err == nil || !strings.Contains(err.Error(), "release direct Source contact guard") {
		t.Fatalf("failed guard release returned %v", err)
	}
	if !state.closed || state.terminalErr == nil {
		t.Fatal("failed guard release left State available")
	}
}

func TestUncertainSourceWaveCommitKeepsLiveGuard(t *testing.T) {
	now := time.Unix(1_800_000_100, 0).UTC()
	root := t.TempDir()
	storage, err := openTestDurableRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	roleRoot := filepath.Join(t.TempDir(), "roles")
	state := &State{config: config{root: root, localRoles: roleRoot, clock: func() time.Time { return now },
		sourceInfo: source.Details{Configured: true, Identities: [2][32]byte{{1}, {2}}, Families: [2]string{"first", "second"}, OrderSeed: [32]byte{1}}},
		storage: storage}
	if _, _, err := state.startSourceWave(now); err != nil {
		t.Fatal(err)
	}
	failure := fmt.Errorf("%w: injected Source pointer sync", durable.ErrPointerSyncUncertain)
	first := completionEpoch(1, 1, now)
	second := completionEpoch(1, 2, now)
	_, err = state.completeSourceWaveWithConflictCommit(now, nil, []sourceResult{
		{slot: 0, decision: first, observations: [4]byte{journal.OutcomeValid}},
		{slot: 1, decision: second, observations: [4]byte{0, journal.OutcomeValid}},
	}, func(string, []byte) error { return failure })
	if !errors.Is(err, durable.ErrPointerSyncUncertain) || !state.closed {
		t.Fatalf("uncertain Source commit did not retire State: closed=%t err=%v", state.closed, err)
	}
	probe := func() time.Time { return now.Add(30 * time.Second) }
	if held, err := duty2.ReadConflict(roleRoot, probe, [32]byte{1}, [32]byte{}); err != nil || !held {
		t.Fatalf("uncertain Source commit lost its live guard: held=%t err=%v", held, err)
	}
}

func TestSourceWaveRefusesBeforeContactWhenDutyCapacityIsFull(t *testing.T) {
	now := time.Unix(1_800_000_100, 0).UTC()
	root := t.TempDir()
	roleRoot := filepath.Join(t.TempDir(), "roles")
	roles, err := duty2.Open(duty2.Config{Root: roleRoot, Clock: func() time.Time { return now }, Create: true})
	if err != nil {
		t.Fatal(err)
	}
	retained := make([]duty2.Duty, 63)
	for index := range retained {
		retained[index] = duty2.Duty{Identity: [32]byte{byte(index + 3)}, Family: [32]byte{byte(index + 3)},
			Class: "direct-source", State: "live", NotAfter: now.Add(time.Hour)}
	}
	if err := roles.Replace([32]byte{99}, retained); err != nil {
		t.Fatal(err)
	}
	if err := roles.Close(); err != nil {
		t.Fatal(err)
	}
	storage, err := openTestDurableRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	state := &State{config: config{root: root, localRoles: roleRoot, clock: func() time.Time { return now },
		sourceInfo: source.Details{Configured: true, Identities: [2][32]byte{{1}, {2}}, Families: [2]string{"first", "second"}, OrderSeed: [32]byte{1}}},
		storage: storage}
	if _, _, err := state.startSourceWave(now); !errors.Is(err, duty2.ErrInstallationSourceExhausted) {
		t.Fatalf("full duty capacity admitted the wave: %v", err)
	}
	if held, err := duty2.ReadConflict(roleRoot, func() time.Time { return now }, [32]byte{1}, [32]byte{}); err != nil || held {
		t.Fatalf("failed wave installed an unbounded partial guard: held=%t err=%v", held, err)
	}
}
