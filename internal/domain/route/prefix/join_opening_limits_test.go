//go:build join_limits

package prefix

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

type openingRecorder struct {
	net.Conn
	writes atomic.Int32
}

func (c *openingRecorder) Write(b []byte) (int, error) {
	c.writes.Add(1)
	return len(b), nil
}

// Use real Session.Open to create the existing Forwarding child. No
// opening below can obtain role authority or present a private token.
func limitedPrefix(t *testing.T, source *Prefix) *Prefix {
	t.Helper()
	p := handoffLifetimePrefix(t, 1)
	if source != nil {
		p.source = source
		p.config.Leg.EntryMember.RoleDomain = 3
	}
	p.queues = framing.NewBudget(4 << 20)
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	setup := func(conn net.Conn) *framing.Session {
		release, err := p.queues.HoldControl()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
		w, err := p.queues.ReserveForwardingReceive()
		if err != nil {
			t.Fatal(err)
		}
		s := framing.Prepare(p.ctx, conn, end, 32<<20, nil, false, p.queues, framing.Handlers{})
		if err := s.UseForwardingReceive(w); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	local, peer := net.Pipe()
	t.Cleanup(func() { peer.Close() })
	rec := &openingRecorder{Conn: local}
	p.entry = setup(rec)
	var err error
	p.child, err = p.entry.Open(p.ctx, p.ctx, ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: uint8(ardp.PurposeForwarding), Deadline: end}, false))
	if err != nil {
		t.Fatal(err)
	}
	p.interior = setup(p.child)
	before := rec.writes.Load()
	t.Cleanup(func() {
		if rec.writes.Load() != before {
			t.Error("emitted a dependent OPEN or payload")
		}
	})
	p.config.Current = func() (network.RuntimeView, error) {
		t.Error("passed the pre-OPEN boundary")
		return network.RuntimeView{}, net.ErrClosed
	}
	p.config.Present = func(context.Context, ardp.Hello) ([]byte, error) { t.Error("presented"); return nil, net.ErrClosed }
	return p
}

func checkFreeQueue(t *testing.T, p *Prefix, used uint64) {
	t.Helper()
	if _, err := p.queues.HoldChild(4<<20 - used + 1); err == nil {
		t.Fatal("missing queue claim", used)
	}
	release, err := p.queues.HoldChild(4<<20 - used)
	if err != nil {
		t.Fatal("leaked queue claim", used)
	}
	release()
}

func TestJoinLimitBeforeOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := limitedPrefix(t, nil)
		p := limitedPrefix(t, source)
		b := &JoinBorrow{source: source, responder: p}
		ctx := t.Context()
		end := time.Now().Add(time.Second * 20)
		attempt := func(caller context.Context, want error) *JoinChannel {
			t.Helper()
			terminal, side, err := b.OpenChannel(ctx, caller, network.RetainedDuty{}, end, end)
			if !errors.Is(err, want) || terminal == nil || terminal.parent != nil || side != 2 {
				t.Fatal("pre-OPEN", side, err)
			}
			return terminal
		}
		// A partial refusal on the Responder must return Source protection.
		block, err := p.queues.HoldChild(4<<20 - 3588208 + 1)
		if err != nil {
			t.Fatal(err)
		}
		refused := attempt(ctx, framing.ErrJoinCapacity)
		checkFreeQueue(t, source, 3178496)
		block()
		if err := refused.CloseSetup(); err != nil {
			t.Fatal(err)
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if err := attempt(canceled, context.Canceled).CloseSetup(); err != nil {
			t.Fatal(err)
		}

		// Hold two successful resource preparations at the edition barrier.
		// The third must fail earlier and return no lane or presentation.
		a := attempt(ctx, errJoinEditionUnavailable)
		b2 := attempt(ctx, errJoinEditionUnavailable)
		if err := attempt(ctx, framing.ErrJoinCapacity).CloseSetup(); err != nil {
			t.Fatal(err)
		}
		checkFreeQueue(t, p, 3915952)
		checkFreeQueue(t, source, 3465360)
		for _, h := range []*JoinChannel{a, b2} {
			w, err := h.preparation.side.SelectSend(1)
			if err != nil || w.Cancel() != nil {
				t.Fatal("lost original reservation", err)
			}
		}
		w, err := a.preparation.side.SelectSend(3)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- a.CloseSetup() }()
		synctest.Wait()
		if _, complete := a.SetupCleanupResult(); complete {
			t.Fatal("released before actor returned")
		}
		if err := attempt(ctx, framing.ErrJoinCapacity).CloseSetup(); err != nil {
			t.Fatal(err)
		}
		if err := w.Cancel(); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		replacement := attempt(ctx, errJoinEditionUnavailable)
		if err := a.CloseSetup(); err != nil {
			t.Fatal(err)
		}
		checkFreeQueue(t, p, 3915952)
		if err := errors.Join(b2.CloseSetup(), replacement.CloseSetup()); err != nil {
			t.Fatal(err)
		}
		checkFreeQueue(t, p, 3178496)
		checkFreeQueue(t, source, 3178496)
	})
}
