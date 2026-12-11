//go:build linux

package receive_test

import (
	"context"
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
)

func TestPublisherJoinedFailedIssuanceDoesNotBlockNextPreparation(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			var drop atomic.Bool
			x := newRouteIssuerFixture(t, carrier, func(_ context.Context, bootstrap bool, _, _ []byte) error {
				if !bootstrap && drop.CompareAndSwap(true, false) {
					return io.ErrUnexpectedEOF
				}
				return nil
			}, nil, nil, nil, true)
			f := x.network
			holder := routePermissionStock(t, f, admission.AllocationPublisher, [3]uint32{16, 16, 4})
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			root := t.TempDir()
			plan := funding.Declaration{
				EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"),
				HostingRoot: processfixture.ProcessBudget(t), Domain: 1,
				Deadline:    time.Now().Add(24 * time.Second).UTC().Truncate(time.Second),
				Work:        hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20},
				Termination: hosting.Traffic{Tx: admission.ControlClass.ByteLimit(), Rx: admission.ControlClass.ByteLimit()},
			}
			selected, err := selection.Open(selection.Config{EntryRoot: plan.EntryRoot, InteriorRoot: plan.InteriorRoot, Domain: 1, Current: f.current})
			if err != nil {
				t.Fatal(err)
			}
			defer selected.Close()
			budget, err := hosting.Open(plan.HostingRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer budget.Close()
			authority := fundingAuthority(f.authority)
			source, leg, flow, err := funding.OpenSource(ctx, plan.Plan(), selected, budget, authority, holder, 4, true, func(err error) {
				if err != nil {
					t.Error(err)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			scope, err := prefix.NewSourceScope(ctx, source, func(caller context.Context) (prefix.Config, error) {
				return funding.PrepareSelectedPrefix(caller, plan.Plan(), leg, budget, authority, holder)
			})
			if err != nil {
				t.Fatal(err)
			}
			defer scope.Close()
			handle, err := scope.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer handle.Close()
			view, err := f.current()
			if err != nil {
				t.Fatal(err)
			}
			other, err := view.RetainDuty([32]byte{77}, view.ObservedAt())
			if err != nil {
				t.Fatal(err)
			}
			first, retireFirst := context.WithCancel(ctx)
			defer retireFirst()
			drop.Store(true)
			if err := flow.PrepareJoin(first, handle, other, nil); err == nil {
				t.Fatal("first issuer unexpectedly delivered its signed result")
			}
			refused := holder.Status()
			if !refused.Pending || refused.Busy || first.Err() != nil {
				t.Fatal("first live caller did not retain its physically joined request", refused, first.Err())
			}
			if err := flow.PrepareJoin(ctx, handle, leg.Entry, nil); err == nil || holder.Status() != refused {
				t.Fatal("a different request displaced the live caller's exact retry", err)
			}
			retireFirst()
			second, retireSecond := context.WithCancel(ctx)
			defer retireSecond()
			err = flow.PrepareJoin(second, handle, leg.Entry, nil)
			if err != nil {
				t.Fatal("the next Publisher request could not issue on the retained Source:", err)
			}
			if after := holder.Status(); after.Pending || after.Remaining[1] != refused.Remaining[1]-1 || after.BootstrapRemaining != refused.BootstrapRemaining {
				t.Fatal("new issue did not preserve both debits and Bootstrap allowance", refused, after)
			}
		})
	}
}
