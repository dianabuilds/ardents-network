package channel

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// This framing probe supplies bytes, not a genuine Admission Grant. Genuine
// authority, stock and spend still require separate command integration.
func TestHolderRefillAccountsAdmitAndAccept(t *testing.T) {
	for _, remaining := range []uint64{372, 400} {
		t.Run(strconv.FormatUint(remaining, 10), func(t *testing.T) { testHolderRefillAccounting(t, remaining, false) })
	}
}

// A byte ACCEPT carries no time decision. Exercise the actual holder reader,
// framing debit and cancellation at the original boundary using virtual time.
func TestForwardByteReceiptKeepsOriginalPhysicalExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		end := start.Add(30 * time.Minute)
		local, peer := net.Pipe()
		defer peer.Close()
		s := New(t.Context(), local, end, 400, nil, false, NewBudget(64<<20), nil)
		defer s.Close()
		time.Sleep(28 * time.Minute)
		observed := make(chan error, 1)
		go func() {
			frame, err := ardp.ReadFrame(peer)
			if err == nil && (frame.Kind != ardp.KindAdmit || frame.Body[0] != 2) {
				err = errors.New("expected a paid byte refill")
			}
			if err == nil {
				ack, encodeErr := ardp.AcceptFrame(0, Window)
				if encodeErr != nil {
					err = encodeErr
				} else {
					err = ardp.WriteFrame(peer, ack)
				}
			}
			observed <- err
		}()
		err := probeParentExchange(s, t.Context(), t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
		if err != nil {
			t.Fatal(err)
		}
		if err := <-observed; err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Until(end.Add(-time.Second)))
		if !s.Live() || !s.HasRemaining(32<<20-21) {
			t.Fatal("byte reply lost its funded balance before expiry")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if s.Live() || !errors.Is(s.ctx.Err(), context.DeadlineExceeded) {
			t.Fatal("byte-only reply extended physical lease", s.ctx.Err())
		}
	})
}

func TestDelayedForwardReceiptRetriesOriginalPosition(t *testing.T) {
	t.Run("accepted", func(t *testing.T) { testDelayedForwardReceipt(t, false) })
	t.Run("refused", func(t *testing.T) { testDelayedForwardReceipt(t, true) })
}

func testDelayedForwardReceipt(t *testing.T, refuse bool) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		end := time.Now().Add(30 * time.Minute)
		const initial, limit = 4096, 32 << 20
		s := New(t.Context(), local, end, initial, nil, false, NewBudget(64<<20), nil)
		defer s.Close()
		served := make(chan error, 1)
		go func() {
			first, err := ardp.ReadFrame(peer)
			if err != nil {
				served <- err
				return
			}
			second, err := ardp.ReadFrame(peer)
			if err != nil || first.Kind != ardp.KindForwardRenew || second.Kind != first.Kind || !bytes.Equal(first.Body, second.Body) {
				served <- errors.New("retry changed original frame")
				return
			}
			var decision ardp.ForwardReceipt
			if refuse {
				decision, err = ardp.RefuseForward(first, end)
			} else {
				decision, err = ardp.CommitForward(first, end, limit)
			}
			if err != nil {
				served <- err
				return
			}
			receipt, err := decision.Frame()
			if err == nil {
				err = ardp.WriteFrame(peer, receipt)
			}
			if err == nil {
				err = ardp.WriteFrame(peer, receipt)
			}
			served <- err
		}()
		presentations, holds := 0, 0
		start := time.Now()
		err := s.ExchangeParent(t.Context(), t.Context(), end, limit, func(context.Context) (ardp.Frame, error) {
			presentations++
			return s.ForwardFrame([32]byte{9}, end, make([]byte, 354))
		}, func(_ context.Context, extra uint64) error {
			holds++
			if extra != limit-(initial-451) {
				t.Fatalf("unexpected initial reservation %d", extra)
			}
			return nil
		})
		if refuse {
			if !errors.Is(err, ErrForwardRefused) {
				t.Fatal("missing authenticated refusal", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		if err := <-served; err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if time.Since(start) != 5*time.Second || presentations != 1 || holds != 1 {
			t.Fatal("retry time or effects", time.Since(start), presentations, holds)
		}
		// The first request is the only installation witness; both copies
		// of the request and both receipts remain real wire charges.
		remaining := uint64(limit - 451 - 2*72)
		if refuse {
			remaining = initial - 2*451 - 2*72
		}
		if !s.PaidUntil().Equal(end) || !s.HasRemaining(remaining) || s.HasRemaining(remaining+1) {
			t.Fatal("duplicate changed byte position or restored credit")
		}
	})
}

func TestAuthenticatedRefusalPreservesParentAllowance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		end := time.Now().Add(30 * time.Minute)
		const initial = 4096
		s := New(t.Context(), local, end, initial, nil, false, NewBudget(64<<20), nil)
		defer s.Close()
		result := make(chan error, 1)
		go func() {
			f, err := ardp.ReadFrame(peer)
			if err == nil {
				var refusal ardp.ForwardReceipt
				refusal, err = ardp.RefuseForward(f, end)
				if err == nil {
					var reply ardp.Frame
					reply, err = refusal.Frame()
					if err == nil {
						err = ardp.WriteFrame(peer, reply)
					}
				}
			}
			result <- err
		}()
		err := s.ExchangeParent(t.Context(), t.Context(), end, 32<<20, func(context.Context) (ardp.Frame, error) {
			return s.ForwardFrame([32]byte{9}, end, make([]byte, 354))
		})
		if err := <-result; err != nil {
			t.Fatal(err)
		}
		if !errors.Is(err, ErrForwardRefused) {
			t.Fatal("missing no-effect decision", err)
		}
		const remaining = initial - 451 - 72
		if !s.HasRemaining(remaining) || s.HasRemaining(remaining+1) {
			t.Fatal("refusal changed the original allowance")
		}
		next, err := s.ForwardFrame([32]byte{9}, end, make([]byte, 354))
		if err != nil {
			t.Fatal(err)
		}
		r, err := ardp.DecodeForwardRequest(next)
		if err != nil || r.Sequence != 2 || r.Previous == [32]byte{} {
			t.Fatal("refusal lost the request position", err)
		}
	})
}

func TestHolderRefillRefusesAuthorityLossAtHandoff(t *testing.T) {
	testHolderRefillAccounting(t, 400, true)
}

func testHolderRefillAccounting(t *testing.T, remainingBeforeAdmit uint64, loseAuthority bool) {
	t.Helper()
	const admittedUsage = 392
	local, peer := net.Pipe()
	defer peer.Close()
	end := time.Now().Add(2 * time.Second)
	refused := errors.New("original authority refused at ACK handoff")
	var s *Session
	var handoffChecks atomic.Int32
	check := func() error {
		s.mu.Lock()
		used := s.used
		s.mu.Unlock()
		// The reader authorizes and debits the real ACK before handing it
		// over. Refusal here affects the caller's completion, not the debit.
		if used == admittedUsage {
			handoffChecks.Add(1)
			if loseAuthority {
				return refused
			}
		}
		return nil
	}
	s = New(t.Context(), local, end, remainingBeforeAdmit, check, false, NewBudget(64<<20), nil)
	defer s.Close()
	seen := make(chan error, 1)
	go func() {
		frame, err := ardp.ReadFrame(peer)
		if err == nil && (frame.Kind != ardp.KindAdmit || frame.Lane != 0 || len(frame.Body) != 355 || frame.Body[0] != 2) {
			err = errors.New("wrong holder ADMIT bytes")
		}
		if err == nil {
			accept, e := ardp.AcceptFrame(0, Window)
			err = e
			if err == nil {
				err = ardp.WriteFrame(peer, accept)
			}
		}
		seen <- err
	}()
	err := probeParentExchange(s, t.Context(), t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
	if loseAuthority && !errors.Is(err, refused) || !loseAuthority && err != nil {
		t.Fatalf("wrong ACK completion with authority loss %v: %v", loseAuthority, err)
	}
	if err := <-seen; err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	stopped, used, remaining := s.stopped, s.used, s.limit-s.used
	s.mu.Unlock()
	if used != admittedUsage || remaining != 33554432-21 || stopped != loseAuthority {
		t.Fatalf("ADMIT/ACCEPT debit, replacement or retirement wrong: used=%d remaining=%d stopped=%v", used, remaining, stopped)
	}
	if count := handoffChecks.Load(); count != 1 {
		t.Fatalf("ACK completion needs one fresh observation, got %d", count)
	}
}

func TestHolderLostAcceptCancellationRetiresParent(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	end := time.Now().Add(2 * time.Second)
	s := New(t.Context(), local, end, 400, nil, false, NewBudget(64<<20), nil)
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	read := make(chan error, 1)
	go func() { _, err := ardp.ReadFrame(peer); read <- err; cancel() }()
	err := probeParentExchange(s, ctx, t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
	if e := <-read; e != nil {
		t.Fatal(e)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatal("lost ACK succeeded", err)
	}
	s.mu.Lock()
	stopped, used := s.stopped, s.used
	s.mu.Unlock()
	if !stopped || used != 371 {
		t.Fatalf("uncertain parent reusable or token uncharged: stopped=%v used=%d", stopped, used)
	}
}

func TestHolderCapacityRefusalStartsNoAdmitAndKeepsParent(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	end := time.Now().Add(2 * time.Second)
	s := New(t.Context(), local, end, 400, nil, false, NewBudget(64<<20), nil)
	defer s.Close()
	observed := make(chan ardp.Frame, 1)
	go func() {
		frame, err := ardp.ReadFrame(peer)
		if err == nil {
			observed <- frame
		}
	}()
	capacityFailure := errors.New("actual local capacity refusal probe")
	called := false
	err := probeParentExchange(s, t.Context(), t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil }, func(_ context.Context, delta uint64) error {
		called = true
		if delta != 33554432-29 {
			t.Error("wrong additional exposure", delta)
		}
		s.mu.Lock()
		writing, used := s.writing, s.used
		s.mu.Unlock()
		if writing || used != 0 {
			t.Error("Hosting called inside writer or after ADMIT debit", writing, used)
		}
		return capacityFailure
	})
	if !called || !errors.Is(err, capacityFailure) {
		t.Fatal("capacity refusal not retained", err)
	}
	s.mu.Lock()
	stopped, used := s.stopped, s.used
	s.mu.Unlock()
	if stopped || used != 0 {
		t.Fatalf("wholly unemitted refusal retired sibling/chargedbytes: %v/%d", stopped, used)
	}
	select {
	case frame := <-observed:
		t.Fatal("capacity refusal emitted ADMIT", frame.Kind)
	default:
	}
}

func TestHolderRefillRechecksAuthorityAfterCapacityHold(t *testing.T) {
	conn := newLifecycleConn(false)
	var held atomic.Bool
	refused := errors.New("original authority refused after Hosting")
	check := func() error {
		if held.Load() {
			return refused
		}
		return nil
	}
	end := time.Now().Add(time.Second)
	s := New(t.Context(), conn, end, 400, check, false, NewBudget(64<<20), nil)
	defer s.Close()
	err := probeParentExchange(s, t.Context(), t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end},
		func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil },
		func(context.Context, uint64) error { held.Store(true); return nil })
	if !held.Load() || !errors.Is(err, refused) {
		t.Fatalf("refill did not retain authority loss after capacity hold: %v", err)
	}
	s.mu.Lock()
	used := s.used
	s.mu.Unlock()
	conn.mu.Lock()
	emitted := len(conn.output)
	conn.mu.Unlock()
	if used != 0 || emitted != 0 {
		t.Fatalf("late authority loss started ADMIT: used=%d emitted=%d", used, emitted)
	}
}

func TestHolderRefillReservationAllowsChildControlAndTopsUpDelta(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	end := time.Now().Add(2 * time.Second)
	s := New(t.Context(), local, end, 450, nil, false, NewBudget(64<<20), nil)
	defer s.Close()
	peerResult := make(chan error, 1)
	go func() {
		first, err := ardp.ReadFrame(peer)
		if err == nil && (first.Kind != ardp.KindCredit || first.Lane != 1) {
			err = errors.New("child control did not precede ADMIT")
		}
		if err == nil {
			second, e := ardp.ReadFrame(peer)
			err = e
			if err == nil && (second.Kind != ardp.KindAdmit || second.Lane != 0) {
				err = errors.New("ADMIT absent after capacity topup")
			}
		}
		if err == nil {
			ack, e := ardp.AcceptFrame(0, Window)
			err = e
			if err == nil {
				err = ardp.WriteFrame(peer, ack)
			}
		}
		peerResult <- err
	}()
	calls := 0
	var held uint64
	err := probeParentExchange(s, t.Context(), t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil }, func(_ context.Context, delta uint64) error {
		calls++
		held += delta
		if calls == 1 {
			child := &Lane{s: s, id: 1, end: end, writeEnd: end, ctx: t.Context()}
			return writeConsumedCredit(s, child, ardp.Frame{Kind: ardp.KindCredit, Lane: 1, Body: []byte{0, 0, 0, 1}}, false)
		}
		if calls != 2 || delta != 20 {
			t.Error("wrong missing capacity", calls, delta)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = <-peerResult; err != nil {
		t.Fatal(err)
	}
	if calls != 2 || held != 33554432-59 {
		t.Fatalf("double/omitted reserve: calls=%d held=%d", calls, held)
	}
	s.mu.Lock()
	used, remaining := s.used, s.limit-s.used
	s.mu.Unlock()
	if used != 412 || remaining != 33554432-21 {
		t.Fatalf("child/refill accounting: used=%d remaining=%d", used, remaining)
	}
}

func TestHolderZeroOriginalReserveCannotRequestCapacity(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	end := time.Now().Add(time.Second)
	s := New(t.Context(), local, end, 371, nil, false, NewBudget(64<<20), nil)
	defer s.Close()
	called := false
	err := probeParentExchange(s, t.Context(), t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil }, func(context.Context, uint64) error { called = true; return errors.New("unexpected capacity request") })
	if err == nil || called {
		t.Fatal("zero remainder reached effects", err, called)
	}
}

// Delayed derived cancellation must not permit output after the original
// operation has already refused. This is a physical framing/cancellation probe,
// not a successful authority or Admission substitute.
func TestHolderRefillCanceledDuringCurrentnessStartsNoAdmit(t *testing.T) {
	conn := newLifecycleConn(false)
	operation := &refillDeferredCaller{Context: context.Background()}
	var s *Session
	prepared := false
	check := func() error {
		if s == nil {
			return nil
		}
		s.mu.Lock()
		frameReserved := s.controlQueued != 0
		s.mu.Unlock()
		if frameReserved {
			// The write's final observation completes after cancellation;
			// propagation into lane state remains delayed.
			prepared = true
			operation.canceled.Store(true)
		}
		return nil
	}
	end := time.Now().Add(time.Second)
	s = New(t.Context(), conn, end, 400, check, false, NewBudget(64<<20), nil)
	defer s.Close()
	err := probeParentExchange(s, operation, t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
	if err == nil {
		t.Fatal("canceled operation succeeded")
	}
	s.mu.Lock()
	used := s.used
	s.mu.Unlock()
	conn.mu.Lock()
	emitted := len(conn.output)
	conn.mu.Unlock()
	if !prepared || used != 0 || emitted != 0 {
		t.Fatalf("canceled operation started ADMIT: prepared=%v used=%d emitted=%d", prepared, used, emitted)
	}
}

func TestHolderInvalidRefillAcceptCannotReplaceAllowance(t *testing.T) {
	for _, test := range []struct {
		name   string
		status byte
		credit uint32
	}{{"refusal", 1, 0}, {"wrong-credit", 0, 1}} {
		t.Run(test.name, func(t *testing.T) {
			local, peer := net.Pipe()
			defer peer.Close()
			end := time.Now().Add(time.Second)
			s := New(t.Context(), local, end, 400, nil, false, NewBudget(64<<20), nil)
			defer s.Close()
			peerResult := make(chan error, 1)
			go func() {
				frame, err := ardp.ReadFrame(peer)
				if err == nil && (frame.Kind != ardp.KindAdmit || frame.Lane != 0) {
					err = errors.New("expected original parent ADMIT")
				}
				if err == nil {
					ack, e := ardp.AcceptFrame(test.status, test.credit)
					err = e
					if err == nil {
						err = ardp.WriteFrame(peer, ack)
					}
				}
				peerResult <- err
			}()
			err := probeParentExchange(s, t.Context(), t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
			if e := <-peerResult; e != nil {
				t.Fatal(e)
			}
			if err == nil {
				t.Fatal("invalid acknowledgement succeeded")
			}
			s.mu.Lock()
			stopped, limit, used := s.stopped, s.limit, s.used
			s.mu.Unlock()
			if !stopped || limit != 400 || used != 371 {
				t.Fatalf("invalid ACK restored/reused parent: stopped=%v limit=%d used=%d", stopped, limit, used)
			}
		})
	}
}

// probeParentExchange supplies a fixed wire probe and an independent replacement
// allowance. It exercises the channel, not holder presentation or token policy.
func probeParentExchange(s *Session, ctx, caller context.Context, hello ardp.Hello, present func(context.Context, ardp.Hello) ([]byte, error), holds ...func(context.Context, uint64) error) error {
	return s.ExchangeParent(ctx, caller, hello.Deadline, 33554432, func(ctx context.Context) (ardp.Frame, error) {
		raw, err := present(ctx, hello)
		return ardp.Frame{Kind: ardp.KindAdmit, Body: append([]byte{2}, raw...)}, err
	}, holds...)
}

type refillDeferredCaller struct {
	context.Context
	canceled atomic.Bool
}

func (c *refillDeferredCaller) Err() error {
	if c.canceled.Load() {
		return context.Canceled
	}
	return nil
}

func TestTrafficRefillSealRetainsOnlySelectedAdmit(t *testing.T) {
	for _, mode := range []string{"preparing", "ack", "caller-cancel", "original-deadline", "cleanup-bound"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				local, peer := net.Pipe()
				defer peer.Close()
				parent, cancel := context.WithCancel(t.Context())
				defer cancel()
				bound := time.Now().Add(time.Second)
				end := bound.Add(time.Minute)
				if mode == "original-deadline" {
					end = bound.Add(-500 * time.Millisecond)
				}
				s := New(t.Context(), local, end, 400, nil, false, NewBudget(64<<20), nil)
				defer s.Close()
				request, stop := NewTrafficRefill(parent, end)
				defer stop()
				prepared := make(chan struct{})
				result := make(chan error, 1)
				go func() {
					result <- probeParentExchange(s, request, request, ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, func(ctx context.Context, _ ardp.Hello) ([]byte, error) {
						close(prepared)
						if mode == "preparing" {
							<-ctx.Done()
							return nil, ctx.Err()
						}
						return make([]byte, 354), nil
					})
				}()
				<-prepared
				if mode != "preparing" {
					f, err := ardp.ReadFrame(peer)
					if err != nil || f.Kind != ardp.KindAdmit {
						t.Fatal("missing ADMIT", err)
					}
				}
				done := make(chan struct{})
				go func() { request.Seal(bound); close(done) }()
				synctest.Wait()
				if mode != "preparing" && request.Err() != nil {
					t.Fatal("selected ADMIT interrupted before ACK", request.Err())
				}
				switch mode {
				case "ack":
					ack, err := ardp.AcceptFrame(0, Window)
					if err != nil {
						t.Fatal(err)
					}
					if err := ardp.WriteFrame(peer, ack); err != nil {
						t.Fatal(err)
					}
				case "caller-cancel":
					cancel()
				}
				err := <-result
				<-done
				if (err == nil) != (mode == "ack") || request.Err() == nil {
					t.Fatal("wrong refill outcome", err, request.Err())
				}
				s.mu.Lock()
				used, stopped := s.used, s.stopped
				s.mu.Unlock()
				switch mode {
				case "preparing":
					if used != 0 || stopped {
						t.Fatal("unemitted request changed parent", used, stopped)
					}
				case "ack":
					if used != 392 || stopped {
						t.Fatal("accepted refill lost", used, stopped)
					}
				default:
					if used != 371 || !stopped {
						t.Fatal("ambiguous spend or reusable parent", used, stopped)
					}
				}
				if time.Now().After(end) || time.Now().After(bound) {
					t.Fatal("refill exceeded original bound")
				}
			})
		})
	}
}

// The callback models the paid receiving decision at its original wire
// position. Admission and Hosting supply that decision in the Node tests.
func TestForwardTimeReceiptRetainsOriginalParentAndOpenCeiling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		start := time.Now().UTC()
		prior, next := start.Add(30*time.Minute), start.Add(58*time.Minute)
		if err := local.SetDeadline(prior); err != nil {
			t.Fatal(err)
		}
		const limit = 32 << 20
		var s *Session
		var last ardp.ForwardReceipt
		var installs int
		s = Prepare(t.Context(), local, prior, limit, nil, false, NewBudget(64<<20), Handlers{RenewableForward: true, ParentControl: func(ctx context.Context, frame ardp.Frame, witness, remaining uint64) error {
			request, replay, err := last.CheckNext(frame, [32]byte{8})
			if err != nil {
				return err
			}
			if replay {
				reply, err := last.Frame()
				if err != nil {
					return err
				}
				return s.WriteParentReceipt(ctx, reply)
			}
			if request.RefillBytes || !request.Until.Equal(next) {
				return errors.New("unexpected time request")
			}
			if err := s.InstallForwardTime(prior, next); err != nil {
				return err
			}
			installs++
			last, err = ardp.CommitForward(frame, next, remaining)
			if err != nil {
				return err
			}
			return s.AcceptForwardReceipt(ctx, witness, last)
		}})
		defer s.Close()
		s.Start()
		time.Sleep(28 * time.Minute)
		request, err := (ardp.ForwardRequest{Binding: [32]byte{8}, Sequence: 1, Until: next, Token: make([]byte, 354)}).Frame()
		if err != nil {
			t.Fatal(err)
		}
		for attempt := range 2 {
			if attempt == 1 {
				time.Sleep(time.Until(prior.Add(time.Second)))
			}
			if err := ardp.WriteFrame(peer, request); err != nil {
				t.Fatal(err)
			}
			frame, err := ardp.ReadFrame(peer)
			if err != nil {
				t.Fatal(err)
			}
			receipt, err := ardp.DecodeForwardReceipt(frame)
			if err != nil || receipt.Bytes != limit-451 || !receipt.Until.Equal(next) {
				t.Fatal("time-only receipt", receipt.Bytes, err)
			}
			synctest.Wait()
		}
		if !s.Live() || installs != 1 || !s.end.Equal(prior) || s.availableLocked() != limit-2*(451+72) {
			t.Fatal("parent accounting or child opening horizon changed")
		}
		time.Sleep(time.Until(next))
		synctest.Wait()
		live := s.Live()
		err = s.Close()
		var timedOut net.Error
		if live || !errors.As(err, &timedOut) || !timedOut.Timeout() {
			t.Fatal("funded interval did not retire on its own physical or context deadline", live, err)
		}
	})
}

// Stop the selected BYTES before its debit. A time-only receipt must not
// turn this transient reservation into a second permanent charge.
type heldForwardOutput struct {
	net.Conn
	entered, resume chan struct{}
	once            atomic.Bool
}

func (c *heldForwardOutput) SetWriteDeadline(end time.Time) error {
	if c.once.CompareAndSwap(false, true) {
		close(c.entered)
		<-c.resume
	}
	return c.Conn.SetWriteDeadline(end)
}

func TestTimeOnlyReceiptPreservesSelectedOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		c := &heldForwardOutput{Conn: local, entered: make(chan struct{}), resume: make(chan struct{})}
		const limit = 32 << 20
		prior := time.Now().UTC().Add(time.Minute)
		next := prior.Add(time.Minute)
		seen := make(chan uint64, 1)
		var s *Session
		s = Prepare(t.Context(), c, prior, limit, nil, false, NewBudget(64<<20), Handlers{RenewableForward: true, ParentControl: func(ctx context.Context, f ardp.Frame, witness, remaining uint64) error {
			seen <- remaining
			r, err := ardp.CommitForward(f, next, remaining)
			if err != nil {
				return err
			}
			if err = s.InstallForwardTime(prior, next); err != nil {
				return err
			}
			return s.AcceptForwardReceipt(ctx, witness, r)
		}})
		defer s.Close()
		l := lifecycleLane(t, s, 1)
		defer l.Close()
		s.Start()
		done := make(chan error, 1)
		go func() { _, err := l.Write([]byte("payload")); done <- err }()
		<-c.entered
		request, err := (ardp.ForwardRequest{Binding: [32]byte{8}, Sequence: 1, Until: next, Token: make([]byte, 354)}).Frame()
		if err != nil {
			t.Fatal(err)
		}
		if err = ardp.WriteFrame(peer, request); err != nil {
			t.Fatal(err)
		}
		remaining := <-seen
		close(c.resume)
		data, err := ardp.ReadFrame(peer)
		if err != nil || data.Kind != ardp.KindBytes {
			t.Fatal("data", err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		ack, err := ardp.ReadFrame(peer)
		if err != nil || ack.Kind != ardp.KindForwardReceipt {
			t.Fatal("receipt", err)
		}
		synctest.Wait()
		if remaining != limit-451 || s.limit != limit || s.used != 451+72+ardp.HeaderSize+7 {
			t.Fatalf("remaining %d, limit %d, used %d", remaining, s.limit, s.used)
		}
		peer.Close()
	})
}

// Both original framing owners run their real timers. The receiver omits
// the first reply, so the holder must reuse its pending request exactly.
func TestTwoPaymentsWithinOriginalOpening(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		start := time.Now().UTC()
		hard, first := start.Add(time.Minute), start.Add(20*time.Second)
		const limit = 32 << 20
		binding := [32]byte{9}
		var server *Session
		var last ardp.ForwardReceipt
		installs, replies := 0, 0
		server = Prepare(t.Context(), peer, hard, limit, nil, false, NewBudget(4<<20), Handlers{RenewableForward: true, FirstUntil: first, ParentControl: func(ctx context.Context, f ardp.Frame, witness, remaining uint64) error {
			request, replay, err := last.CheckNext(f, binding)
			if err != nil {
				return err
			}
			if !replay {
				if err := server.InstallForwardTime(server.PaidUntil(), request.Until); err != nil {
					return err
				}
				last, err = ardp.CommitForward(f, request.Until, remaining)
				if err != nil {
					return err
				}
				installs++
				if installs == 1 {
					return nil
				}
			}
			replies++
			frame, err := last.Frame()
			if err != nil {
				return err
			}
			return server.WriteParentReceipt(ctx, frame)
		}})
		defer server.Close()
		client := Prepare(t.Context(), local, hard, limit, nil, false, NewBudget(4<<20), Handlers{})
		defer client.Close()
		if err := client.StartPayment(first); err != nil {
			t.Fatal(err)
		}
		server.Start()
		client.Start()
		presentations := 0
		for _, n := range []int{1, 2} {
			time.Sleep(time.Until(client.PaidUntil().Add(-10 * time.Second)))
			until := first.Add(time.Duration(n) * 10 * time.Second)
			err := client.ExchangeParent(t.Context(), t.Context(), hard, limit, func(context.Context) (ardp.Frame, error) {
				presentations++
				return client.PaymentFrame(binding, until, make([]byte, 354), false)
			})
			if err != nil || !client.PaidUntil().Equal(until) || !server.PaidUntil().Equal(until) {
				t.Fatal("time payment", n, err)
			}
		}
		synctest.Wait()
		if installs != 2 || presentations != 2 || replies != 2 || client.used != 3*451+2*72 || server.used != client.used || client.limit != limit || server.limit != limit {
			t.Fatal("retry changed paid effects", installs, presentations, replies, client.used, server.used)
		}
		time.Sleep(time.Until(client.PaidUntil()))
		synctest.Wait()
		if client.Live() || server.Live() || !time.Now().Before(hard) {
			t.Fatal("unpaid remainder was used")
		}
	})
}
