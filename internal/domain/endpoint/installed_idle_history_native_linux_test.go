//go:build linux && endpoint_pair_native && document_worker_installed

package endpoint

import (
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	epochfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
)

// Run under the installed account. Only the first signed generation is present
// at preparation. On reopening, the production Endpoint must obtain all successors.
func TestNativePreparePreIdleEndpointHistory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("requires installed account")
	}
	var input struct {
		Plan  HeadlessPlan
		First epochfixture.ObservedEpoch
	}
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 4<<20)).Decode(&input); err != nil {
		t.Fatal(err)
	}
	first, plan := input.First, input.Plan
	if first.Epoch.Number != 1 || len(first.Epoch.Materials) == 0 || time.Since(first.At) < 48*time.Hour || plan.ActivationRoot == "" {
		t.Fatal("missing original pre-idle enrollment inputs")
	}
	cfg, err := plan.Network()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	cfg.Clock = func() time.Time { return first.At.Add(time.Since(start)) }
	cfg.ObserveClock = cfg.Clock
	cfg.ClockObservationFile = ""
	bundle := source.Bundle{Epoch: first.Epoch.Raw, Inputs: first.Epoch.Inputs, Materials: first.Epoch.Materials[:1]}
	if err := prepareHistoryRoots(t.Context(), plan, cfg, bundle, first.Profile, plan.ActivationRoot, nil); err != nil {
		t.Fatal(err)
	}
	// Reopen at actual transfer time with the original independent clock.
	cfg, err = plan.Network()
	if err != nil {
		t.Fatal(err)
	}
	retained, err := state.OpenRetained(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := retained.CurrentRuntime(); err == nil {
		t.Error("expired pre-idle profile still admits work")
	}
	if err := retained.Close(); err != nil {
		t.Fatal(err)
	}
}
