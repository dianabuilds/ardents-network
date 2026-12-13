//go:build linux || darwin

package hosting

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
)

func TestMeasuredHostingWaitCancellationAndConfirmedResources(t *testing.T) {
	capture, err := measurement.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer capture.Stop()
	root, reading, now := hostingFixture(t)
	owner := openHostingFixture(t, root, reading, now)
	quantity := func(id runtimeevent.Instrument) runtimeevent.Measurement {
		return hostingQuantity(t, capture, id)
	}
	if v := quantity(runtimeevent.HostingObservedUsed); !v.Available || v.Current != 100 {
		t.Fatal("confirmed durable quantity absent", v)
	}
	<-owner.gate
	gateHeld := true
	defer func() {
		if gateHeld {
			owner.gate <- struct{}{}
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := owner.Observe(ctx); done <- err }()
	deadline := time.Now().Add(3 * time.Second)
	for quantity(runtimeevent.HostingWaiters).Current != 1 {
		if time.Now().After(deadline) {
			owner.gate <- struct{}{}
			gateHeld = false
			t.Fatal("wait never observed")
		}
		runtime.Gosched()
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	owner.gate <- struct{}{}
	gateHeld = false
	if v := quantity(runtimeevent.HostingWaiters); !v.Available || v.Current != 0 || v.Peak != 1 {
		t.Fatal("canceled waiter retained", v)
	}
	if v := quantity(runtimeevent.HostingObservedUsed); v.Available {
		t.Fatal("failed last observation presented current resources", v)
	}
	if _, err := owner.Observe(t.Context()); err != nil {
		t.Fatal(err)
	}
	if v := quantity(runtimeevent.HostingObservedUsed); !v.Available || v.Current != 100 {
		t.Fatal("confirmed recovery absent", v)
	}
}

func hostingQuantity(t *testing.T, capture *measurement.Capture, id runtimeevent.Instrument) runtimeevent.Measurement {
	t.Helper()
	capture.Sample()
	spec, _ := id.Spec()
	for _, v := range capture.Latest().Values {
		if v.Name == spec.Name {
			return v
		}
	}
	if id != runtimeevent.HostingWaiters {
		t.Fatalf("missing measurement %s", spec.Name)
	}
	return runtimeevent.Measurement{}
}

func TestHostingSampleAtGateHandoff(t *testing.T) {
	for _, tc := range []struct {
		name    string
		wantErr error
	}{
		{"capacity", ErrCapacity},
		{"uncertain", ErrUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture, err := measurement.Start()
			if err != nil {
				t.Fatal(err)
			}
			defer capture.Stop()
			root, reading, now := hostingFixture(t)
			owner := openHostingFixture(t, root, reading, now)
			reading.Interfaces[0].Tx += 7
			if tc.wantErr == ErrUncertain {
				owner.syncFile = failPeriodSync(true, errors.New("directory sync failed"))
			}
			// Make leave a rendezvous. Once the initial token has been taken,
			// the transaction cannot finish the handoff until the reader samples.
			synctest.Test(t, func(t *testing.T) {
				original := owner.gate
				defer func() { owner.gate = original }()
				owner.gate = make(chan struct{})
				done := make(chan error, 1)
				go func() {
					_, err := owner.Reserve(t.Context(), confirmationRequest(*now, 999))
					done <- err
				}()
				owner.gate <- struct{}{}
				synctest.Wait()
				for _, id := range []runtimeevent.Instrument{runtimeevent.HostingObservedUsed, runtimeevent.HostingObservedReserved, runtimeevent.HostingObservedRemaining} {
					if v := hostingQuantity(t, capture, id); v.Available {
						t.Errorf("available at failed handoff: %+v", v)
					}
				}
				<-owner.gate
				if err := <-done; !errors.Is(err, tc.wantErr) {
					t.Fatalf("Reserve = %v, want %v", err, tc.wantErr)
				}
			})
			if tc.wantErr == ErrUncertain {
				if !errors.Is(context.Cause(owner.Uncertainty()), ErrUncertain) {
					t.Fatal("missing uncertainty")
				}
				return
			}
			state, err := readCommittedHostingState(owner.root)
			if err != nil || state.Used != 107 || state.Reserved != 0 {
				t.Fatalf("refused journal = %+v, %v", state, err)
			}
			if v := hostingQuantity(t, capture, runtimeevent.HostingObservedUsed); v.Available || v.Peak != 100 {
				t.Fatalf("refusal published a sample: %+v", v)
			}
			reading.Interfaces[0].Tx += 3
			obs, err := owner.Observe(t.Context())
			if err != nil || obs.UsedBytes != 110 {
				t.Fatalf("Observe = %+v, %v", obs, err)
			}
			for id, want := range map[runtimeevent.Instrument]uint64{
				runtimeevent.HostingObservedUsed:      110,
				runtimeevent.HostingObservedReserved:  0,
				runtimeevent.HostingObservedRemaining: 890,
			} {
				if v := hostingQuantity(t, capture, id); !v.Available || v.Current != want {
					t.Errorf("recovery = %+v, want %d", v, want)
				}
			}
		})
	}
}
