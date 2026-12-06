package introduction

import (
	"bytes"
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// These private state/pipe controls isolate accounting and physical join. They
// grant no durable Registry claim, admitted channel or recipient authority.
func receivingDispatchState(t *testing.T, conn net.Conn) *registrationDispatch {
	t.Helper()
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(time.Minute))
	registry := &Registry{slots: make(map[[32]byte]*Registration)}
	registration := &Registration{registry: registry, acknowledged: true,
		request: Request{Nonce: [32]byte{6}, Slot: [32]byte{1}, Revision: 7, Expiry: time.Now().Add(time.Minute)},
		used:    registrationExchangeBytes, maximum: 1 << 20}
	registry.slots[registration.request.Slot] = registration
	d := &registrationDispatch{registration: registration, conn: conn, ctx: ctx, cancel: cancel,
		check: ctx.Err, record: func(error) {}, writer: make(chan struct{}, 1),
		interrupt: func() error { return conn.SetDeadline(time.Now()) },
		pending:   make(map[uint32]*receivingDelivery), nonces: make(map[[32]byte]bool)}
	registration.dispatch = d
	t.Cleanup(cancel)
	return d
}

type deliveryFrameOutput struct {
	net.Conn
	wire bytes.Buffer
}

func (c *deliveryFrameOutput) Write(raw []byte) (int, error) { return c.wire.Write(raw) }

func TestReceivingDispatchRatePreservesRegistration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		output := &deliveryFrameOutput{}
		d := receivingDispatchState(t, output)
		interrupts := 0
		d.interrupt = func() error { interrupts++; return nil }
		t.Cleanup(func() { d.stop(nil); d.users.Wait() })
		envelope := deliveryEnvelope(t)
		type outcome struct {
			status uint8
			err    error
		}
		start := func(nonce [32]byte, lane uint32) <-chan outcome {
			t.Helper()
			done := make(chan outcome, 1)
			go func() {
				status, err := d.deliver(t.Context(), envelope, nonce)
				done <- outcome{status, err}
			}()
			synctest.Wait()
			frame, err := ardp.ReadFrame(&output.wire)
			if err != nil || frame.Kind != ardp.KindOperation || frame.Lane != lane {
				t.Fatal("expected OPERATION", lane, frame.Kind, frame.Lane, err)
			}
			got, sealed, err := decodeDelivery(frame.Body)
			if err != nil || got != nonce || sealed != envelope {
				t.Fatal("OPERATION changed the nonce or sealed capsule", err)
			}
			return done
		}
		finish := func(nonce [32]byte, lane uint32, done <-chan outcome) {
			t.Helper()
			body, err := EncodeResult(nonce, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.receive(ardp.Frame{Kind: ardp.KindResult, Lane: lane, Body: body}); err != nil {
				t.Fatal("RESULT", err)
			}
			if got := <-done; got.status != 0 || got.err != nil {
				t.Fatal("delivery completion", got.status, got.err)
			}
			frame, err := ardp.ReadFrame(&output.wire)
			if err != nil || frame.Kind != ardp.KindClose || frame.Lane != lane || !bytes.Equal(frame.Body, []byte{0}) || output.wire.Len() != 0 {
				t.Fatal("expected matching CLOSE", lane, frame.Kind, frame.Lane, err)
			}
		}

		first, refused, next := [32]byte{9}, [32]byte{10}, [32]byte{11}
		active := start(first, 2)
		// Only the dispatch window is full. The pending child and the new
		// request's irreversible reserve both use the regular delivery path.
		now := time.Now()
		d.registration.registry.mu.Lock()
		d.dispatched = append(d.dispatched, now, now, now)
		d.registration.registry.mu.Unlock()
		caller, cancel := context.WithCancel(t.Context())
		status, err := d.deliver(caller, envelope, refused)
		cancel()
		synctest.Wait()
		if status != 1 || err != errDeliveryDispatchRate {
			t.Fatal("expected local dispatch refusal", status, err)
		}
		if interrupts != 0 || d.failure != nil || d.sealed || d.registration.retired || d.ctx.Err() != nil {
			t.Fatal("refusal interrupted original registration", interrupts, d.failure)
		}
		if d.lane != 2 || len(d.pending) != 1 || d.inFlight != 1 || len(d.writer) != 0 || output.wire.Len() != 0 {
			t.Fatal("refusal changed lane, pending child, writer or output", d.lane, d.inFlight, output.wire.Len())
		}
		if d.registration.used != 41024+2*20529 || !d.nonces[refused] || len(d.dispatched) != 4 {
			t.Fatal("refusal changed debit, nonce or dispatch window", d.registration.used, len(d.dispatched))
		}
		finish(first, 2, active)
		d.users.Wait()
		time.Sleep(time.Second) // Advance the virtual rolling window.
		finish(next, 4, start(next, 4))
		d.users.Wait()
		if d.inFlight != 0 || len(d.pending) != 0 || d.registration.used != 41024+3*20529 || !d.nonces[refused] || d.registration.retired {
			t.Fatal("joined deliveries lost original accounting or registration", d.registration.used, d.inFlight)
		}
	})
}

func TestReceivingDispatchRatePreservesTerminalFailures(t *testing.T) {
	for _, reason := range []string{"authority", "clock regression", "lane exhaustion"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				conn := &unadmittedRegistrationConn{}
				d := receivingDispatchState(t, conn)
				d.interrupt = conn.interrupt
				now := time.Now()
				d.dispatched = []time.Time{now, now, now, now}
				authorityErr := errors.New("original authority lost")
				switch reason {
				case "authority":
					d.check = func() error { return authorityErr }
				case "clock regression":
					d.check = func() error {
						d.registration.registry.mu.Lock()
						d.lastTime = now.Add(time.Second)
						d.registration.registry.mu.Unlock()
						return nil
					}
				case "lane exhaustion":
					d.lane = ^uint32(0) - 1
				}
				status, err := d.deliver(t.Context(), deliveryEnvelope(t), [32]byte{9})
				d.users.Wait()
				if status != 1 || err == nil || errors.Is(err, errDeliveryDispatchRate) || !d.registration.retired || conn.interrupts != 1 || conn.writes != 0 {
					t.Fatal("dispatch limit masked terminal failure", status, err, d.registration.retired, conn.interrupts, conn.writes)
				}
				if !errors.Is(d.failure, err) || reason == "authority" && !errors.Is(d.failure, authorityErr) {
					t.Fatal("registration lost original cause", d.failure)
				}
			})
		})
	}
}

func TestReceivingDeliveryReservesWriterWaitersWithoutByteRefund(t *testing.T) {
	d := receivingDispatchState(t, nil)
	envelope, now := deliveryEnvelope(t), time.Now()
	for i := range 16 {
		if err := d.reserve(t.Context(), envelope, [32]byte{byte(100 + i)}, now.Add(time.Duration(i/4)*time.Second)); err != nil {
			t.Fatal("bounded waiter could not reserve", i, err)
		}
	}
	used := d.registration.used
	if d.inFlight != 16 || used != 41024+16*20529 {
		t.Fatal("writer waiters escaped complete original accounting", d.inFlight, used)
	}
	if err := d.reserve(t.Context(), envelope, [32]byte{200}, now.Add(4*time.Second)); err == nil || d.registration.used != used {
		t.Fatal("seventeenth waiter reserved or changed bytes", err)
	}
	d.inFlight-- // One physically joined user returns only pending capacity.
	d.users.Done()
	if err := d.reserve(t.Context(), envelope, [32]byte{100}, now.Add(4*time.Second)); err == nil {
		t.Fatal("joined child replay nonce forgotten")
	}
	if err := d.reserve(t.Context(), envelope, [32]byte{201}, now.Add(4*time.Second)); err != nil {
		t.Fatal("joined capacity unavailable", err)
	}
	if d.registration.used != used+20529 || len(d.nonces) != 17 {
		t.Fatal("return refunded bytes or nonce history")
	}
	for range d.inFlight {
		d.users.Done()
	}
	d.inFlight = 0
	d.users.Wait()
}

func TestReceivingDeliveryRateAndWithdrawalReserveAreIndependent(t *testing.T) {
	envelope, now := deliveryEnvelope(t), time.Now()
	rate := receivingDispatchState(t, nil)
	for i := range 4 {
		if err := rate.reserve(t.Context(), envelope, [32]byte{byte(100 + i)}, now); err != nil {
			t.Fatal(err)
		}
		rate.users.Done()
		rate.inFlight--
	}
	if err := rate.reserve(t.Context(), envelope, [32]byte{105}, now.Add(999*time.Millisecond)); err == nil {
		t.Fatal("fifth rolling-second admission accepted")
	}
	if err := rate.reserve(t.Context(), envelope, [32]byte{106}, now.Add(time.Second)); err != nil {
		t.Fatal("exact rolling-second edge unavailable", err)
	}
	rate.users.Done()
	rate.inFlight--
	budget := receivingDispatchState(t, nil)
	budget.registration.maximum = 41024 + 20529
	if err := budget.reserve(t.Context(), envelope, [32]byte{110}, now); err != nil {
		t.Fatal(err)
	}
	budget.users.Done()
	budget.inFlight--
	if err := budget.reserve(t.Context(), envelope, [32]byte{111}, now.Add(time.Second)); err == nil || budget.registration.used != 61553 {
		t.Fatal("delivery borrowed withdrawal reserve or refunded bytes", err)
	}
}

type heldDeliveryClose struct {
	net.Conn
	entered, joined chan struct{}
	failure         error
	once            sync.Once
}

func (c *heldDeliveryClose) Write(raw []byte) (int, error) {
	n, err := c.Conn.Write(raw)
	if len(raw) == 17 && raw[6] == ardp.KindClose && err == nil {
		c.once.Do(func() { close(c.entered) })
		<-c.joined
		return n, c.failure
	}
	return n, err
}

func TestReceivingDeliveryRetainsLateCloseFailureUntilWriterJoins(t *testing.T) {
	for _, trial := range []struct {
		name         string
		status       uint8
		cancelCaller bool
	}{{"accepted", 0, true}, {"refused", 1, true}, {"physical failure alone", 0, false}} {
		t.Run(trial.name, func(t *testing.T) {
			receivingDeliveryLateCloseFailure(t, trial.status, trial.cancelCaller)
		})
	}
}

func receivingDeliveryLateCloseFailure(t *testing.T, status uint8, cancelCaller bool) {
	holder, peer := deliveryTransportFixture(t)
	failure := errors.New("original CLOSE physical return failure")
	physical := &heldDeliveryClose{Conn: peer, entered: make(chan struct{}), joined: make(chan struct{}), failure: failure}
	d := receivingDispatchState(t, physical)
	var recorded error
	d.record = func(err error) { recorded = errors.Join(recorded, err) }
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(physical.joined) }) }
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		frame, err := ardp.ReadFrame(peer)
		if err == nil {
			err = d.receive(frame)
		}
		if err != nil {
			d.stop(err)
		}
	}()
	t.Cleanup(func() { release(); d.stop(nil); d.users.Wait(); _ = peer.Close(); <-readerDone })
	result := make(chan error, 1)
	envelope := deliveryEnvelope(t)
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _, err := d.deliver(caller, envelope, [32]byte{9}); result <- err }()
	child, err := holder.NextDelivery(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	reply := make(chan error, 1)
	go func() { reply <- child.Reply(child.Context(), status) }()
	<-physical.entered
	if err := <-reply; err != nil {
		t.Fatal("matching refusal CLOSE not received", err)
	}
	child.Close()
	select {
	case err := <-result:
		t.Fatal("delivery returned before CLOSE writer joined", err)
	default:
	}
	if cancelCaller {
		cancel()
		<-d.ctx.Done() // The assigned child's callback interrupts the registration.
	}
	joined := make(chan struct{})
	go func() { d.users.Wait(); close(joined) }()
	select {
	case <-joined:
		t.Fatal("retirement returned capacity with writer retained")
	default:
	}
	release()
	err = <-result
	if !errors.Is(err, failure) || cancelCaller && !errors.Is(err, context.Canceled) {
		t.Fatal("delivery lost its terminal cause", err)
	}
	<-joined
	d.registration.registry.mu.Lock()
	retained := d.failure
	retired := d.sealed && d.registration.retired
	used, inFlight, nonces := d.registration.used, d.inFlight, len(d.nonces)
	d.registration.registry.mu.Unlock()
	if !retired || !errors.Is(retained, failure) || !errors.Is(recorded, failure) || errors.Is(recorded, context.Canceled) || used != 61553 || inFlight != 0 || nonces != 1 {
		t.Fatal("failure/debit/nonce or physical join lost", retained, used, inFlight, nonces)
	}
}

func TestReceivingDispatchRetainsOperationCancellationWithoutReportingPhysicalFailure(t *testing.T) {
	first, second := net.Pipe()
	defer first.Close()
	defer second.Close()
	d := receivingDispatchState(t, first)
	var physical error
	d.record = func(err error) { physical = errors.Join(physical, err) }
	d.stop(context.Canceled)
	d.users.Wait()
	if !errors.Is(d.failure, context.Canceled) || !d.sealed || !d.registration.retired {
		t.Fatal("original operation lost cancellation or admission seal", d.failure)
	}
	if physical != nil {
		t.Fatal("operation cancellation manufactured a physical listener failure", physical)
	}
}
