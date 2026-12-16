//go:build linux

package receive_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
)

// These are genuine Route/Stock exchanges, not qualified Service operations.
// Signed permission and receiving owners are fixtures; no worker/Startup is
// supplied by the cleanup observer.
func TestRegistrationStockRetainsIssuerControlForNextForwardBothCarriers(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			x := newRouteIssuerFixture(t, carrier, nil, nil, nil, nil, true)
			f := x.network
			holder := routePermissionStock(t, f, admission.AllocationPublisher, [3]uint32{12, 12, 2})
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			root := t.TempDir()
			plan := funding.Declaration{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"),
				HostingRoot: processfixture.ProcessBudget(t), Domain: 1, Deadline: time.Now().Add(25 * time.Second).UTC().Truncate(time.Second),
				Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: admission.ControlClass.ByteLimit(), Rx: admission.ControlClass.ByteLimit()}}
			selected, err := selection.Open(t.Context(), selection.Config{EntryRoot: plan.EntryRoot, InteriorRoot: plan.InteriorRoot, Domain: 1, Current: f.current})
			if err != nil {
				t.Fatal(err)
			}
			defer selected.Close()
			budget, err := hosting.Open(plan.HostingRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer budget.Close()
			source, leg, flow, err := funding.OpenSource(ctx, plan.Plan(), selected, budget, fundingAuthority(f.authority), holder, 3, true, func(err error) {
				if err != nil {
					t.Error(err)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := source.Close(); err != nil {
					t.Error("original Source join", err)
				}
				if cleanup, joined := source.CleanupResult(); !joined || cleanup != nil {
					t.Error("original Source lacks joined cleanup", joined, cleanup)
				}
			}()
			// Two actual admitted exchanges leave one original issuer Control,
			// matching the stock entering a later Publication refresh.
			for range 2 {
				if err := source.Issue(ctx, plan.Deadline, funding.IssuerPreparation(ctx, fundingAuthority(f.authority), holder, leg, uint8(admission.ForwardClass), nil, nil, nil)); err != nil {
					t.Fatal(err)
				}
			}
			preparation, err := holder.Prepare(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer preparation.Close()
			controls, err := fundingChallenges(t, f, uint8(admission.ControlClass), [][32]byte{f.profile.IssuerNodeID, f.profile.IssuerNodeID})
			if err != nil {
				t.Fatal(err)
			}
			if missing, err := preparation.Missing(controls); err != nil || len(missing) != 1 {
				t.Fatal("control did not establish one retained issuer token", len(missing), err)
			}
			before := x.ordinaryIssues.Load()
			beforeRights := holder.Status().Remaining
			// Signed recipient stock isolates issuance, not an accepted physical
			// Registration or JOIN. Those remain genuine Service scenarios.
			if err := preparation.Close(); err != nil {
				t.Fatal(err)
			}
			present := func(id [32]byte, purpose ardp.Purpose) {
				view, err := f.current()
				if err != nil {
					t.Fatal(err)
				}
				member, err := view.Member(id, view.ObservedAt())
				if err != nil {
					t.Fatal(err)
				}
				hello := ardp.Hello{NetworkID: f.profile.NetworkID, StateGeneration: f.profile.StateGeneration,
					StateDigest: f.profile.StateDigest, ProfileDigest: f.profile.Digest, RecipientNodeID: id,
					RecipientDutyGeneration: member.DutyGeneration, ChannelNonce: [32]byte{1},
					Deadline: plan.Deadline, Purpose: purpose}
				if raw, err := flow.Present(ctx, hello, nil); err != nil || len(raw) == 0 {
					t.Fatal("genuine funded presentation", err)
				}
			}
			present(leg.Entry.NodeID, ardp.PurposeIntroduction)
			preparation, err = holder.Prepare(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if missing, err := preparation.Missing(controls); err != nil || len(missing) != 0 {
				t.Fatal("Registration failed to retain issuer Control for next Forward", len(missing), err)
			}
			if err := preparation.Close(); err != nil {
				t.Fatal(err)
			}
			present([32]byte{77}, ardp.PurposeDataJoin)
			if x.ordinaryIssues.Load() != before+3 || x.bootstrapIssues.Load() != 2 || holder.Status().BootstrapRemaining != 0 {
				t.Fatal("Registration and next Forward required another Control refill or reset bootstrap", x.ordinaryIssues.Load(), before, holder.Status())
			}
			if holder.Status().Remaining != [3]uint32{beforeRights[0] - 3, beforeRights[1] - 1, beforeRights[2] - 1} {
				t.Fatal("combined preparation lost its exact irreversible permission debit", beforeRights, holder.Status())
			}
		})
	}
}

type issuanceReceipt struct {
	request  []byte
	deadline time.Time
}

func TestReaderRoutePreparationFundsNextSourceWithoutBootstrapReset(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			var observeForward, dropForward, dropControl atomic.Bool
			forwardIssuance := make(chan issuanceReceipt, 4)
			x := newRouteIssuerFixture(t, carrier, func(ctx context.Context, bootstrap bool, request, _ []byte) error {
				if !bootstrap && observeForward.Load() {
					batch, err := admission.DecodeClosedTokenBatch(request)
					if err != nil {
						return err
					}
					if batch.Class == uint8(admission.ForwardClass) {
						deadline, _ := ctx.Deadline()
						forwardIssuance <- issuanceReceipt{bytes.Clone(request), deadline}
						if dropForward.CompareAndSwap(true, false) {
							return io.ErrUnexpectedEOF
						}
					}
					if batch.Class == uint8(admission.ControlClass) && dropControl.CompareAndSwap(true, false) {
						return io.ErrUnexpectedEOF
					}
				}
				return nil
			}, nil, nil, nil, true)
			f := x.network
			holder := routePermissionStock(t, f, admission.AllocationUser, [3]uint32{16, 12, 0})
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			root := t.TempDir()
			plan := funding.Declaration{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"),
				HostingRoot: processfixture.ProcessBudgetWithCapacity(t, 256), Domain: 1, Deadline: f.profile.NotAfter,
				Work: hosting.Traffic{Tx: admission.ForwardClass.ByteLimit(), Rx: admission.ForwardClass.ByteLimit()}, Termination: hosting.Traffic{Tx: admission.ControlClass.ByteLimit(), Rx: admission.ControlClass.ByteLimit()}}
			installation, err := selection.OpenInstallation(selection.InstallationConfig{EntryRoot: plan.EntryRoot, Current: f.current})
			if err != nil {
				t.Fatal(err)
			}
			defer installation.Close()
			selected, err := installation.Borrow(selection.RoleConfig{InteriorRoot: plan.InteriorRoot, Domain: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer selected.Close()
			budget, err := hosting.Open(plan.HostingRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer budget.Close()
			var physicalFailure error
			retain := func(err error) { physicalFailure = errors.Join(physicalFailure, err) }
			opening, err := funding.OpenReaderSource(ctx, ctx, plan.Plan(), selected, budget, fundingAuthority(f.authority), holder, retain)
			if err != nil {
				t.Fatal(err)
			}
			defer opening.Physical.Close()
			operationEnd, _ := ctx.Deadline()
			workUntil := operationEnd.UTC().Truncate(time.Second)
			if !workUntil.Before(opening.Leg.NotAfter) || opening.WorkUntil != workUntil {
				t.Fatal("earlier Operation deadline did not bound the Reader Source")
			}
			scope, err := prefix.NewSourceScope(ctx, opening.Physical, opening.PrepareSource)
			if err != nil {
				t.Fatal(err)
			}
			defer scope.Close()
			handle, err := scope.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			view, err := f.current()
			if err != nil {
				t.Fatal(err)
			}
			other, err := view.RetainDuty([32]byte{77}, view.ObservedAt())
			if err != nil {
				t.Fatal(err)
			}
			lookup := ardp.Hello{NetworkID: f.profile.NetworkID, StateGeneration: f.profile.StateGeneration, StateDigest: f.profile.StateDigest,
				ProfileDigest: f.profile.Digest, RecipientNodeID: other.NodeID, RecipientDutyGeneration: other.RecordGeneration,
				ChannelNonce: [32]byte{1}, Deadline: workUntil, Purpose: ardp.PurposeReachability}
			raw, err := opening.Flow.Present(ctx, lookup, nil)
			clear(raw)
			if err != nil {
				t.Fatal("cold lookup presentation:", err)
			}
			if err := opening.Flow.PrepareRoute(ctx, handle, opening.Leg.Interior, other); err != nil {
				t.Fatal(err)
			}
			handle.Close()
			pair, err := fundingChallenges(t, f, uint8(admission.ForwardClass), [][32]byte{opening.Leg.Entry.NodeID, opening.Leg.Interior.NodeID})
			if err != nil {
				t.Fatal(err)
			}
			assertPair := func() {
				t.Helper()
				preparation, err := holder.Prepare(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer preparation.Close()
				twice := append(append([]token.ClosedTokenContext(nil), pair...), pair...)
				if missing, err := preparation.Missing(twice); err != nil || !slices.Equal(missing, pair) {
					t.Fatalf("wanted one unpresented Forward per original parent, deficit %d of %d: %v", len(missing), len(twice), err)
				}
			}
			assertPair()
			issuer := f.profile.IssuerNodeID
			controls, err := fundingChallenges(t, f, uint8(admission.ControlClass), [][32]byte{issuer, issuer, issuer})
			if err != nil {
				t.Fatal(err)
			}
			assertControlDeficit := func(want int) {
				t.Helper()
				preparation, err := holder.Prepare(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer preparation.Close()
				if missing, err := preparation.Missing(controls); err != nil || len(missing) != want {
					t.Fatalf("issuer Control deficit = %d, want %d: %v", len(missing), want, err)
				}
			}
			assertControlDeficit(1)
			// Add one genuine issuer Control before the measured sequence.
			if err := opening.Physical.Issue(ctx, workUntil, funding.IssuerPreparation(ctx, fundingAuthority(f.authority),
				holder, opening.Leg, uint8(admission.ControlClass), [][32]byte{issuer, issuer}, nil, nil)); err != nil {
				t.Fatal(err)
			}
			assertControlDeficit(0)
			beforeRefill := holder.Status()
			issuerAdmissions := x.issuerAdmissions.Load()
			observeForward.Store(true)
			dropForward.Store(true)
			if err := opening.Physical.Replenish(ctx); err == nil {
				t.Fatal("first parent refill unexpectedly completed")
			}
			pending := holder.Status()
			if ctx.Err() != nil || !pending.Pending || pending.Busy ||
				pending.Remaining[1] != beforeRefill.Remaining[1]-1 || x.issuerAdmissions.Load() != issuerAdmissions+1 {
				t.Fatalf("failed exchange did not retain one admitted Forward request: %+v", pending)
			}
			assertControlDeficit(1)

			// The exact Forward retry spends the second Control. If the next
			// parent can spend the last one on its top-up, lose that response.
			dropControl.Store(true)
			refillErr := opening.Physical.Replenish(ctx)
			reserved := holder.Status()
			if len(forwardIssuance) != 2 {
				t.Fatalf("want failed Forward request and its retry, got %d", len(forwardIssuance))
			}
			first, retry := <-forwardIssuance, <-forwardIssuance
			if !bytes.Equal(first.request, retry.request) || first.deadline.IsZero() || !first.deadline.Equal(retry.deadline) {
				t.Fatal("Reader did not retry the exact Forward request under its original deadline")
			}
			if !reserved.Pending || reserved.Busy || reserved.Remaining[0] != pending.Remaining[0]-3 ||
				reserved.Remaining[1] != pending.Remaining[1] {
				t.Fatal("retry or top-up changed the wrong allocation debit", pending, reserved)
			}
			// The live owner can reenter, but its retained top-up cannot bypass
			// the presentation floor or reserve another allocation.
			retryErr := opening.Physical.Replenish(ctx)
			if !errors.Is(refillErr, stock.ErrRetainedIssuerControl) || !errors.Is(retryErr, stock.ErrRetainedIssuerControl) ||
				x.issuerAdmissions.Load() != issuerAdmissions+2 || !dropControl.Load() || holder.Status() != reserved {
				t.Error("refill top-up or its retry spent the successor Control", refillErr, retryErr, holder.Status())
			}
			observeForward.Store(false)
			assertControlDeficit(2)
			assertPair()
			closeErr := scope.Close()
			cleanup, joined := scope.CleanupResult()
			if cleanup != nil || !joined {
				t.Fatal("original refused scope did not join:", errors.Join(closeErr, cleanup))
			}
			opening.RetireIssuance()
			before := holder.Status()
			if before.Pending || before.Busy || before.Remaining != reserved.Remaining || before.BootstrapRemaining != reserved.BootstrapRemaining {
				t.Fatal("joined Source must erase only its own incomplete batch and retain the debit", before, reserved)
			}
			if before.BootstrapRemaining != 0 {
				t.Fatal("original bootstrap was not consumed")
			}
			// A distinct caller opens from retained genuine unpresented Stock.
			nextCaller, stop := context.WithCancel(ctx)
			defer stop()
			next, err := funding.OpenReaderSource(nextCaller, nextCaller, plan.Plan(), selected, budget, fundingAuthority(f.authority), holder, retain)
			if err != nil {
				t.Fatal("next Source attempted exhausted cold bootstrap", err)
			}
			defer next.Physical.Close()
			if next.WorkUntil != workUntil || !sameRetainedReaderPair(next.Leg, opening.Leg) {
				t.Fatal("funded Reader changed its bounds or retained pair")
			}
			if physicalFailure != nil {
				t.Fatal("original physical cleanup failed", physicalFailure)
			}
			if x.bootstrapIssues.Load() != 2 || holder.Status().BootstrapRemaining != 0 || holder.Status().Remaining != before.Remaining {
				t.Fatal("next admitted Source reset bootstrap or allocated more quota", holder.Status())
			}
			lookup.ChannelNonce = [32]byte{2}
			admittedBeforeLookup := x.issuerAdmissions.Load()
			raw, err = next.Flow.Present(nextCaller, lookup, nil)
			clear(raw)
			if err != nil || len(raw) == 0 {
				t.Fatal("next lookup presentation after retiring the original batch:", err)
			}
			if after := holder.Status(); x.issuerAdmissions.Load() != admittedBeforeLookup ||
				after.Remaining != before.Remaining || after.BootstrapRemaining != 0 {
				t.Fatal("prepaid resolution lookup charged the allocation again", before, after)
			}

			// Only one resolution Control was retained. A subsequent lookup
			// must still fund its missing right through the retained issuer.
			lookup.ChannelNonce = [32]byte{3}
			raw, err = next.Flow.Present(nextCaller, lookup, nil)
			clear(raw)
			if err != nil || len(raw) == 0 {
				t.Fatal("subsequent lookup through the retained issuer Control:", err)
			}
			if after := holder.Status(); x.issuerAdmissions.Load() != admittedBeforeLookup+1 ||
				after.Remaining[0] != before.Remaining[0]-2 || after.Remaining[1] != before.Remaining[1] ||
				after.BootstrapRemaining != 0 {
				t.Fatal("successor lookup did not issue through the retained Control exactly once", before, after)
			}
			if err := next.Physical.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type competingRequest struct {
	context.Context
	first context.Context
}

func (c competingRequest) OriginalRequest() context.Context { return c.first }

func TestPublisherJoinedFailedIssuanceDoesNotBlockNextPreparation(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			var drop, observe atomic.Bool
			forwardIssuance := make(chan issuanceReceipt, 4)
			x := newRouteIssuerFixture(t, carrier, func(ctx context.Context, bootstrap bool, request, _ []byte) error {
				if !bootstrap && observe.Load() {
					batch, err := admission.DecodeClosedTokenBatch(request)
					if err != nil {
						return err
					}
					if batch.Class == uint8(admission.ForwardClass) {
						deadline, _ := ctx.Deadline()
						forwardIssuance <- issuanceReceipt{bytes.Clone(request), deadline}
						if drop.CompareAndSwap(true, false) {
							return io.ErrUnexpectedEOF
						}
					}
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
			selected, err := selection.Open(t.Context(), selection.Config{EntryRoot: plan.EntryRoot, InteriorRoot: plan.InteriorRoot, Domain: 1, Current: f.current})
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
			firstEnd := time.Now().Add(17 * time.Second).UTC().Truncate(time.Second)
			first, retireFirst := context.WithDeadline(ctx, firstEnd)
			defer retireFirst()
			before := holder.Status()
			observe.Store(true)
			drop.Store(true)
			if err := flow.PrepareJoin(first, handle, other, leg, prefix.ParentRefill{}); err == nil {
				t.Fatal("first issuer unexpectedly delivered its signed result")
			}
			refused := holder.Status()
			if !refused.Pending || refused.Busy || first.Err() != nil || refused.Remaining[1] != before.Remaining[1]-1 {
				t.Fatal("first live caller did not retain its physically joined request", refused, first.Err())
			}
			competing, cancelCompeting := context.WithDeadline(ctx, firstEnd)
			defer cancelCompeting()
			if err := flow.PrepareJoin(competing, handle, other, leg, prefix.ParentRefill{}); err == nil || holder.Status() != refused {
				t.Fatal("identical intent displaced the live caller's exact retry", err)
			}
			if err := flow.PrepareJoin(competingRequest{competing, first}, handle, other, leg, prefix.ParentRefill{}); err == nil || holder.Status() != refused {
				t.Fatal("unrelated method displaced live retry", err)
			}
			cancelCompeting()
			if err := flow.PrepareJoin(first, handle, other, leg, prefix.ParentRefill{}); err != nil {
				t.Fatal("live Publisher issuer retry:", err)
			}
			if after := holder.Status(); after.Pending || after.Remaining[1] != refused.Remaining[1] {
				t.Fatal("exact Publisher retry changed its Forward debit", refused, after)
			}

			drop.Store(true)
			if err := flow.PrepareJoin(first, handle, leg.Entry, leg, prefix.ParentRefill{}); err == nil {
				t.Fatal("another issuer response unexpectedly delivered")
			}
			retained := holder.Status()
			if !retained.Pending || retained.Busy || retained.Remaining[1] != refused.Remaining[1]-1 {
				t.Fatal("retired request did not leave its original debit", retained)
			}
			retireFirst()
			secondEnd := firstEnd.Add(3 * time.Second)
			second, retireSecond := context.WithDeadline(ctx, secondEnd)
			defer retireSecond()
			if err := flow.PrepareJoin(second, handle, leg.Entry, leg, prefix.ParentRefill{}); err != nil {
				t.Fatal("the next Publisher request could not issue on the retained Source:", err)
			}
			if after := holder.Status(); after.Pending || after.Remaining[1] != retained.Remaining[1]-1 || after.BootstrapRemaining != refused.BootstrapRemaining {
				t.Fatal("new issue did not preserve both debits and Bootstrap allowance", retained, after)
			}
			if len(forwardIssuance) != 4 {
				t.Fatalf("expected four Forward exchanges, got %d", len(forwardIssuance))
			}
			original, retry := <-forwardIssuance, <-forwardIssuance
			retired, replacement := <-forwardIssuance, <-forwardIssuance
			if !bytes.Equal(original.request, retry.request) || !original.deadline.Equal(firstEnd) ||
				!retry.deadline.Equal(firstEnd) || !retired.deadline.Equal(firstEnd) ||
				!replacement.deadline.Equal(secondEnd) || bytes.Equal(retired.request, replacement.request) {
				t.Fatal("Publisher retry or replacement changed its request ownership or deadline")
			}
		})
	}
}

func TestFundedSourceBootstrapAndAdmittedIssuanceBothCarriers(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			x := newRouteIssuerFixture(t, carrier, nil, nil, nil, nil, true)
			f := x.network
			holder := routePermissionStock(t, f, admission.AllocationUser, [3]uint32{9, 10, 0})
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			root := t.TempDir()
			plan := funding.Declaration{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"),
				HostingRoot: processfixture.ProcessBudget(t), Domain: 1, Deadline: time.Now().Add(25 * time.Second).UTC().Truncate(time.Second),
				Work:        hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20},
				Termination: hosting.Traffic{Tx: admission.ControlClass.ByteLimit(), Rx: admission.ControlClass.ByteLimit()}}
			installation, err := selection.OpenInstallation(selection.InstallationConfig{EntryRoot: plan.EntryRoot, Current: f.current})
			if err != nil {
				t.Fatal(err)
			}
			defer installation.Close()
			selected, err := installation.Borrow(selection.RoleConfig{InteriorRoot: plan.InteriorRoot, Domain: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer selected.Close()
			budget, err := hosting.Open(plan.HostingRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer budget.Close()
			var bootstrapCleanup error
			source, leg, flow, err := funding.OpenSource(ctx, plan.Plan(), selected, budget, fundingAuthority(f.authority), holder, 3, true,
				func(err error) { bootstrapCleanup = errors.Join(bootstrapCleanup, err) })
			if err != nil {
				t.Fatal("cold genuine Source", err)
			}
			defer source.Close()
			storeChallenge, err := fundingChallenges(t, f, uint8(admission.ControlClass), [][32]byte{{77}})
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := holder.Prepare(ctx)
			if err != nil {
				t.Fatal(err)
			}
			missingStore, missingErr := prepared.Missing(storeChallenge)
			if err := errors.Join(missingErr, prepared.Close()); err != nil || len(missingStore) != 0 {
				t.Fatal("second bootstrap batch did not bind genuine Store Control", missingStore, err)
			}

			if bootstrapCleanup != nil || x.bootstrapIssues.Load() != 2 || holder.Status().BootstrapRemaining != 0 || x.admissions.Load() == 0 {
				t.Fatal("cold Source did not join exactly two bootstrap batches before real admission", bootstrapCleanup, x.bootstrapIssues.Load(), holder.Status())
			}
			// Two later openings share selected recipients but each needs its own
			// Forward presentations. One batch must preserve that multiplicity
			// without opening either leg or refilling issuer Control.
			config, err := funding.PreparePrefix(ctx, plan.Plan(), selected, budget, fundingAuthority(f.authority), holder)
			if err != nil {
				t.Fatal(err)
			}
			second, err := funding.PreparePrefix(ctx, plan.Plan(), selected, budget, fundingAuthority(f.authority), holder)
			if err != nil {
				t.Fatal(err)
			}
			second.Present = flow.OpeningPresentation(second.Leg)
			config.Present = flow.OpeningPresentation(config.Leg)
			if err := flow.PrepareInitialOpening(ctx, config.Leg, second.Leg); err != nil {
				t.Fatal("prepare Forward before physical opening", err)
			}
			if x.ordinaryIssues.Load() != 1 {
				t.Fatal("opening began without completed Forward issuance", x.ordinaryIssues.Load())
			}
			// A separate preparation may hold the issuance gate. Already funded
			// real openings must consume their own tokens without waiting for it.
			func() {
				preparation, err := holder.Prepare(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer preparation.Close()
				for _, prepared := range []prefix.Config{config, second} {
					next, err := prefix.Open(ctx, prepared)
					if err != nil {
						t.Fatal("genuine prepared opening", errors.Join(err, prepared.Release()))
					}
					if err := next.Close(); err != nil {
						t.Fatal("original prepared opening join", err)
					}
					if cleanup, joined := next.CleanupResult(); !joined || cleanup != nil {
						t.Fatal("prepared opening lacks physical receipt", joined, cleanup)
					}
				}
			}()
			if x.ordinaryIssues.Load() != 1 || x.bootstrapIssues.Load() != 2 || holder.Status().Remaining != [3]uint32{5, 4, 0} {
				t.Fatal("two prepared openings repeated issuance or changed finite allowance", x.ordinaryIssues.Load(), holder.Status())
			}
			// Replenish the consumed rights through a separate genuine exchange.
			if err := source.Issue(ctx, plan.Deadline, funding.IssuerPreparation(ctx, fundingAuthority(f.authority), holder, leg, uint8(admission.ForwardClass), nil, nil, nil)); err != nil {
				t.Fatal("actual admitted issuer exchange", err)
			}
			if x.ordinaryIssues.Load() != 2 || x.bootstrapIssues.Load() != 2 || holder.Status().Remaining[1] != 2 {
				t.Fatal("admitted work renewed bootstrap or lost irreversible quota", x.ordinaryIssues.Load(), x.bootstrapIssues.Load(), holder.Status())
			}
			// Exercise Stock preparation through an actual acquired Source. This
			// isolates issuance: these fixture duties do not claim Service roles.
			scope, err := prefix.NewSourceScope(ctx, source, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer scope.Close()
			handle, err := scope.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer handle.Close()
			// Entry has one token, but it appears both as this fixture's requested
			// recipient and as the next Source recipient. Fund the genuine deficit
			// without presenting that next opening or renewing bootstrap.
			if err := flow.PrepareRoute(ctx, handle, leg.Interior, leg.Entry); err != nil {
				t.Fatal("prepare existing Forward", err)
			}
			if x.ordinaryIssues.Load() != 4 || holder.Status().Remaining != [3]uint32{2, 1, 0} {
				t.Fatal("prepared current recipient and next Source changed exact finite debit", x.ordinaryIssues.Load(), holder.Status())
			}
			before := holder.Status()
			if err := flow.PrepareRoute(ctx, handle, leg.Interior, leg.Entry); err != nil {
				t.Fatal("reuse unpresented prepared Stock", err)
			}
			if x.ordinaryIssues.Load() != 4 || holder.Status().Remaining != before.Remaining {
				t.Fatal("preparation spent recipient Stock or repeated issuance", holder.Status())
			}
			canceled, stop := context.WithCancel(ctx)
			stop()
			if err := flow.PrepareRoute(canceled, handle, leg.Interior, leg.Entry); !errors.Is(err, context.Canceled) {
				t.Fatal("canceled preparation accepted", err)
			}
			if x.ordinaryIssues.Load() != 4 || holder.Status().Remaining != before.Remaining || holder.Status().BootstrapRemaining != 0 {
				t.Fatal("canceled preparation changed finite allowance", holder.Status())
			}
			if err := flow.PrepareJoin(canceled, handle, leg.Entry, leg, prefix.ParentRefill{Entry: true, Interior: true}); !errors.Is(err, context.Canceled) {
				t.Fatal("canceled JOIN Stock preparation accepted", err)
			}
			// A recipient outside the opened leg has no Forward yet. Funding
			// must obtain the missing issuer Control and Forward, once each.
			view, err := f.current()
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range [][32]byte{{12}, {13}, {14}, {15}} {
				if id == leg.Entry.NodeID || id == leg.Interior.NodeID {
					continue
				}
				duty, err := view.RetainDuty(id, view.ObservedAt())
				if err != nil {
					t.Fatal(err)
				}
				if err := flow.PrepareJoin(ctx, handle, duty, leg, prefix.ParentRefill{}); err != nil {
					t.Fatal("prepare missing Forward", err)
				}
				if x.ordinaryIssues.Load() != 6 || holder.Status().Remaining != [3]uint32{0, 0, 0} || x.bootstrapIssues.Load() != 2 {
					t.Fatal("missing Forward changed finite issuance", x.ordinaryIssues.Load(), holder.Status())
				}
				break
			}
			handle.Close()
			if err := scope.Close(); err != nil {
				t.Fatal(err)
			}
			if err := source.Close(); err != nil {
				t.Fatal("original funded Source join", err)
			}
			cleanup, joined := source.CleanupResult()
			if !joined || cleanup != nil {
				t.Fatal("Source retirement lacks original physical receipt", joined, cleanup)
			}
		})
	}
}

// The real Network loses clock authority after validating HELLO. Take must
// retain that failure, without falling through to the deliberately occupied
// preparation or trying to obtain replacement rights.
func TestFundedPresentationDoesNotPrepareAfterAuthorityFailure(t *testing.T) {
	x := newRouteIssuerFixture(t, transport.ClosedCarrierTCP, nil, nil, nil, nil, true)
	f := x.network
	holder := routePermissionStock(t, f, admission.AllocationUser, [3]uint32{8, 8, 0})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	root := t.TempDir()
	plan := funding.Declaration{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"),
		HostingRoot: processfixture.ProcessBudget(t), Domain: 1, Deadline: time.Now().Add(25 * time.Second).UTC().Truncate(time.Second),
		Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: admission.ControlClass.ByteLimit(), Rx: admission.ControlClass.ByteLimit()}}
	selected, err := selection.Open(t.Context(), selection.Config{EntryRoot: plan.EntryRoot, InteriorRoot: plan.InteriorRoot, Domain: 1, Current: f.current})
	if err != nil {
		t.Fatal(err)
	}
	defer selected.Close()
	budget, err := hosting.Open(plan.HostingRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer budget.Close()
	authority := f.authority
	var loseClock atomic.Bool
	authority.Presentation = func(presentation stock.Presentation) error {
		if err := f.authority.Presentation(presentation); err != nil {
			return err
		}
		if loseClock.Load() {
			f.clockUnavailable.Store(true)
		}
		return nil
	}
	defer f.clockUnavailable.Store(false)
	source, _, flow, err := funding.OpenSource(ctx, plan.Plan(), selected, budget, fundingAuthority(authority), holder, 3, true, func(err error) {
		if err != nil {
			t.Error(err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	preparation, err := holder.Prepare(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer preparation.Close()
	before := holder.Status()
	loseClock.Store(true)
	hello := ardp.Hello{NetworkID: f.profile.NetworkID, StateGeneration: f.profile.StateGeneration,
		StateDigest: f.profile.StateDigest, ProfileDigest: f.profile.Digest, RecipientNodeID: f.receiver.NodeID,
		RecipientDutyGeneration: f.receiver.DutyGeneration, ChannelNonce: [32]byte{1},
		Deadline: time.Now().Add(5 * time.Second).UTC().Truncate(time.Second), Purpose: ardp.PurposeDataJoin}
	raw, err := flow.Present(ctx, hello, nil)
	if !f.clockUnavailable.Load() || len(raw) != 0 || err == nil || err.Error() == "stock preparation unavailable" {
		t.Fatal("fresh Stock authority failure reached preparation or returned bytes", err)
	}
	after := holder.Status()
	if after.Pending || after.Remaining != before.Remaining || after.BootstrapRemaining != before.BootstrapRemaining {
		t.Fatal("authority failure changed the original finite allocation", before, after)
	}
}

// Inspect genuine holder inventory independently of funding's private challenge builder.
func fundingChallenges(t *testing.T, f *issuerReceivingNetwork, class uint8, receivers [][32]byte) ([]token.ClosedTokenContext, error) {
	t.Helper()
	view, err := f.current()
	if err != nil {
		return nil, err
	}
	var challenges []token.ClosedTokenContext
	for _, id := range receivers {
		member, err := view.Member(id, view.ObservedAt())
		if err != nil {
			return nil, err
		}
		challenges = append(challenges, token.ClosedTokenContext{NetworkID: f.profile.NetworkID,
			ProfileDigest: f.profile.Digest, IssuerNodeID: f.profile.IssuerNodeID, ReceiverNodeID: id,
			ReceiverDutyGeneration: member.DutyGeneration, Class: class, WindowStart: view.ObservedAt().UTC().Truncate(time.Hour)})
	}
	return challenges, nil
}

func TestColdSourceRetiresJoinedBootstrapBatchBothCarriers(t *testing.T) {
	for _, carrier := range receivingFixtureCarriers {
		for _, tc := range []struct {
			name      string
			intercept int32
			remaining [3]uint32
		}{
			{"first-forward", 1, [3]uint32{4, 2, 0}},
			{"second-control", 2, [3]uint32{2, 2, 0}},
		} {
			t.Run(string(carrier)+"/"+tc.name, func(t *testing.T) {
				var issued, interrupted atomic.Int32
				x := newRouteIssuerFixture(t, carrier, func(_ context.Context, bootstrap bool, _, payload []byte) error {
					if !bootstrap || issued.Add(1) != tc.intercept {
						return nil
					}
					decoded, err := admission.DecodeClosedTokenBatchResult(payload)
					if err != nil || decoded.Status != admission.ClosedTokenIssued {
						return errors.Join(errors.New("fixture did not reach genuine committed bootstrap output"), err)
					}
					for _, signature := range decoded.Signatures {
						clear(signature)
					}
					interrupted.Add(1)
					return errors.New("interrupt bootstrap after issuer commit")
				}, nil, nil, nil)
				f := x.network
				holder := routePermissionStock(t, f, admission.AllocationUser, [3]uint32{4, 4, 0})
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				root := t.TempDir()
				plan := funding.Plan{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"),
					HostingRoot: processfixture.ProcessBudget(t), Domain: 1, Deadline: time.Now().Add(25 * time.Second).UTC().Truncate(time.Second),
					Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
				selected, err := selection.Open(t.Context(), selection.Config{EntryRoot: plan.EntryRoot, InteriorRoot: plan.InteriorRoot, Domain: 1, Current: f.current})
				if err != nil {
					t.Fatal(err)
				}
				defer selected.Close()
				budget, err := plan.OpenBudget()
				if err != nil {
					t.Fatal(err)
				}
				defer budget.Close()
				readQuota := func() []byte {
					t.Helper()
					raw, err := os.ReadFile(filepath.Join(f.Plan.AdmissionRoot, "admission.journal"))
					if err != nil {
						t.Fatal(err)
					}
					return raw
				}
				before := readQuota()
				var cleanup error
				var joined int
				retain := func(err error) { joined++; cleanup = errors.Join(cleanup, err) }
				open := func() (func() error, error) {
					source, _, _, err := funding.OpenSource(ctx, plan, selected, budget, fundingAuthority(f.authority), holder, 2, false, retain)
					if source == nil {
						return nil, err
					}
					return source.Close, err
				}
				closeSource, err := open()
				if closeSource != nil {
					defer closeSource()
				}
				if err == nil || interrupted.Load() != 1 || issued.Load() != tc.intercept || cleanup != nil || joined != 1 {
					t.Fatal("expected interrupted output and joined original Bootstrap", err, interrupted.Load(), issued.Load(), cleanup, joined)
				}
				debited := readQuota()
				if len(debited) <= len(before) || !bytes.HasPrefix(debited, before) {
					t.Fatal("interrupted Bootstrap lost its committed Issuer debit")
				}
				stock := holder.Status()
				if stock.Pending || stock.Busy || stock.Remaining != tc.remaining || stock.BootstrapRemaining != uint8(2-tc.intercept) {
					t.Fatalf("after original Bootstrap joined, Stock = %+v", stock)
				}
				closeSource, err = open()
				if tc.intercept == 1 {
					if err == nil || !strings.Contains(err.Error(), "original cold Source bootstrap allowance unavailable") || closeSource != nil {
						t.Fatal("cold retry did not retain consumed Bootstrap allowance", err)
					}
				} else {
					if err != nil || closeSource == nil {
						t.Fatal("successful Forward stock did not open an admitted Source", err)
					}
					if err := closeSource(); err != nil {
						t.Fatal(err)
					}
				}
				if !bytes.Equal(debited, readQuota()) || holder.Status() != stock || x.bootstrapIssues.Load() != tc.intercept || x.ordinaryIssues.Load() != 0 {
					t.Fatal("later opening changed issuance rights or replayed the old batch", holder.Status())
				}
				if observation, err := budget.Observe(t.Context()); err != nil || observation.ReservedBytes != 0 {
					t.Fatal("joined opening retained caller Hosting", observation.ReservedBytes, err)
				}
			})
		}
	}
}

// Start at the Reader's Funding handoff with separate operation and setup
// contexts. Only the return of the shared signed State observation is held.
func TestSourceSetupCancellationFencesRetainedSelection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		held    int
		cancel  bool
		carrier transport.CarrierProfile
	}{
		{"before-entry", 1, true, transport.ClosedCarrierTCP},
		{"before-interior", 2, true, transport.ClosedCarrierTCP},
		{"live", 1, false, transport.ClosedCarrierTCP},
		{"live-quic", 1, false, transport.ClosedCarrierQUIC},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newRouteIssuerFixture(t, tc.carrier, nil, nil, nil, nil, true)
			f := x.network
			holder := routePermissionStock(t, f, admission.AllocationUser, [3]uint32{6, 4, 0})
			plan := funding.Plan{EntryRoot: t.TempDir(), InteriorRoot: t.TempDir(), HostingRoot: processfixture.ProcessBudget(t),
				Domain: 1, Deadline: time.Now().Add(25 * time.Second).UTC().Truncate(time.Second),
				Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
			for _, root := range []string{plan.EntryRoot, plan.InteriorRoot} {
				if err := os.Chmod(root, 0700); err != nil {
					t.Fatal(err)
				}
			}
			role := selection.RoleConfig{InteriorRoot: plan.InteriorRoot, Domain: 1}
			if err := selection.InitializeInstallation(selection.InstallationConfig{EntryRoot: plan.EntryRoot, Current: f.current}, role); err != nil {
				t.Fatal(err)
			}
			operation, end := context.WithTimeout(t.Context(), 30*time.Second)
			defer end()
			setup, cancel := context.WithCancel(operation)
			defer cancel()
			reached, resume := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(resume) })
			var active bool
			var calls int
			current := func() (network.RuntimeView, error) {
				view, err := f.current()
				if active {
					calls++
					if calls == tc.held {
						close(reached)
						<-resume
					}
				}
				return view, err
			}
			shared, err := funding.OpenParents(plan, funding.Observe(current, f.authority.Witness, f.authority.Presentation))
			if err != nil {
				t.Fatal(err)
			}
			defer shared.Close()
			owner, err := shared.Entry().Borrow(role)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			beforeEntry, beforeInterior := retainedFiles(t, plan.EntryRoot), retainedFiles(t, plan.InteriorRoot)
			beforeBudget, beforeStock := retainedFiles(t, plan.HostingRoot), holder.Status()
			// Reserve and release each replace the journal. Pin its inode so
			// even a fully refunded reservation is visible to this check.
			journal, err := os.Open(filepath.Join(plan.HostingRoot, "budget.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer journal.Close()
			originalJournal, err := journal.Stat()
			if err != nil {
				t.Fatal(err)
			}
			active = true
			finished := make(chan struct{})
			var source *prefix.Prefix
			var openErr error
			go func() {
				defer close(finished)
				var opening funding.ReaderSource
				opening, openErr = funding.OpenReaderSource(operation, setup, plan, owner, shared.Budget(), fundingAuthority(f.authority), holder, func(err error) {
					if err != nil {
						t.Error(err)
					}
				})
				source = opening.Physical
			}()
			defer func() {
				unblock()
				<-finished
				if source != nil {
					if err := source.Close(); err != nil {
						t.Error(err)
					}
				}
			}()
			select {
			case <-reached:
			case <-finished:
				t.Fatal("source returned before the held observation", openErr)
			case <-operation.Done():
				t.Fatal("shared observation not reached")
			}
			atEntry, atInterior := retainedFiles(t, plan.EntryRoot), retainedFiles(t, plan.InteriorRoot)
			if tc.held == 1 && !maps.Equal(atEntry, beforeEntry) {
				t.Fatal("first observation already changed Entry history")
			}
			if tc.held == 2 && atEntry["current"] == beforeEntry["current"] || !maps.Equal(atInterior, beforeInterior) {
				t.Fatal("wrong retained generation at barrier")
			}
			if tc.cancel {
				cancel()
			}
			unblock()
			<-finished
			entry, interior := retainedFiles(t, plan.EntryRoot), retainedFiles(t, plan.InteriorRoot)
			if !tc.cancel {
				if openErr != nil || source == nil || entry["current"] == beforeEntry["current"] || interior["current"] == beforeInterior["current"] || x.admissions.Load() == 0 {
					t.Fatal("live setup did not commit both selections and open the admitted Source", openErr)
				}
				return
			}
			if !errors.Is(openErr, context.Canceled) || operation.Err() != nil || source != nil || !maps.Equal(entry, atEntry) || !maps.Equal(interior, atInterior) {
				t.Fatalf("after canceled setup: Entry changed=%t Interior changed=%t Source=%v err=%v", !maps.Equal(entry, atEntry), !maps.Equal(interior, atInterior), source != nil, openErr)
			}
			currentJournal, err := os.Stat(journal.Name())
			if err != nil || !os.SameFile(originalJournal, currentJournal) || !maps.Equal(beforeBudget, retainedFiles(t, plan.HostingRoot)) {
				t.Fatal("canceled selection changed the Hosting journal", err)
			}
			if holder.Status() != beforeStock || x.admissions.Load() != 0 || x.bootstrapHolds.Load() != 0 || x.issuerAdmissionCalls.Load() != 0 {
				t.Fatal("canceled selection reached Stock or receiving admission")
			}
			if _, err := owner.SelectContext(t.Context()); err != nil {
				t.Fatal("independent selection lost its shared owner", err)
			}
		})
	}
}

func retainedFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	names, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string, len(names))
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(root, name.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[name.Name()] = string(raw)
	}
	return files
}

func TestSignedEntryRotationAfterRetainedReopen(t *testing.T) {
	f, end, advance := shortEntryState(t)
	root := t.TempDir()
	config := selection.Config{EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"), Domain: 1, Current: f.current}
	owner, err := selection.Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	leg, err := owner.SelectContext(t.Context())
	if err := errors.Join(err, owner.Close()); err != nil {
		t.Fatal(err)
	}
	if leg.NotAfter != end || !leg.InteriorMember.NotAfter().After(end) {
		t.Errorf("Leg did not end with the short signed Entry duty: %v, want %v", leg.NotAfter, end)
	}
	entry, interior := retainedFiles(t, config.EntryRoot), retainedFiles(t, config.InteriorRoot)
	// Replace both original Entry IDs in the signed successor. Its acceptance
	// changes current membership but grants no early redraw to this role.
	for i, node := range f.Spec.Nodes {
		if node.RoleDomain == 1 && node.Subrole == 1 {
			f.Spec.Nodes[i].NodeID[0] += 20
			f.Spec.Nodes[i].ValidUntil = f.Spec.NotAfter
		}
	}
	f.successor(t)
	owner, err = selection.Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err := owner.SelectContext(t.Context()); err == nil || !maps.Equal(entry, retainedFiles(t, config.EntryRoot)) || !maps.Equal(interior, retainedFiles(t, config.InteriorRoot)) {
		t.Fatal("loss of original duties allowed early reselection or changed history", err)
	}
	advance()
	next, err := owner.SelectContext(t.Context())
	if err != nil || next.Entry.NodeID == leg.Entry.NodeID || next.Profile == leg.Profile || !next.NotAfter.After(end) {
		t.Fatal("first selection after signed Entry expiry failed to use the successor", err)
	}
}

// Freshly observed Members carry the time of each observation. Compare the
// signed duties, records and persisted horizon across distinct selections.
func sameRetainedReaderPair(a, b selection.Leg) bool {
	return a.Entry == b.Entry && a.Interior == b.Interior && a.Profile == b.Profile && a.NotAfter.Equal(b.NotAfter) &&
		a.EntryMember.RecordDigest == b.EntryMember.RecordDigest && a.InteriorMember.RecordDigest == b.InteriorMember.RecordDigest
}

func reopenReaderSelection(t *testing.T, f *issuerReceivingNetwork, plan funding.Plan) (*selection.Owner, selection.Leg) {
	t.Helper()
	config := selection.Config{EntryRoot: plan.EntryRoot, InteriorRoot: plan.InteriorRoot, Domain: 1, Current: f.current}
	owner, err := selection.Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	leg, err := owner.SelectContext(t.Context())
	if err := errors.Join(err, owner.Close()); err != nil {
		t.Fatal(err)
	}
	if !leg.NotAfter.Equal(leg.InteriorMember.NotAfter()) || !leg.NotAfter.Before(plan.Deadline) || !time.Now().Before(leg.NotAfter) {
		t.Fatal("fixture needs a live retained Interior shorter than the Reader request")
	}
	owner, err = selection.Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := owner.Close(); err != nil {
			t.Error(err)
		}
	})
	return owner, leg
}

func TestReaderSourceRetainedInteriorBoundsFundingAndReopen(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			x := readerIssuerWithShortInterior(t, carrier)
			f := x.network
			holder := routePermissionStock(t, f, admission.AllocationUser, [3]uint32{12, 12, 0})
			authority := fundingAuthority(f.authority)
			root := t.TempDir()
			now := time.Now().UTC().Truncate(time.Second)
			requested := now.Add(admission.ForwardClass.Lifetime())
			if f.profile.NotAfter.Before(requested) {
				requested = f.profile.NotAfter
			}
			plan := funding.Plan{Domain: 1, EntryRoot: filepath.Join(root, "entry"), InteriorRoot: filepath.Join(root, "interior"),
				HostingRoot: filepath.Join(root, "budget"), Deadline: requested,
				Work: hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, Termination: hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
			selected, original := reopenReaderSelection(t, f, plan)
			end := original.NotAfter
			if err := hosting.Initialize(plan.HostingRoot, hosting.Policy{Provider: "Reader", Start: now, End: end.Add(5 * time.Second),
				Unit: "MiB", Quantity: 100, Directions: "tx+rx", Interfaces: []string{"lo"}, LowWatermarkBytes: 1000}); err != nil {
				t.Fatal(err)
			}
			budget, err := plan.OpenBudget()
			if err != nil {
				t.Fatal(err)
			}
			defer budget.Close()
			operation := t.Context()
			retain := func(err error) {
				if err != nil {
					t.Error(err)
				}
			}
			// The same domain-1 Source under Publisher ownership keeps its requested bound.
			if _, _, _, err := funding.OpenSource(operation, plan, selected, budget, authority, holder, 4, true, retain); !errors.Is(err, hosting.ErrCapacity) {
				t.Fatal("Publisher did not require coverage of its requested period", err)
			}

			// Pin the journal to detect even a fully released early reservation.
			journal, err := os.Open(filepath.Join(plan.HostingRoot, "budget.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer journal.Close()
			before, err := journal.Stat()
			if err != nil {
				t.Fatal(err)
			}
			stockBefore := holder.Status()
			short, cancelShort := context.WithTimeout(operation, 5*time.Second)
			defer cancelShort()
			if opening, err := funding.OpenReaderSource(short, short, plan, selected, budget, authority, holder, retain); err == nil || opening.Physical != nil {
				t.Fatal("Reader admitted work in its final five seconds", err)
			}
			after, err := os.Stat(journal.Name())
			if err != nil || !os.SameFile(before, after) || holder.Status() != stockBefore || x.bootstrapHolds.Load() != 0 || x.admissions.Load() != 0 {
				t.Fatal("refused Reader reached reservation or issuance", err)
			}

			setup, stopSetup := context.WithTimeout(operation, 20*time.Second)
			defer stopSetup()
			opening, err := funding.OpenReaderSource(operation, setup, plan, selected, budget, authority, holder, retain)
			if err != nil {
				t.Fatal("cold Reader opening", err)
			}
			stopSetup()
			defer opening.Physical.Close()
			if !sameRetainedReaderPair(opening.Leg, original) || opening.WorkUntil != end || opening.NoNewRecoveryAfter != end.Add(-5*time.Second) {
				t.Fatal("Reader changed its retained pair or Work Safety bounds")
			}
			if err := opening.Physical.CheckSourceCaller(operation, original.Profile.Network, original.Profile.Digest, end); err != nil {
				t.Fatal("successful Source lost its original lifetime", err)
			}
			if x.bootstrapIssues.Load() != 2 || x.admissions.Load() != 2 {
				t.Fatal("cold Reader did not admit both selected roles", x.bootstrapIssues.Load(), x.admissions.Load())
			}

			scope, err := prefix.NewSourceScope(operation, opening.Physical, opening.PrepareSource)
			if err != nil {
				t.Fatal(err)
			}
			defer scope.Close()
			handle, err := scope.Acquire(operation)
			if err != nil {
				t.Fatal(err)
			}
			err = opening.Flow.PrepareRoute(operation, handle, original.Interior, original.Entry)
			handle.Close()
			if err != nil {
				t.Fatal(err)
			}

			// SourceScope compares the complete Leg and exact deadline before it
			// opens a new physical generation with the Reader's real preparer.
			beforeReopen := holder.Status()
			admitted := x.admissions.Load()
			opening.Physical.Seal()
			next, err := scope.Acquire(operation)
			if err != nil {
				t.Fatal("funded reopen of the original pair", err)
			}
			next.Close()
			if x.admissions.Load() != admitted+2 || x.bootstrapIssues.Load() != 2 || holder.Status().Remaining != beforeReopen.Remaining {
				t.Fatal("funded reopen changed allocation or failed to open both roles")
			}
			if err := scope.Close(); err != nil {
				t.Fatal(err)
			}
			sample, err := budget.Sample(operation, time.Second)
			if err != nil || sample.Observation().ReservedBytes != 0 {
				t.Fatal("Reader retained a reservation after join", err)
			}
		})
	}
}
