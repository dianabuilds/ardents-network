package channel

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// The TLS and lower ARDP lane are real; the held funding result isolates the
// scheduling decision and does not stand in for Admission or Hosting.
func TestFundedCreditUsesPaidNestedPathDuringRefill(t *testing.T) {
	t.Run("concurrent", func(t *testing.T) { checkPaidNestedPath(t, false) })
	t.Run("exact-window", func(t *testing.T) { checkPaidNestedPath(t, true) })
}

func checkPaidNestedPath(t *testing.T, exact bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		lower, _, secured, peer := nestedRetirementTLSPhysical(t, nil)
		top, lane, err := PrepareJoined(t.Context(), transport.Retain(secured), lower.end, 1<<20, nil, lower.s.queues)
		if err != nil {
			t.Fatal(err)
		}
		top.Start()
		defer top.Close()
		held := &heldPaidRefill{done: make(chan struct{})}
		defer close(held.done)
		// Exact equality at both levels must allow progress before ACK.
		const grant = ardp.HeaderSize + 4
		const room = uint64(Window) + paidControlReserve
		const nested = grant + transport.TLS13RecordOverhead + ardp.HeaderSize
		body := bytes.Repeat([]byte{3}, int(Window/2))
		sent := make(chan error, 1)
		go func() {
			for offset := 0; offset < len(body); offset += ardp.MaximumBodySize {
				end := min(offset+ardp.MaximumBodySize, len(body))
				if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body[offset:end]}); err != nil {
					sent <- err
					return
				}
			}
			sent <- nil
		}()
		if exact {
			if err := <-sent; err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			top.mu.Lock()
			top.limit = top.used + room + grant
			top.mu.Unlock()
			lower.s.mu.Lock()
			lower.s.limit = lower.s.used + room + uint64(ardp.ForwardingWindow) + nested
			lower.s.mu.Unlock()
		}
		got := make([]byte, len(body))
		for offset := 0; offset < len(got); {
			n, err := lane.ReadFunded(got[offset:], func() bool { return false }, func() (ReadFunding, error) { return held, nil })
			if err != nil {
				t.Fatal(n, err)
			}
			offset += n
		}
		if !bytes.Equal(body, got) {
			t.Fatal("consumed bytes changed")
		}
		if !exact {
			if err := <-sent; err != nil {
				t.Fatal(err)
			}
		}
		output := make(chan ardp.Frame, 1)
		go func() { f, _ := ardp.ReadFrame(peer); output <- f }()
		synctest.Wait()
		select {
		case f := <-output:
			if f.Kind != ardp.KindCredit || binary.BigEndian.Uint32(f.Body) != Window/2 {
				t.Fatal("wrong credit", f)
			}
		default:
			t.Fatal("earned credit waited for held refill despite available nested budgets")
		}
	})
}

func TestFundedCreditWaitsForExactLowerAllowance(t *testing.T) {
	checkLowerCredit(t, 0)
}

func TestFundedCreditWaitsForIncomingWindow(t *testing.T) {
	// Enough for the CREDIT itself, but neither observed balance can
	// carry even one returning full payload frame on the forwarding lane.
	t.Run("short-entry", func(t *testing.T) { checkLowerCredit(t, 4099) })
	t.Run("short-parent", func(t *testing.T) { checkLowerCredit(t, 6817) })
	const creditWire = 2*ardp.HeaderSize + 4 + transport.TLS13RecordOverhead
	const cost = uint64(Window) + uint64(ardp.ForwardingWindow) + paidControlReserve + creditWire
	t.Run("one-byte-short", func(t *testing.T) { checkLowerCredit(t, cost-1) })
}

func checkLowerCredit(t *testing.T, left uint64) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		lower, receiverLane, secured, peer := nestedRetirementTLSPhysical(t, nil)
		receiver := receiverLane.s
		top, lane, err := PrepareJoined(t.Context(), transport.Retain(secured), lower.end, 1<<20, nil, lower.s.queues)
		if err != nil {
			t.Fatal(err)
		}
		top.Start()
		defer top.Close()
		body := bytes.Repeat([]byte{3}, int(Window/2))
		sent := make(chan error, 1)
		go func() {
			for offset := 0; offset < len(body); offset += ardp.MaximumBodySize {
				end := min(offset+ardp.MaximumBodySize, len(body))
				if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body[offset:end]}); err != nil {
					sent <- err
					return
				}
			}
			sent <- nil
		}()
		if err := <-sent; err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		const admit = ardp.HeaderSize + 355
		const creditWire = 2*ardp.HeaderSize + 4 + transport.TLS13RecordOverhead
		lower.s.mu.Lock()
		lower.s.limit = lower.s.used + admit + creditWire - 1
		if left != 0 {
			lower.s.limit = lower.s.used + admit + left
		}
		lower.s.mu.Unlock()
		entered, allow := make(chan struct{}), make(chan struct{})
		receiver.mu.Lock()
		receiver.parentControl = func(ctx context.Context, _ ardp.Frame, witness, remaining uint64) error {
			close(entered)
			select {
			case <-allow:
				return receiver.AcceptParent(ctx, witness, 32<<20)
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		receiver.mu.Unlock()
		attempt := &heldPaidRefill{done: make(chan struct{})}
		go func() {
			attempt.err = probeParentExchange(lower.s, t.Context(), t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: lower.end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
			close(attempt.done)
		}()
		<-entered
		got := make([]byte, len(body))
		for offset := 0; offset < len(got); {
			n, err := lane.ReadFunded(got[offset:], func() bool { return false }, func() (ReadFunding, error) { return attempt, nil })
			if err != nil {
				t.Fatal(err)
			}
			offset += n
		}
		output := make(chan ardp.Frame, 1)
		go func() { f, _ := ardp.ReadFrame(peer); output <- f }()
		synctest.Wait()
		select {
		case f := <-output:
			t.Fatal("nested CREDIT emitted before sufficient allowance", f)
		default:
		}
		if !top.HasRemaining(uint64(ardp.HeaderSize + 4)) {
			t.Fatal("upper budget unexpectedly insufficient")
		}
		close(allow)
		synctest.Wait()
		select {
		case f := <-output:
			if f.Kind != ardp.KindCredit || binary.BigEndian.Uint32(f.Body) != Window/2 {
				t.Fatal("wrong resumed grant", f)
			}
		default:
			t.Fatal("parent ACK did not resume the earned CREDIT")
		}
		<-attempt.done
		if attempt.err != nil {
			t.Fatal(attempt.err)
		}
	})
}

func TestFundedCreditRefusesStaleAndJoinsOnCancellation(t *testing.T) {
	for _, mode := range []string{"stale", "cancel", "funding-fail"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				lower, _, secured, peer := nestedRetirementTLSPhysical(t, nil)
				var stale atomic.Bool
				staleErr := errors.New("original authority lost")
				top, lane, err := PrepareJoined(t.Context(), transport.Retain(secured), lower.end, 1<<20, func() error {
					if stale.Load() {
						return staleErr
					}
					return nil
				}, lower.s.queues)
				if err != nil {
					t.Fatal(err)
				}
				top.Start()
				defer top.Close()
				body := bytes.Repeat([]byte{3}, int(Window/2))
				sent := make(chan error, 1)
				go func() {
					for offset := 0; offset < len(body); offset += ardp.MaximumBodySize {
						end := min(offset+ardp.MaximumBodySize, len(body))
						if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body[offset:end]}); err != nil {
							sent <- err
							return
						}
					}
					sent <- nil
				}()
				if err := <-sent; err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				lower.s.mu.Lock()
				lower.s.limit = lower.s.used
				lower.s.mu.Unlock()
				attempt := &heldPaidRefill{done: make(chan struct{})}
				releaseAttempt := sync.OnceFunc(func() { close(attempt.done) })
				defer releaseAttempt()
				entered := make(chan struct{})
				var once sync.Once
				fund := func() (ReadFunding, error) { once.Do(func() { close(entered) }); return attempt, nil }
				got := make([]byte, len(body))
				for offset := 0; offset < len(got); {
					n, err := lane.ReadFunded(got[offset:], func() bool { return false }, fund)
					if err != nil {
						t.Fatal(err)
					}
					offset += n
				}
				<-entered
				output := make(chan ardp.Frame, 1)
				go func() { f, _ := ardp.ReadFrame(peer); output <- f }()
				if mode == "cancel" {
					lane.Seal()
				} else {
					if mode == "stale" {
						stale.Store(true)
					} else {
						attempt.err = staleErr
						releaseAttempt()
					}
					lower.s.mu.Lock()
					lower.s.limit += 1 << 20
					lower.s.signalPaidOutputLocked()
					lower.s.mu.Unlock()
				}
				synctest.Wait()
				top.mu.Lock()
				done, creditErr := lane.creditDone == nil, lane.creditErr
				top.mu.Unlock()
				if !done {
					t.Fatal("credit writer did not join after", mode)
				}
				if mode != "cancel" && !errors.Is(creditErr, staleErr) {
					t.Fatal("lost original refusal", creditErr)
				}
				select {
				case f := <-output:
					t.Fatal("CREDIT emitted after", mode, f)
				default:
				}
			})
		})
	}
}
