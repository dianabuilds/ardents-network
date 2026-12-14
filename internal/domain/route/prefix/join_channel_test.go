package prefix

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

func TestJoinCloseParentReturnsWindowWithUnreadInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
		local, peer := net.Pipe()
		defer peer.Close()
		budget := framing.NewBudget(4 << 20)
		receive, err := budget.ReserveForwardingReceive()
		if err != nil {
			t.Fatal(err)
		}
		p := &Prefix{interior: framing.Prepare(ctx, local, end, 1<<20, nil, false, budget, framing.Handlers{})}
		defer p.interior.Close()
		if err := p.interior.UseForwardingReceive(receive); err != nil {
			t.Fatal(err)
		}
		p.interior.Start()
		frames := make(chan ardp.Frame, 8)
		go func() {
			for {
				frame, err := ardp.ReadFrame(peer)
				if err != nil {
					return
				}
				frames <- frame
			}
		}()

		duty := network.RetainedDuty{NodeID: [32]byte{1}, RecordGeneration: 1}
		openFundedJoin := func() (*JoinChannel, uint32) {
			t.Helper()
			lane, interruption, err := p.openRoleLane(ctx, ctx, duty, ardp.PurposeDataJoin, end)
			if err != nil {
				t.Fatal(err)
			}
			interruption.join()
			id := openedRecipient(t, frames, duty, ardp.PurposeDataJoin, end)
			synctest.Wait()
			select {
			case grant := <-frames:
				if grant.Kind != ardp.KindForwardingCredit || grant.Lane != id {
					t.Fatalf("expected forwarding window on lane %d, got %+v", id, grant)
				}
			default:
				t.Fatalf("JOIN lane %d opened with only the base window", id)
			}
			return &JoinChannel{parent: lane}, id
		}

		first, id := openFundedJoin()
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: id, Body: []byte("ab")}); err != nil {
			t.Fatal(err)
		}
		// Reading the first byte proves the whole frame arrived and leaves the second queued.
		var one [1]byte
		if n, err := first.parent.Read(one[:]); n != 1 || err != nil || one[0] != 'a' {
			t.Fatal("could not read the start of the lower frame", n, err, one)
		}
		if err := first.CloseParent(); err != nil {
			t.Fatal(err)
		}
		if closed := <-frames; closed.Kind != ardp.KindClose || closed.Lane != id {
			t.Fatalf("expected CLOSE on lane %d, got %+v", id, closed)
		}
		second, _ := openFundedJoin()
		if err := second.CloseParent(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestPrefixJoinSetupCleanupSeparatesActualLowerWorkRefusal(t *testing.T) {
	physical := newLifecycleConn(false)
	work := errors.New("original lower closing work refused")
	parent, lane, err := framing.PrepareJoined(t.Context(), physical, time.Now().Add(5*time.Second), 1<<20, func() error { return work }, framing.NewBudget(1<<20))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = parent.Close() })
	terminal := &JoinChannel{ctx: t.Context(), conn: transport.Retain(lane), parent: lane}
	if cleanup, joined := terminal.SetupCleanupResult(); cleanup != nil || joined {
		t.Fatal("unclosed setup supplied a physical cleanup receipt", cleanup, joined)
	}
	err = terminal.CloseSetup()
	if !errors.Is(err, work) {
		t.Fatal("original lower work failure lost", err)
	}
	if cleanup, joined := terminal.SetupCleanupResult(); !joined || cleanup != nil || len(physical.output) != 0 || parent.PhysicalFailure() != nil {
		t.Fatal("unemitted work refusal became physical failure", cleanup, joined, len(physical.output), parent.PhysicalFailure())
	}
	if repeated := terminal.CloseSetup(); repeated != err {
		t.Fatal("repeated setup retirement changed original result", err, repeated)
	}
}

// This failure-only physical setup supplies no authority, admission or JOIN
// RESULT. The real AfterFunc is stopped before cancellation; its callback must
// never run, and later physical cleanup must not wait for that absent callback.
func TestPrefixJoinStoppedSetupCallbackCannotBlockPhysicalRetirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		// Unblock a broken implementation only after the completion assertion,
		// so a failed test still joins its own goroutine before bubble exit.
		defer close(done)
		var callbacks, returns atomic.Int32
		cause := errors.New("original partial setup physical close failed")
		physical := newLifecycleConn(false)
		physical.closeFailure = cause
		terminal := &JoinChannel{ctx: ctx, conn: physical, interruption: prefixSetupInterruption{done: done},
			release: func() { returns.Add(1) }}
		terminal.interruption.stop = context.AfterFunc(ctx, func() { callbacks.Add(1) })
		terminal.JoinSetupInterruption()
		retired := make(chan error, 1)
		go func() { retired <- terminal.CloseSetup() }()
		synctest.Wait()
		select {
		case err := <-retired:
			if !errors.Is(err, cause) || returns.Load() != 1 || callbacks.Load() != 0 {
				t.Fatal("cleanup lost its physical result or changed callback ownership", err, returns.Load(), callbacks.Load())
			}
		default:
			t.Fatal("physical retirement waited for an already stopped callback")
		}
	})
}

func TestPrefixJoinRunningSetupCallbackJoinsBeforePhysicalReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started, gate, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var unblockOnce sync.Once
		unblock := func() { unblockOnce.Do(func() { close(gate) }) }
		defer unblock()
		var returns atomic.Int32
		cause := errors.New("physical setup retirement after callback failed")
		physical := newLifecycleConn(false)
		physical.closeFailure = cause
		terminal := &JoinChannel{ctx: ctx, conn: physical, interruption: prefixSetupInterruption{done: done},
			release: func() { returns.Add(1) }}
		terminal.interruption.stop = context.AfterFunc(ctx, func() { close(started); <-gate; close(done) })
		cancel()
		<-started
		retired := make(chan error, 1)
		go func() { retired <- terminal.CloseSetup() }()
		synctest.Wait()
		if returns.Load() != 0 {
			t.Fatal("setup returned capacity before its original callback joined")
		}
		if cleanup, joined := terminal.SetupCleanupResult(); cleanup != nil || joined {
			t.Fatal("held original callback supplied physical cleanup", cleanup, joined)
		}
		select {
		case err := <-retired:
			t.Fatal("physical cleanup completed before callback", err)
		case <-physical.closed:
			t.Fatal("physical cleanup started before callback joined")
		default:
		}
		unblock()
		if err := <-retired; !errors.Is(err, cause) || returns.Load() != 1 {
			t.Fatal("joined callback lost physical failure or return", err, returns.Load())
		}
		if cleanup, joined := terminal.SetupCleanupResult(); !joined || !errors.Is(cleanup, cause) {
			t.Fatal("joined setup lost original physical failure", cleanup, joined)
		}
		if !terminal.JoinSetupInterruption() {
			t.Fatal("repeated join forgot that the original callback ran")
		}
	})
}

// Only the authenticated peer's framing turn is modelled here. The Linux
// Permission test supplies real rights and the Hosting test measures bytes.
type entryHoldProbe struct{ returns int }

func (h *entryHoldProbe) ExtendJoint(context.Context, uint64) error {
	return errors.New("unexpected crossed traffic")
}
func (h *entryHoldProbe) ReleaseJoined() error         { h.returns++; return nil }
func (h *entryHoldProbe) ReturnThroughOriginal() error { h.returns++; return nil }

func TestEntryRefillRetainsPreviousUntilPhysicalReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		end := time.Now().Add(time.Minute)
		local, peer := net.Pipe()
		defer peer.Close()
		p := &Prefix{entry: framing.Prepare(ctx, local, end, 400, nil, false, framing.NewBudget(4<<20), framing.Handlers{}), entryHello: ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}}
		p.entry.Start()
		defer p.entry.Close()
		var current *entryHoldProbe
		acquired := 0
		p.config.HoldRefill = func(_ context.Context, n uint64) (RefillHold, error) {
			if n == 0 {
				return nil, errors.New("empty additional work")
			}
			current = &entryHoldProbe{}
			acquired++
			return current, nil
		}
		present := func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil }
		var previous *entryHoldProbe
		for i := range 64 {
			done := make(chan error, 1)
			go func() { done <- p.replenishEntry(ctx, ctx, present) }()
			request, err := ardp.ReadFrame(peer)
			if err != nil || request.Kind != ardp.KindAdmit {
				t.Fatal("missing refill", i, err)
			}
			synctest.Wait()
			if acquired != i+1 || previous != nil && previous.returns != 0 || current.returns != 0 {
				t.Fatal("release preceded receipt", i)
			}
			ack, err := ardp.AcceptFrame(0, framing.Window)
			if err != nil {
				t.Fatal(err)
			}
			if err := ardp.WriteFrame(peer, ack); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if previous != nil && previous.returns != 1 || current.returns != 0 || p.pendingRefill != nil || p.activeRefill != current {
				t.Fatal("unbounded Entry ownership", i)
			}
			previous = current
		}
	})
}

type refusedEntryHold struct {
	entryHoldProbe
	failure error
}

func (h *refusedEntryHold) ReleaseJoined() error { h.returns++; return h.failure }

func TestEntryRefusalReturnsOnlyUnusedAddition(t *testing.T) {
	for _, mode := range []string{"refused", "return-failed", "lost"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				end := time.Now().UTC().Add(time.Minute)
				local, peer := net.Pipe()
				defer peer.Close()
				p := &Prefix{entry: framing.Prepare(ctx, local, end, 1<<20, nil, false, framing.NewBudget(4<<20), framing.Handlers{}), entryHello: ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, entryBinding: [32]byte{1}}
				p.entry.Start()
				defer p.entry.Close()
				previous := &entryHoldProbe{}
				candidate := &refusedEntryHold{}
				if mode == "return-failed" {
					candidate.failure = errors.New("addition return failed")
				}
				p.activeRefill = previous
				p.config.HoldRefill = func(context.Context, uint64) (RefillHold, error) { return candidate, nil }
				caller, cancel := framing.NewTrafficRefill(ctx, end)
				defer cancel()
				done := make(chan error, 1)
				go func() {
					done <- p.replenishEntry(caller, caller, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
				}()
				request, e := ardp.ReadFrame(peer)
				if e != nil {
					t.Fatal(e)
				}
				synctest.Wait()
				if candidate.returns != 0 || previous.returns != 0 {
					t.Fatal("return before receipt")
				}
				if mode == "lost" {
					peer.Close()
				} else {
					refusal, e := ardp.RefuseForward(request, end)
					if e != nil {
						t.Fatal(e)
					}
					reply, e := refusal.Frame()
					if e != nil {
						t.Fatal(e)
					}
					if e := ardp.WriteFrame(peer, reply); e != nil {
						t.Fatal(e)
					}
				}
				err := <-done
				if err == nil || p.activeRefill != previous || previous.returns != 0 {
					t.Fatal("changed active reservation", err)
				}
				switch mode {
				case "refused":
					if !framing.ConfirmedForwardRefusal(caller, err) || p.pendingRefill != nil || candidate.returns != 1 {
						t.Fatal("unused addition not returned", err)
					}
				case "return-failed":
					if framing.ConfirmedForwardRefusal(caller, err) || !errors.Is(err, candidate.failure) || !errors.Is(err, framing.ErrForwardRefused) || p.pendingRefill != candidate || candidate.returns != 1 {
						t.Fatal("lost return failure", err)
					}
				case "lost":
					if framing.ConfirmedForwardRefusal(caller, err) || p.pendingRefill != candidate || candidate.returns != 0 {
						t.Fatal("ambiguous exchange discarded", err)
					}
				}
			})
		})
	}
}
