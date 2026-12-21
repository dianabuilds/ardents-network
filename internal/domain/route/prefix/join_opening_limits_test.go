//go:build join_limits

package prefix

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

type openingRecorder struct {
	net.Conn
	writes atomic.Int32
}

func (c *openingRecorder) Write(b []byte) (int, error) {
	c.writes.Add(1)
	return len(b), nil
}

var errPreOpenObservation = errors.New("pre-OPEN authority observation")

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
	p.interior = setup(retainedTLSInterior(t, p.child, end))
	before := rec.writes.Load()
	t.Cleanup(func() {
		if rec.writes.Load() != before {
			t.Error("emitted a dependent OPEN or payload")
		}
	})
	p.config.Current = func() (network.RuntimeView, error) {
		return network.RuntimeView{}, errPreOpenObservation
	}
	p.config.Present = func(context.Context, ardp.Hello) ([]byte, error) { t.Error("presented"); return nil, net.ErrClosed }
	return p
}

// laneTLSConn supplies the authentic established TLS record capacity to the
// interior Session while keeping the original framing Lane as its lower chain.
// It carries only the test handshake and grants no observation or authority.
type laneTLSConn struct {
	net.Conn
	lane *framing.Lane
}

func (c *laneTLSConn) NetConn() net.Conn { return c.lane }

func retainedTLSInterior(t *testing.T, lane *framing.Lane, end time.Time) net.Conn {
	t.Helper()
	certificate, pinned := roleLaneCertificate(t)
	local, remote := net.Pipe()
	server := tls.Server(remote, transport.RoleServerTLS(certificate))
	accepted := make(chan error, 1)
	go func() {
		err := server.SetDeadline(end)
		if err == nil {
			err = server.Handshake()
		}
		if err == nil {
			err = server.SetDeadline(time.Time{})
		}
		accepted <- err
	}()
	client := tls.Client(&laneTLSConn{Conn: local, lane: lane}, transport.RoleClientTLS(pinned))
	if err := client.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	if err := client.Handshake(); err != nil {
		t.Fatal("interior TLS handshake", err)
	}
	if err := client.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := <-accepted; err != nil {
		t.Fatal("interior TLS peer handshake", err)
	}
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
		_ = local.Close()
		_ = remote.Close()
	})
	return transport.Retain(client)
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

// Refusals before the first dependent OPEN return every original resource.
// After a successful reserve the isolated profile observes role authority
// before emitting anything; this fixture refuses that observation, so no OPEN
// or presentation may escape and CloseSetup releases the original reservation.
func TestJoinLimitBeforeOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := limitedPrefix(t, nil)
		p := limitedPrefix(t, source)
		b := &JoinBorrow{source: source, responder: p}
		ctx := t.Context()
		end := time.Now().Add(time.Second * 20).UTC().Truncate(time.Second)
		attempt := func(caller context.Context, want error) *JoinChannel {
			t.Helper()
			terminal, side, err := b.OpenChannel(ctx, caller, network.RetainedDuty{NodeID: [32]byte{9}, RecordGeneration: 1}, end, end)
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

		// Hold two successful classified reservations. Authority observation
		// still refuses before OpenTarget emits the dependent OPEN.
		// The third must fail earlier and return no lane or presentation.
		a := attempt(ctx, errPreOpenObservation)
		b2 := attempt(ctx, errPreOpenObservation)
		if err := attempt(ctx, framing.ErrJoinCapacity).CloseSetup(); err != nil {
			t.Fatal(err)
		}
		checkFreeQueue(t, p, 3977788)
		checkFreeQueue(t, source, 3465360)
		for _, h := range []*JoinChannel{a, b2} {
			w, err := h.side.SelectSend(1)
			if err != nil || w.Cancel() != nil {
				t.Fatal("lost original reservation", err)
			}
		}
		w, err := a.side.SelectSend(3)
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
		if err := a.CloseSetup(); err != nil {
			t.Fatal(err)
		}
		if err := b2.CloseSetup(); err != nil {
			t.Fatal(err)
		}
		checkFreeQueue(t, p, 3178496)
		checkFreeQueue(t, source, 3178496)
		replacement := attempt(ctx, errPreOpenObservation)
		if err := replacement.CloseSetup(); err != nil {
			t.Fatal(err)
		}
		checkFreeQueue(t, p, 3178496)
		checkFreeQueue(t, source, 3178496)
	})
}
