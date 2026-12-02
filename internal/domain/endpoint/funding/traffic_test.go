package funding

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
)

func TestEndpointQuotaIsExplicit(t *testing.T) {
	plan := Plan{}
	budget, err := plan.OpenBudget()
	if err != nil || budget != nil {
		t.Fatal(budget, err)
	}
	reservation, err := plan.ReserveTraffic(t.Context(), budget, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	release, err := reservation.HoldRefill(t.Context(), 123)
	if err != nil || release != nil {
		t.Fatal("unexpected quota reservation", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reservation.HoldRefill(canceled, 123); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := reservation.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	plan.Work = hosting.Traffic{Tx: 1}
	if _, err := plan.OpenBudget(); err == nil {
		t.Fatal("partial quota accepted")
	}
	plan.HostingRoot = filepath.Join(t.TempDir(), "missing")
	if _, err := plan.OpenBudget(); err == nil {
		t.Fatal("missing configured quota accepted")
	}
	if _, err := plan.ReserveTraffic(t.Context(), nil, time.Now().Add(time.Minute)); err == nil {
		t.Fatal("configured quota bypassed")
	}
}
