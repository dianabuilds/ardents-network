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
		if err := <-sent; err != nil {
			t.Fatal(err)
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
			t.Fatal("unpaid nested CREDIT emitted", f)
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

// Exercise the complete paid output path after funding has settled. Both
// TLS layers carry real frames. No admission decision is simulated here.
func TestPaidTrafficAtEveryForwardLimit(t *testing.T) {
	for depth, name := range []string{"JOIN", "Interior", "Entry"} {
		for _, mode := range []string{"both", "payload-short", "credit-short"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					entry, _, a, b := nestedRetirementTLSPhysical(t, nil)
					end := entry.end
					interior := New(t.Context(), transport.Retain(a), end, 32<<20, nil, false, entry.s.queues, nil)
					remote := New(t.Context(), transport.Retain(b), end, 32<<20, nil, false, NewBudget(4<<20), nil)
					defer interior.Close()
					defer remote.Close()
					c, d := secureRetirementPair(t, lifecycleLane(t, interior, 1), lifecycleLane(t, remote, 1), end)
					top, lane, err := PrepareJoined(t.Context(), transport.Retain(c), end, 1<<20, nil, entry.s.queues)
					if err != nil {
						t.Fatal(err)
					}
					top.Start()
					defer top.Close()
					synctest.Wait()
					accounts := []*Session{top, interior, entry.s}
					var before [3]uint64
					for i, s := range accounts {
						s.mu.Lock()
						before[i] = s.used
						s.mu.Unlock()
					}
					cost := func(i, body int) uint64 {
						return uint64(ardp.HeaderSize + body + i*(ardp.HeaderSize+transport.TLS13RecordOverhead))
					}
					limited := accounts[depth]
					room := paidControlReserve + cost(depth, 1) + 2*cost(depth, 4)
					switch mode {
					case "payload-short":
						room = paidControlReserve + cost(depth, 1) - 1
					case "credit-short":
						room = cost(depth, 4) - 1
					}
					limited.mu.Lock()
					limited.limit = before[depth] + room
					limited.mu.Unlock()
					settled := &heldPaidRefill{done: make(chan struct{})}
					close(settled.done)
					fund := func() (ReadFunding, error) { return settled, nil }
					// Start a payload write with no peer credit so an earned CREDIT must
					// be able to pass it. Only the peer's subsequent grant wakes payload.
					if mode == "both" {
						top.mu.Lock()
						lane.credit = 0
						top.mu.Unlock()
					}
					write := make(chan error, 1)
					if mode != "credit-short" {
						go func() { _, e := lane.WriteFunded([]byte{1}, fund); write <- e }()
						synctest.Wait()
					}
					if mode != "payload-short" {
						frame := ardp.Frame{Kind: ardp.KindCredit, Lane: 1, Body: binary.BigEndian.AppendUint32(nil, 1)}
						top.mu.Lock()
						lane.queuedCredit = 1
						top.mu.Unlock()
						err = lane.writeFundedCredit(frame, fund)
						if mode == "credit-short" {
							if err == nil {
								t.Fatal("credit exceeded paid account")
							}
						} else {
							if err != nil {
								t.Fatal(err)
							}
							got, e := ardp.ReadFrame(d)
							if e != nil || got.Kind != ardp.KindCredit {
								t.Fatal("missing CREDIT", e)
							}
							if e = ardp.WriteFrame(d, frame); e != nil {
								t.Fatal(e)
							}
							// The grant is input on each account and is independently charged.
						}
					}
					if mode != "credit-short" {
						synctest.Wait()
						select {
						case e := <-write:
							if (e == nil) != (mode == "both") {
								t.Fatal("payload bound", e)
							}
						default:
							t.Fatal("payload stalled")
						}
					}
					if mode == "both" {
						got, e := ardp.ReadFrame(d)
						if e != nil || got.Kind != ardp.KindBytes || len(got.Body) != 1 {
							t.Fatal("missing BYTES", e)
						}
					}
					synctest.Wait()
					for i, s := range accounts {
						want := before[i]
						if mode == "both" {
							want += cost(i, 1) + 2*cost(i, 4)
						}
						s.mu.Lock()
						used, held := s.used, s.outputHeldLocked()
						s.mu.Unlock()
						if held != 0 || used != want {
							t.Fatal("nested debit", i, used, want, held)
						}
					}
				})
			})
		}
	}
}
