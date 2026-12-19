//go:build join_limits

package channel

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func requireCover(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Real queue and Session owners. A mechanical lower OPEN establishes the
// original link only. No Network authority, token or paired result.
type joinFixture struct {
	q               *Budget
	entry, interior *Session
	child           *Lane
}

func prepareJoinFixture(t *testing.T) *joinFixture {
	t.Helper()
	q := NewBudget(4 << 20)
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	setup := func(s *Session) {
		release, err := q.HoldControl()
		requireCover(t, err)
		t.Cleanup(release)
		w, err := q.ReserveForwardingReceive()
		requireCover(t, err)
		requireCover(t, s.UseForwardingReceive(w))
		t.Cleanup(func() { s.Close() })
	}
	ctx := t.Context()
	e := Prepare(ctx, newLifecycleConn(false), end, 32<<20, nil, false, q, Handlers{})
	setup(e)
	l, err := e.Open(ctx, ctx, ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: uint8(ardp.PurposeForwarding), Deadline: end}, false))
	requireCover(t, err)
	i := Prepare(ctx, l, end, 32<<20, nil, false, q, Handlers{})
	setup(i)
	return &joinFixture{q, e, i, l}
}

func (p *joinFixture) reserve(ctx context.Context, allowance uint64) (*JoinReservation, error) {
	return p.interior.ReserveJoin(ctx, ctx, p.entry, p.child, allowance, false)
}

func (p *joinFixture) open(t *testing.T) *JoinReservation {
	t.Helper()
	r, err := p.reserve(t.Context(), 32<<20)
	requireCover(t, err)
	t.Cleanup(r.Release)
	return r
}

func (p *joinFixture) check(t *testing.T, memory, i, e uint64) {
	t.Helper()
	if p.q.used != memory || p.interior.joins.live != i || p.entry.joins.live != e {
		t.Fatalf("queue/Interior/Entry = %d/%d/%d, want %d/%d/%d", p.q.used, p.interior.joins.live, p.entry.joins.live, memory, i, e)
	}
}

func TestJoinLimitAdmission(t *testing.T) {
	p := prepareJoinFixture(t)
	for k, minimal := range []uint64{606208, 3878418, 5060124} {
		for _, gap := range []uint64{1, 0} {
			gross := [3]uint64{32 << 20, 32 << 20, 32 << 20}
			gross[k] = minimal - gap
			p.interior.limit = p.interior.used + gross[1]
			p.entry.limit = p.entry.used + gross[2]
			r, err := p.reserve(t.Context(), gross[0])
			if gap == 1 {
				if r != nil || !errors.Is(err, ErrJoinCapacity) {
					t.Fatal("short account", k, err)
				}
			} else {
				requireCover(t, err)
				p.check(t, 3588208, 3878418, 5060124)
				if r.held[0] != 606208 {
					t.Fatal("dedicated coverage")
				}
				r.Release()
			}
			p.check(t, 3178496, 0, 0)
		}
	}
	p.entry.limit = p.entry.used + 32<<20
	p.interior.limit = p.interior.used + 32<<20
	// One byte too little after an unrelated queue claim.
	release, err := p.q.HoldChild((4 << 20) - 3588208 + 1)
	requireCover(t, err)
	if r, err := p.reserve(t.Context(), 32<<20); r != nil || !errors.Is(err, ErrJoinCapacity) {
		t.Fatal("queue", err)
	}
	release()
	p.check(t, 3178496, 0, 0)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := p.reserve(ctx, 32<<20); r != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	p.check(t, 3178496, 0, 0)
}

func TestJoinLimitOriginalParents(t *testing.T) {
	p := prepareJoinFixture(t)
	other := prepareJoinFixture(t)
	a, b := p.open(t), p.open(t)
	p.check(t, 3915952, 5643300, 8006712)
	before := p.entry.used
	if r, err := p.reserve(t.Context(), 32<<20); r != nil || err != ErrJoinCapacity || p.entry.used != before {
		t.Fatal("third side", err)
	}
	if r, err := p.interior.ReserveJoin(t.Context(), t.Context(), other.entry, other.child, 32<<20, false); r != nil || err != ErrJoinCapacity {
		t.Fatal("substituted Entry")
	}
	other.open(t)
	other.check(t, 3588208, 3878418, 5060124)
	f, err := a.SelectSend(3)
	requireCover(t, err)
	requireCover(t, f.Charge(0, 19))
	requireCover(t, f.Charge(1, 57))
	requireCover(t, f.Charge(2, 7))
	if f.Cancel() == nil {
		t.Fatal("rolled back started output")
	}
	a.Release()
	if r, err := p.reserve(t.Context(), 32<<20); r != nil || err != ErrJoinCapacity {
		t.Fatal("reused before join")
	}
	p.check(t, 3915952, 5643300-57, 8006712-7)
	if !errors.Is(f.Finish(io.ErrShortWrite), io.ErrShortWrite) {
		t.Fatal("lost failure")
	}
	a.Release()
	if p.entry.used != before+7 || p.interior.used != 57 || f.Finish(nil) == nil {
		t.Fatal("partial effect lost")
	}
	p.check(t, 3588208, 3878418, 5060124)
	replacement := p.open(t)
	if _, err := a.SelectSend(1); err == nil {
		t.Fatal("retired side")
	}
	for _, r := range []*JoinReservation{b, replacement} {
		finishJoinBody(t, r, false, 1)
		finishJoinBody(t, r, true, 1)
		r.Release()
	}
	if p.entry.used != before+7+4*93 || p.interior.used != 57+4*55 {
		t.Fatal("shared parent debit")
	}
	p.check(t, 3178496, 0, 0)
}

func TestJoinLimitConcurrentAdmission(t *testing.T) {
	p := prepareJoinFixture(t)
	var wg sync.WaitGroup
	start := make(chan struct{})
	held := make(chan *JoinReservation, 24)
	for range cap(held) {
		wg.Go(func() {
			<-start
			r, err := p.reserve(t.Context(), 32<<20)
			if err == nil {
				held <- r
			} else if err != ErrJoinCapacity {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	if len(held) != 2 {
		t.Fatal("admitted", len(held))
	}
	close(held)
	p.check(t, 3915952, 5643300, 8006712)
	var sides []*JoinReservation
	for r := range held {
		sides = append(sides, r)
		for _, input := range []bool{false, true} {
			wg.Go(func() {
				if err := settleJoinBody(r, input, 65536); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	for _, s := range []*Session{p.entry, p.interior} {
		if s.joins.selected != 0 {
			t.Fatal("selection retained")
		}
	}
	for _, r := range sides {
		wg.Go(r.Release)
		wg.Go(r.Release)
	}
	wg.Wait()
	p.check(t, 3178496, 0, 0)
}

func TestJoinLimitStockAndLowWater(t *testing.T) {
	p := prepareJoinFixture(t)
	ctx := t.Context()
	p.entry.limit = p.entry.used + 16<<20
	a, err := p.interior.ReserveJoin(ctx, ctx, p.entry, p.child, 32<<20, true)
	requireCover(t, err)
	b, err := p.interior.ReserveJoinStock(ctx, ctx, p.entry, p.child)
	requireCover(t, err)
	p.check(t, 3793104, 3878418, 5060124)
	if !p.entry.HasRemaining(16 << 20) {
		t.Fatal("promise triggered preparation")
	}
	f, err := a.SelectSend(1)
	requireCover(t, err)
	if p.entry.HasRemaining(16<<20) || !p.entry.HasRemaining(16<<20-93) {
		t.Fatal("selection trigger")
	}
	requireCover(t, f.Cancel())
	if !p.entry.HasRemaining(16<<20) || f.Cancel() == nil {
		t.Fatal("cancel")
	}
	a.Release()
	p.check(t, 3465360, 2113536, 2113536)
	b.Release()
	p.check(t, 3178496, 0, 0)
}

type cappedJoinConn struct {
	*lifecycleConn
	limit int
}

func (c cappedJoinConn) RecordWriteLimit() int { return c.limit }

func TestJoinLimitPackingAndSibling(t *testing.T) {
	p := prepareJoinFixture(t)
	original := p.entry.conn.(*lifecycleConn)
	// The Entry lane also needs its own 16-byte header around 16,316.
	p.entry.conn = cappedJoinConn{original, 16331}
	if r, err := p.reserve(t.Context(), 32<<20); r != nil || err != ErrJoinCapacity {
		t.Fatal("unsupported projected packing", err)
	}
	p.check(t, 3178496, 0, 0)
	p.entry.conn = cappedJoinConn{original, 16332}
	r := p.open(t)
	used, next := p.entry.used, p.interior.next
	open := ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{2}, RecipientDutyGeneration: 1,
		Purpose: uint8(ardp.PurposeDataJoin), Deadline: p.interior.end}, false)
	if lane, err := p.interior.Open(t.Context(), t.Context(), open); err == nil || lane != nil ||
		p.interior.next != next || p.interior.used != 0 || p.entry.used != used {
		t.Fatal("unclassified OPEN touched covered parents", err)
	}
	p.entry.Stop(context.Canceled)
	if _, err := r.SelectSend(1); err == nil {
		t.Fatal("original Entry stopped")
	}
	r.Release()
	p.check(t, 3178496, 0, 0)
}
