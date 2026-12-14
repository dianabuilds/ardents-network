package channel

import (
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
	if used != admittedUsage || remaining != remainingBeforeAdmit+33554432-admittedUsage || stopped != loseAuthority {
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
		if delta != 33554432 {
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

func TestHolderRefillReservationAllowsChildControlWithOneFullHold(t *testing.T) {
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
		t.Error("duplicate reservation", calls, delta)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = <-peerResult; err != nil {
		t.Fatal(err)
	}
	if calls != 1 || held != 33554432 {
		t.Fatalf("double/omitted reserve: calls=%d held=%d", calls, held)
	}
	s.mu.Lock()
	used, remaining := s.used, s.limit-s.used
	s.mu.Unlock()
	if used != 412 || remaining != 450+33554432-412 {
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
	var capacity []func(context.Context, uint64) (func(bool) error, error)
	for _, hold := range holds {
		capacity = append(capacity, func(ctx context.Context, amount uint64) (func(bool) error, error) { return nil, hold(ctx, amount) })
	}
	return s.ExchangeParent(ctx, caller, hello.Deadline, 33554432, func(ctx context.Context) (ardp.Frame, error) {
		raw, err := present(ctx, hello)
		return ardp.Frame{Kind: ardp.KindAdmit, Body: append([]byte{2}, raw...)}, err
	}, capacity...)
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

func TestRefillExposureAfterExchangeJoins(t *testing.T) {
	for _, emit := range []bool{false, true} {
		local, peer := net.Pipe()
		end := time.Now().Add(3 * time.Second)
		s := New(t.Context(), local, end, 1000, nil, false, NewBudget(64<<20), nil)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		if emit {
			go func() { _, err := ardp.ReadFrame(peer); cancel(); done <- err }()
		}
		var calls int
		err := s.ExchangeParent(ctx, ctx, end, 32<<20, func(context.Context) (ardp.Frame, error) {
			return ardp.Frame{Kind: ardp.KindAdmit, Body: append([]byte{2}, make([]byte, 354)...)}, nil
		}, func(context.Context, uint64) (func(bool) error, error) {
			if !emit {
				cancel()
			}
			return func(charged bool) error {
				calls++
				s.mu.Lock()
				defer s.mu.Unlock()
				if charged != emit || s.exchange != nil || s.active != nil {
					t.Error("exposure decision before join", charged, emit)
				}
				return nil
			}, nil
		})
		cancel()
		_ = peer.Close()
		_ = s.Close()
		if emit {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatal(emit, calls, err)
		}
	}
}
