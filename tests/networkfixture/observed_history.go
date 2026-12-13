package networkfixture

import (
	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	epochfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	"os"
	"testing"
	"time"
)

// SeedObservedHistory accepts the original archived inputs through the State owner at each observation.
func SeedObservedHistory(t testing.TB, cfg state.Config, epochs []epochfixture.ObservedEpoch) {
	t.Helper()
	if cfg.LocalRoleStateRoot != "" {
		if err := os.Mkdir(cfg.LocalRoleStateRoot, 0700); err != nil {
			t.Fatal(err)
		}
		if err := duty.Initialize(t.Context(), duty.Config{Root: cfg.LocalRoleStateRoot, Clock: func() time.Time { return epochs[0].At }}); err != nil {
			t.Fatal(err)
		}
	}
	for i, e := range epochs {
		started := time.Now()
		cfg.Clock = func() time.Time { return e.At.Add(time.Since(started)) }
		cfg.ObserveClock = cfg.Clock
		cfg.ClockObservationFile = ""
		owner, err := state.Open(cfg)
		if err != nil {
			t.Fatal("seed history", i, err)
		}
		if _, err := owner.AcceptEpoch(t.Context(), e.Epoch.Raw, e.Epoch.Inputs, e.Epoch.Materials); err != nil {
			t.Fatal("signed Epoch", i, err)
		}
		if len(e.Profile) != 0 {
			if _, err := owner.AcceptClosedProfile(e.Profile); err != nil {
				t.Fatal("signed profile", i, err)
			}
		}
		if err := owner.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
