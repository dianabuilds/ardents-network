//go:build linux || darwin

package funding

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
)

func TestEndpointRefillRetainsOriginalUntilJoined(t *testing.T) {
	iface := "lo"
	if runtime.GOOS == "darwin" {
		iface = "lo0"
	}
	now := time.Now().UTC().Truncate(time.Second)
	limit := admission.ForwardClass.ByteLimit()
	plan := Plan{HostingRoot: filepath.Join(t.TempDir(), "provider"),
		Work: hosting.Traffic{Tx: limit, Rx: limit}, Termination: hosting.Traffic{Tx: 1024}}
	if err := hosting.Initialize(plan.HostingRoot, hosting.Policy{
		Provider: "Endpoint", Start: now, End: now.Add(time.Hour),
		Unit: "MiB", Quantity: 512, Directions: "tx+rx", Interfaces: []string{iface}, LowWatermarkBytes: 1,
	}); err != nil {
		t.Fatal(err)
	}
	budget, err := plan.OpenBudget()
	if err != nil {
		t.Fatal(err)
	}
	defer budget.Close()
	ctx := t.Context()
	check := func(want uint64) {
		t.Helper()
		view, err := budget.Observe(ctx)
		if err != nil || view.ReservedBytes != want {
			t.Fatalf("reserved %d bytes, want %d: %v", view.ReservedBytes, want, err)
		}
	}
	original, err := plan.ReserveTraffic(ctx, budget, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	before := 2*limit + plan.Termination.Tx
	check(before)
	const delta = 32 << 20
	first, err := original.HoldRefill(ctx, delta)
	if err != nil || first == nil {
		t.Fatal("no staged refill", err)
	}
	release, err := first(true)
	if err != nil || release == nil {
		t.Fatal("missing joint refill", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if undo, err := original.HoldRefill(canceled, delta); !errors.Is(err, context.Canceled) || undo != nil {
		t.Fatal("canceled refill changed ownership", err)
	}
	check(before + delta)
	if undo, err := original.HoldRefill(ctx, delta-1); err == nil || undo != nil {
		t.Fatal("short refill admitted", err)
	}
	for i := 2; i <= 8; i++ {
		resolve, err := original.HoldRefill(ctx, delta)
		if err != nil {
			t.Fatal(i, err)
		}
		if undo, err := resolve(true); err != nil || undo != nil {
			t.Fatal("refill retained another return", i, err)
		}
		check(before + uint64(i)*delta)
	}
	if err := original.ReleaseJoined(); !errors.Is(err, hosting.ErrReservationInUse) {
		t.Fatal("original released before its refill joined", err)
	}
	if undo, err := original.HoldRefill(ctx, delta); !errors.Is(err, hosting.ErrUnavailable) || undo != nil {
		t.Fatal("retiring original accepted another refill", err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	check(before + 8*delta)
	if err := original.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	check(0)

	// Termination cannot cover even a one-byte shortfall in original work.
	plan.Work = hosting.Traffic{Tx: limit - 1}
	short, err := plan.ReserveTraffic(ctx, budget, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if undo, err := short.HoldRefill(ctx, delta); !errors.Is(err, hosting.ErrCapacity) || undo != nil {
		t.Fatal("refill borrowed termination", err)
	}
	check(limit - 1 + plan.Termination.Tx)
	if err := short.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	check(0)
}
