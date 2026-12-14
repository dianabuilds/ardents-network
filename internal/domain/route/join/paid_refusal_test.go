package join

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// The peer decides only the framing exchange. Neither a new JOIN nor a
// successful Admission is needed to consume the remaining paid allowance.
func TestJoinedRefusalKeepsPaidTraffic(t *testing.T) {
	for _, mode := range []string{"bytes", "time", "retry", "authority", "canceled"} {
		t.Run(mode, func(t *testing.T) { synctest.Test(t, func(t *testing.T) { testPaidRefusal(t, mode) }) })
	}
}

func testPaidRefusal(t *testing.T, mode string) {
	ctx := t.Context()
	a, err := startAcquisition(ctx, func(func(), func() error) (joinClaim, error) {
		return &joinedReadClaim{new(acquisitionLifetimeClaim)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	local, peer := net.Pipe()
	defer peer.Close()
	hard := time.Now().UTC().Add(time.Minute)
	paid := hard.Add(-30 * time.Second)
	next := paid.Add(10 * time.Second)
	const payload = ardp.HeaderSize + 1
	const reserve = 16 << 10
	const receipt = ardp.HeaderSize + 56
	requests := 1
	if mode == "retry" {
		requests++
	}
	initial := uint64(reserve + payload + requests*451 + receipt)
	parent := framing.Prepare(ctx, local, hard, 32<<20, nil, false, framing.NewBudget(4<<20), framing.Handlers{})
	offer, err := parent.ReserveJoinReceive()
	if err != nil {
		t.Fatal(err)
	}
	defer offer.Release()
	revoked := errors.New("lost authority at handoff")
	var session *framing.Session
	check := func() error {
		if mode == "authority" && !session.HasRemaining(reserve+payload+1) {
			return revoked
		}
		return nil
	}
	session, lane, err := parent.PrepareNegotiatedJoined(ctx, local, hard, initial, check, offer, framing.Window)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.StartPayment(paid); err != nil {
		t.Fatal(err)
	}
	session.Start()
	defer session.Close()
	var calls atomic.Int32
	binding := [32]byte{1}
	fund := func(ctx context.Context) error {
		err := session.ExchangeParent(ctx, ctx, hard, 32<<20, func(context.Context) (ardp.Frame, error) {
			calls.Add(1)
			until := paid
			if mode == "time" {
				until = next
			}
			return session.PaymentFrame(binding, until, make([]byte, 354), mode != "time")
		})
		if mode == "canceled" {
			a.cancel()
		}
		return err
	}
	j := &Joined{
		fund: fund, trafficReady: func() bool { return false },
		acquisition: a, session: session, lane: lane, parent: joinedReadParent{},
		retiring: make(chan struct{}), watcherDone: make(chan struct{}), end: paid, retention: hard,
	}
	if err := a.publish(ctx, j); err != nil {
		t.Fatal(err)
	}
	go j.watch(ctx)
	read := make(chan error, 1)
	go func() {
		var b [1]byte
		n, e := j.Read(b[:])
		if e == nil && (n != 1 || b[0] != 9) {
			e = errors.New("input changed")
		}
		read <- e
	}()
	request, err := ardp.ReadFrame(peer)
	if err != nil {
		t.Fatal(err)
	}
	decision, err := ardp.RefuseForward(request, paid)
	if err != nil {
		t.Fatal(err)
	}
	// A simultaneous time request shares this attempt but cannot take
	// credit for a refused renewal.
	pending, err := j.prepareFunding(next)
	if err != nil || pending == nil {
		t.Fatal("missing shared turn", err)
	}
	if requests == 2 {
		retry, e := ardp.ReadFrame(peer)
		if e != nil {
			t.Fatal(e)
		}
		if _, same, e := decision.CheckNext(retry, binding); e != nil || !same {
			t.Fatal("not an exact replay", e)
		}
	}
	reply, err := decision.Frame()
	if err != nil {
		t.Fatal(err)
	}
	if err = ardp.WriteFrame(peer, reply); err != nil {
		t.Fatal(err)
	}
	<-pending.done
	synctest.Wait()
	if !errors.Is(pending.Err(), framing.ErrForwardRefused) || session.PaidUntil() != paid {
		t.Fatal("lost refusal", pending.err)
	}
	if pending.refusedThrough(next) {
		t.Fatal("byte request decided time coverage")
	}
	if mode == "canceled" {
		if e := j.joinFunding(); !errors.Is(e, context.Canceled) || !errors.Is(e, framing.ErrForwardRefused) {
			t.Fatal("lost cancellation at handoff", e)
		}
		return
	}
	if mode == "authority" {
		if e := <-read; !errors.Is(e, revoked) || !errors.Is(e, framing.ErrForwardRefused) || !errors.Is(j.joinFunding(), revoked) {
			t.Fatal("lost independent error", e)
		}
		return
	}
	select {
	case e := <-read:
		t.Fatal("refusal interrupted paid read", e)
	default:
	}
	if !session.HasRemaining(reserve+payload) || session.HasRemaining(reserve+payload+1) {
		t.Fatal("unexpected grant or debit")
	}
	done := make(chan error, 1)
	go func() { _, e := j.Write([]byte{7}); done <- e }()
	frame, e := ardp.ReadFrame(peer)
	if e != nil || frame.Kind != ardp.KindBytes || len(frame.Body) != 1 || frame.Body[0] != 7 {
		t.Fatal("paid frame", frame.Kind, e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	before := time.Now()
	if n, e := j.Write([]byte{8}); n != 0 || e == nil || !session.HasRemaining(reserve) || !time.Now().Equal(before) {
		t.Fatal("spent control reserve", n, e)
	}
	if e := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte{9}}); e != nil {
		t.Fatal(e)
	}
	if e := <-read; e != nil {
		t.Fatal(e)
	}
	if again, e := j.prepareFunding(next); e != nil || again != pending || calls.Load() != 1 {
		t.Fatal("refusal started fresh payment", e)
	}
	if e := j.joinFunding(); e != nil {
		t.Fatal("resolved refusal failed retirement", e)
	}
}
