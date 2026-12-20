//go:build join_limits

package channel

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"math"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// Exercise the public preparation operations separately from the physical
// transport fixture, which starts with a prepared role Lane.
func TestJoinLimitNestedPreparationOrder(t *testing.T) {
	for _, first := range []string{"reserve", "open"} {
		t.Run(first, func(t *testing.T) {
			p := prepareJoinFixture(t)
			open := ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{2}, RecipientDutyGeneration: 1,
				Purpose: uint8(ardp.PurposeDataJoin), Deadline: p.interior.end}, false)
			if first == "open" {
				l, err := p.interior.Open(t.Context(), t.Context(), open)
				requireCover(t, err)
				r, err := p.reserve(t.Context(), 32<<20)
				if !errors.Is(err, ErrJoinCapacity) || r != nil {
					t.Fatal("late cover", r, err)
				}
				t.Logf("OPEN first: live=%d, reservation=%v", p.interior.live, err)
				_ = l.Close()
				l.Finish()
				return
			}
			r := p.open(t)
			before := p.interior.used
			l, err := p.interior.Open(t.Context(), t.Context(), open)
			if err == nil || l != nil || p.interior.live != 0 || p.interior.used != before {
				t.Fatal("OPEN on reservation", l, err)
			}
			t.Logf("reserve first: live=%d, delta=%d, OPEN=%v", p.interior.live, p.interior.used-before, err)
			r.ReleaseJoined()
		})
	}
}

// The peer accepts ordinary OPENs through Session.read. Only the outer
// carrier and its optional physical-write stall belong to the harness.
type targetPath struct {
	joinFixture
	accepted chan *Lane
	gate     *nestedGate
}

func targetFixture(t *testing.T) *targetPath {
	t.Helper()
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	a, b := net.Pipe()
	p := &targetPath{gate: &nestedGate{Conn: a}}
	p.q = NewBudget(4 << 20)
	other := NewBudget(4 << 20)
	parent := func(q *Budget, wire net.Conn) (*Session, chan *Lane) {
		var opened chan *Lane
		h := Handlers{}
		if q == other {
			opened = make(chan *Lane, 2)
			h.Open = func(ctx context.Context, l *Lane, _ []byte) error { opened <- l; <-ctx.Done(); return nil }
		}
		free, err := q.HoldControl()
		requireCover(t, err)
		w, err := q.ReserveForwardingReceive()
		requireCover(t, err)
		s := Prepare(t.Context(), wire, end, 32<<20, nil, false, q, h)
		requireCover(t, s.UseForwardingReceive(w))
		s.Start()
		t.Cleanup(func() { _ = s.Close(); free() })
		return s, opened
	}
	p.entry, _ = parent(p.q, p.gate)
	_, peer := parent(other, b)
	var err error
	p.child, err = p.entry.Open(t.Context(), t.Context(), ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: uint8(ardp.PurposeForwarding), Deadline: end}, false))
	requireCover(t, err)
	c, d := framingTLS(t, p.child, <-peer, end)
	p.interior, _ = parent(p.q, transport.Retain(c))
	_, p.accepted = parent(other, transport.Retain(d))
	synctest.Wait()
	return p
}

func (p *targetPath) target(ctx context.Context, id byte, stock bool) (*JoinReservation, error) {
	target := ardp.Open{RecipientNodeID: [32]byte{id}, RecipientDutyGeneration: 42, Purpose: uint8(ardp.PurposeDataJoin), Deadline: p.interior.end}
	return p.interior.ReserveJoinTarget(ctx, ctx, p.entry, p.child, 32<<20, stock, target)
}

func TestJoinLimitNestedClassifiedPeak(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := targetFixture(t)
		initial, children, channels := p.q.used, p.q.children, p.q.channels
		first, err := p.target(t.Context(), 2, true)
		requireCover(t, err)
		if p.q.used != 3793104+61680 {
			t.Fatalf("single side and Stock = %d", p.q.used)
		}
		overlap, err := p.q.HoldChild(16400)
		requireCover(t, err)
		if v, err := p.target(t.Context(), 3, false); v != nil || !errors.Is(err, ErrJoinCapacity) || p.interior.next != 1 {
			t.Fatal("uncounted additional copy", v, err)
		}
		overlap()
		second, err := p.target(t.Context(), 3, false)
		requireCover(t, err)
		if v, err := p.target(t.Context(), 4, false); v != nil || !errors.Is(err, ErrJoinCapacity) || p.interior.live != 0 {
			t.Fatal("third before OPEN", v, err)
		}
		const peak = 2*(1572864+16384+16400+16384) + 16400 + 2*(131072+16+16384+16384+65552+2*16400+65536) + 204896 + 61836
		if p.q.used != peak || 4<<20-peak != 11620 || p.q.children != children+5 || p.q.channels != channels+3 {
			t.Fatal("peak or slots", p.q.used, p.q.children, p.q.channels)
		}
		baseI, baseE := p.interior.used, p.entry.used
		opened := make(chan *Lane, 2)
		errs := make(chan error, 2)
		for range 2 {
			go func() {
				l, err := first.OpenTarget()
				if err != nil {
					errs <- err
				} else {
					opened <- l
				}
			}()
		}
		a := <-opened
		if !errors.Is(<-errs, ErrJoinCapacity) {
			t.Fatal("repeat")
		}
		pa := <-p.accepted
		synctest.Wait()
		if p.interior.used-baseI != 65+2*20 || p.entry.used-baseE != 103+2*58 {
			t.Fatal("first OPEN and window announcements", p.interior.used-baseI, p.entry.used-baseE)
		}
		b, err := second.OpenTarget()
		requireCover(t, err)
		pb := <-p.accepted
		if a.id != 1 || b.id != 3 || p.q.used != peak || p.q.children != children+5 || p.interior.live != 2 || len(b.input.storage) != 65536 {
			t.Fatal("handoff", a.id, b.id, p.q.used, p.q.children)
		}
		c, peerA := framingTLS(t, a, pa, p.interior.end)
		d, peerB := framingTLS(t, b, pb, p.interior.end)
		requireCover(t, a.BeginRole())
		requireCover(t, b.BeginRole())
		synctest.Wait()
		g := first.opening.group
		if len(g.outer.buf) != 30996 || len(g.private[0]) != 15420 || len(g.private[1]) != 15420 || g.pending != 0 || p.q.used != peak {
			t.Fatal("setup memory or unmatched Entry", p.q.used, g.pending)
		}
		if err := first.BindNestedSiblings(d, second, c); !errors.Is(err, ErrJoinCapacity) {
			t.Fatal("swapped TLS")
		}
		requireCover(t, first.BindNestedSiblings(c, second, d))
		t.Cleanup(first.ReleaseJoined)
		t.Cleanup(second.ReleaseJoined)
		if p.q.used != peak || &first.nested.accounts[0].lengths.buf[0] != &g.private[0][0] || &p.entry.joins.dispatch.lengths.buf[0] != &g.outer.buf[0] {
			t.Fatal("binding charged again", p.q.used)
		}
		// Hold both complete outputs, both physical Interior frames and the
		// enclosing Entry writer at once, on the same two actual children.
		// The other enclosing Entry slot and Stock remain prepaid.
		entered, resume := make(chan struct{}), make(chan struct{})
		p.gate.entered, p.gate.resume = entered, resume
		body := bytes.Repeat([]byte{0x73}, ardp.MaximumJoinBytes)
		writes := make(chan error, 2)
		reads := make(chan error, 2)
		for _, peer := range []*tls.Conn{peerA, peerB} {
			go func() {
				var raw [ardp.HeaderSize + ardp.MaximumJoinBytes]byte
				_, err := io.ReadFull(peer, raw[:])
				if err == nil && !bytes.Equal(raw[ardp.HeaderSize:], body) {
					err = errJoinFrame
				}
				reads <- err
			}()
		}
		go func() { writes <- first.WriteNested(body) }()
		<-entered
		go func() { writes <- second.WriteNested(body) }()
		synctest.Wait()
		observed := [3]uint64{a.queuedOutput, b.queuedOutput, p.child.queuedOutput}
		complete := len(first.nested.output) == 65552 && len(second.nested.output) == 65552 &&
			len(first.nested.input) == 65552 && len(second.nested.input) == 65552 &&
			cap(a.input.storage) == 1572864 && cap(b.input.storage) == 65536 &&
			p.q.used == peak && p.q.children == children+5
		close(resume)
		for range 2 {
			requireCover(t, <-writes)
			requireCover(t, <-reads)
		}
		if !complete || observed != [3]uint64{16294, 16294, 16332} {
			t.Fatalf("simultaneous nested copies %v, complete bounds %v", observed, complete)
		}
		first.ReleaseJoined()
		if p.q.children != children+2 || p.q.channels != channels+1 {
			t.Fatal("first return", p.q.children, p.q.channels)
		}
		wire, err := transport.RetainBoundedTLS(peerB, joinPiece)
		requireCover(t, err)
		body = []byte("sibling after original holder joined")
		synctest.Wait()
		setup := [2]uint64{p.interior.joins.setupSpent, p.entry.joins.setupSpent}
		balance := [2]uint64{p.interior.used, p.entry.used}
		oldCredit := second.nested.accounts[1].enclosed
		oldC := second.flow[0].position
		if b.sendWindow != Window || second.opening.peerWindow {
			t.Fatal("peer loan already assigned")
		}
		received := make(chan ardp.Frame, 1)
		errorsRead := make(chan error, 1)
		go func() {
			got, err := ardp.ReadFrame(wire)
			received <- got
			errorsRead <- err
		}()
		synctest.Wait()
		if !p.interior.Live() || !pb.s.Live() {
			t.Fatalf("neighbor stopped after peer window turnover: Interior %v, Entry %v, peer Interior %v, send window %d, peer receive %d", p.interior.failure, p.entry.failure, pb.s.failure, b.sendWindow, pb.receiveWindow)
		}
		if !second.opening.peerWindow || b.sendWindow != ardp.ForwardingWindow ||
			b.receiveWindow != Window || second.flow[0].position != oldC || second.nested.accounts[1].enclosed != oldCredit ||
			p.interior.joins.setupSpent-setup[0] != 20 || p.entry.joins.setupSpent-setup[1] != 58 ||
			p.interior.used-balance[0] != 20 || p.entry.used-balance[1] != 58 {
			t.Fatal("deferred window mixed with data or CREDIT", b.sendWindow, p.interior.used-balance[0], p.entry.used-balance[1])
		}
		requireCover(t, second.WriteNested(body))
		got, err := <-received, <-errorsRead
		if err != nil {
			synctest.Wait()
			t.Fatalf("neighbor read %v, Interior %v, Entry %v, peer Interior %v, remaining %v", err, p.interior.failure, p.entry.failure, pb.s.failure, time.Until(p.interior.end))
		}
		if !bytes.Equal(got.Body, body) {
			t.Fatal("neighbor")
		}
		second.ReleaseJoined()
		second.ReleaseJoined()
		if p.interior.live != 0 || p.q.children != children || p.q.used != initial || p.q.channels != channels {
			t.Fatalf("joined %d/%d/%d", p.q.used, p.q.children, p.q.channels)
		}
		t.Logf("initial %d, peak %d, remaining %d; two role slots and Stock returned at physical join", initial, peak, 4<<20-peak)
	})
}

func TestJoinLimitNestedClassifiedRefusal(t *testing.T) {
	for _, level := range []string{"dedicated", "Interior", "Entry", "expiry", "Stock", "cancel-before-turn", "handoff"} {
		t.Run(level, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := targetFixture(t)
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				initial, k, c := p.q.used, p.q.children, p.q.channels
				target := ardp.Open{RecipientNodeID: [32]byte{3}, RecipientDutyGeneration: 1, Deadline: p.interior.end, Purpose: uint8(ardp.PurposeDataJoin)}
				switch level {
				case "dedicated":
					if v, err := p.interior.ReserveJoinTarget(ctx, ctx, p.entry, p.child, 606207, false, target); v != nil || !errors.Is(err, ErrJoinCapacity) {
						t.Fatal("dedicated M")
					}
					return
				case "Stock":
					r, err := p.interior.ReserveJoinStock(ctx, ctx, p.entry, p.child)
					requireCover(t, err)
					if l, err := r.OpenTarget(); l != nil || !errors.Is(err, ErrJoinCapacity) {
						t.Fatal("Stock opened")
					}
					r.ReleaseJoined()
					return
				}
				r, err := p.target(ctx, 3, false)
				requireCover(t, err)
				if level == "cancel-before-turn" {
					p.interior.opening <- struct{}{}
					fail := make(chan error, 1)
					go func() { _, err := r.OpenTarget(); fail <- err }()
					synctest.Wait()
					r.Release()
					if err := <-fail; err == nil {
						t.Fatal("released open acquired turn")
					}
					<-p.interior.opening
				} else {
					switch level {
					case "Interior":
						p.interior.limit = p.interior.used + 3878417
					case "Entry":
						p.entry.limit = p.entry.used + 5060123
					case "handoff":
						p.entry.limit = p.entry.used + 5060124
					case "expiry":
						time.Sleep(time.Minute)
					}
					l, err := r.OpenTarget()
					if l != nil || err == nil {
						t.Fatal("open despite refusal", l, err)
					}
				}
				r.ReleaseJoined()
				wantID := uint32(1)
				if level == "handoff" {
					wantID = 3
				}
				if p.interior.next != wantID || p.interior.live != 0 || p.q.used != initial || p.q.children != k || p.q.channels != c {
					t.Fatal("unjoined refused side", p.interior.next, p.interior.live, p.q.used, p.q.children, p.q.channels)
				}
			})
		})
	}
}

func TestJoinLimitNestedClassifiedBaseDuringSetup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := targetFixture(t)
		a, err := p.target(t.Context(), 2, false)
		requireCover(t, err)
		b, err := p.target(t.Context(), 3, true)
		requireCover(t, err)
		first, err := a.OpenTarget()
		requireCover(t, err)
		<-p.accepted
		other, err := b.OpenTarget()
		requireCover(t, err)
		peer := <-p.accepted
		t.Cleanup(b.ReleaseJoined)
		t.Cleanup(other.FinishDiscardInput)
		a.Release()
		first.FinishDiscardInput()
		a.ReleaseJoined()
		before := p.q.used
		// An actual read after the first borrower returns cannot promote
		// this funded base or release its queued bytes a second time.
		if _, err := peer.Write([]byte{7}); err != nil {
			t.Fatal(err)
		}
		var got [1]byte
		if n, err := other.Read(got[:]); n != 1 || err != nil || got[0] != 7 {
			t.Fatal(n, err, got)
		}
		synctest.Wait()
		if p.interior.forwardingLane != nil || other.receiveWindow != Window || len(other.input.storage) != 65536 || p.q.used != before {
			t.Fatal("setup base changed on read", other.receiveWindow, p.q.used, before)
		}
	})
}

func TestJoinLimitNestedClassifiedPendingTLS(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := targetFixture(t)
		r, err := p.target(t.Context(), 2, false)
		requireCover(t, err)
		t.Cleanup(r.ReleaseJoined)
		l, err := r.OpenTarget()
		requireCover(t, err)
		t.Cleanup(l.FinishDiscardInput)
		<-p.accepted
		synctest.Wait()
		before := [2]uint64{p.interior.used, p.entry.used}
		if n, err := l.Write(make([]byte, 4097)); n != 0 || err == nil {
			t.Fatal("oversized pending TLS write", n, err)
		}
		if [2]uint64{p.interior.used, p.entry.used} != before {
			t.Fatal("unstarted TLS write debited")
		}
	})
}

func TestJoinLimitNestedClassifiedRetirement(t *testing.T) {
	for _, step := range []string{"open", "announcement", "after-handoff", "parent-finish"} {
		t.Run(step, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := targetFixture(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				initial, k, c := p.q.used, p.q.children, p.q.channels
				r, err := p.target(ctx, 2, false)
				requireCover(t, err)
				if step == "open" || step == "announcement" {
					gate, release := make(chan struct{}), make(chan struct{})
					p.gate.entered, p.gate.resume = gate, release
					if step == "announcement" {
						p.gate.skip = 1
					}
					result := make(chan error, 1)
					go func() { _, err := r.OpenTarget(); result <- err }()
					<-gate
					cancel()
					r.Release()
					select {
					case <-r.done:
						t.Fatal("released during physical write")
					default:
					}
					if p.q.children != k+2 || p.interior.next != 3 || p.q.used != 3588208+61680 {
						t.Fatal("started slot", p.q.children, p.q.used)
					}
					close(release)
					if err := <-result; err == nil {
						t.Fatal("cancelled handoff")
					}
				} else {
					l, err := r.OpenTarget()
					requireCover(t, err)
					<-p.accepted
					synctest.Wait()
					cancel()
					if step == "parent-finish" {
						_ = p.interior.Close()
					}
					synctest.Wait()
					select {
					case <-r.done:
						t.Fatal("released before TLS caller returned")
					default:
					}
					if p.q.children != k+2 {
						t.Fatal("unused dedicated slot released", p.q.children)
					}
					l.FinishDiscardInput()
					l.Finish()
				}
				r.ReleaseJoined()
				r.ReleaseJoined()
				// Closing Interior also returns its separate 1.5 MiB receive window.
				if step == "parent-finish" {
					initial -= uint64(ardp.ForwardingWindow)
				}
				if p.q.children != k || p.q.channels != c || p.q.used != initial || p.interior.live != 0 {
					t.Fatal("return", p.q.used, initial, p.q.children, p.q.channels, p.interior.live)
				}
				if l, err := r.OpenTarget(); l != nil || err == nil {
					t.Fatal("late OPEN")
				}
			})
		})
	}
}

func TestJoinLimitNestedClassifiedFinishWithUnreadInput(t *testing.T) {
	for _, parentFirst := range []bool{false, true} {
		name := "children-first"
		if parentFirst {
			name = "parent-first"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := targetFixture(t)
				const window = uint64(ardp.ForwardingWindow)
				const baseline = 2 * (window + 16384)
				const both = baseline + 81968 + 2*327744 + 61836
				checkBudget := func(bytes uint64, children, channels uint32) {
					t.Helper()
					if p.q.used != bytes || p.q.children != children || p.q.channels != channels {
						t.Fatalf("budget (bytes, children, channels) = (%d, %d, %d), want (%d, %d, %d)",
							p.q.used, p.q.children, p.q.channels, bytes, children, channels)
					}
				}
				checkBudget(baseline, 1, 2)
				a, err := p.target(t.Context(), 2, false)
				requireCover(t, err)
				t.Cleanup(a.ReleaseJoined)
				b, err := p.target(t.Context(), 3, false)
				requireCover(t, err)
				t.Cleanup(b.ReleaseJoined)
				checkBudget(both, 5, 4)
				first, err := a.OpenTarget()
				requireCover(t, err)
				t.Cleanup(first.Finish)
				peerA := <-p.accepted
				second, err := b.OpenTarget()
				requireCover(t, err)
				t.Cleanup(second.Finish)
				peerB := <-p.accepted
				const bodyA, bodyB = "window", "private base"
				if _, err := peerA.Write([]byte(bodyA)); err != nil {
					t.Fatal(err)
				}
				if _, err := peerB.Write([]byte(bodyB)); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				checkBudget(both, 5, 4)
				if p.interior.forwardingLane != first || len(second.input.storage) != 65536 ||
					first.input.size() != len(bodyA) || second.input.size() != len(bodyB) || p.interior.queued != uint64(len(bodyA)+len(bodyB)) {
					t.Fatalf("unread input before Finish: first %d, second %d, queued %d", first.input.size(), second.input.size(), p.interior.queued)
				}

				var returnedWindow uint64
				if parentFirst {
					a.Release()
					b.Release()
					_ = p.interior.Close()
					synctest.Wait()
					returnedWindow = window
					// Both setup callers still own their Lane even though the
					// physical parent has joined and cleared its receive queue.
					checkBudget(both-returnedWindow, 5, 4)
					if p.interior.queued != 0 || p.interior.live != 0 {
						t.Fatal("parent close", p.interior.queued, p.interior.live)
					}
				}
				second.Finish()
				if !parentFirst {
					checkBudget(both, 5, 4)
					if second.input.size() != len(bodyB) || p.interior.queued != uint64(len(bodyA)+len(bodyB)) || p.interior.live != 1 {
						t.Fatal("Finish lost retained input", second.input.size(), p.interior.queued, p.interior.live)
					}
				}
				b.ReleaseJoined()
				synctest.Wait()
				checkBudget(both-returnedWindow-327744-15420, 3, 3)
				if second.input.size() != 0 || p.interior.queued != uint64(first.input.size()) {
					t.Fatal("retired private base", second.input.size(), p.interior.queued, first.input.size())
				}
				if p.interior.lanes[second.id] != nil {
					t.Fatal("retired child still attached to parent")
				}
				first.Finish()
				if !parentFirst {
					if first.input.size() != len(bodyA) || p.interior.queued != uint64(len(bodyA)) {
						t.Fatal("Finish lost parent-funded input", first.input.size(), p.interior.queued)
					}
					checkBudget(both-327744-15420, 3, 3)
				}
				a.ReleaseJoined()
				checkBudget(baseline-returnedWindow, 1, 2)
				if !parentFirst {
					var one [1]byte
					n, err := first.Read(one[:])
					if n != 1 || err != nil || one[0] != bodyA[0] || p.interior.queued != uint64(len(bodyA)-1) {
						t.Fatal("read from retained parent window", n, err, one, p.interior.queued)
					}
				}
				_ = p.interior.Close()
				synctest.Wait()
				checkBudget(baseline-window, 1, 2)
				if p.interior.queued != 0 || p.interior.live != 0 {
					t.Fatal("final parent", p.interior.queued, p.interior.live)
				}
				spent := [2]uint64{p.interior.used, p.entry.used}
				first.Finish()
				second.Finish()
				a.ReleaseJoined()
				b.ReleaseJoined()
				_ = p.interior.Close()
				synctest.Wait()
				checkBudget(baseline-window, 1, 2)
				if [2]uint64{p.interior.used, p.entry.used} != spent {
					t.Fatal("repeated retirement spent parent allowance")
				}
			})
		})
	}
}

func TestJoinLimitNestedClassifiedLastID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := targetFixture(t)
		p.interior.next = math.MaxUint32
		r, err := p.target(t.Context(), 2, false)
		requireCover(t, err)
		last, err := r.OpenTarget()
		requireCover(t, err)
		<-p.accepted
		r.Release()
		last.FinishDiscardInput()
		r.ReleaseJoined()
		next, err := p.target(t.Context(), 3, false)
		requireCover(t, err)
		defer next.ReleaseJoined()
		if l, err := next.OpenTarget(); l != nil || !errors.Is(err, ErrJoinCapacity) || p.interior.next != 0 || !p.interior.Live() {
			t.Fatal("reused or retired exhausted session", l, err)
		}
	})
}

func TestJoinLimitNestedClassifiedGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := targetFixture(t)
		initial, k := p.q.used, p.q.children
		foreign := targetFixture(t)
		target := ardp.Open{RecipientNodeID: [32]byte{9}, RecipientDutyGeneration: 7, Purpose: uint8(ardp.PurposeDataJoin), Deadline: p.interior.end}
		if r, err := p.interior.ReserveJoinTarget(t.Context(), t.Context(), foreign.entry, foreign.child, 32<<20, false, target); r != nil || !errors.Is(err, ErrJoinCapacity) {
			t.Fatal("foreign Entry")
		}
		r, err := p.target(t.Context(), 2, false)
		requireCover(t, err)
		role, err := r.OpenTarget()
		requireCover(t, err)
		prior, _ := framingTLS(t, role, <-p.accepted, p.interior.end)
		requireCover(t, role.BeginRole())
		requireCover(t, r.BindNested(prior))
		r.ReleaseJoined()
		next, err := p.target(t.Context(), 3, false)
		requireCover(t, err)
		l, err := next.OpenTarget()
		requireCover(t, err)
		fresh, _ := framingTLS(t, l, <-p.accepted, p.interior.end)
		requireCover(t, l.BeginRole())
		synctest.Wait()
		if l.id != 3 || p.q.children != k+2 || p.interior.next != 5 {
			t.Fatal("successor overlap", l.id, p.q.children)
		}
		if err := next.BindNested(prior); !errors.Is(err, ErrJoinCapacity) {
			t.Fatal("previous TLS was adopted")
		}
		if err := r.ApplyGrant(393248); err == nil {
			t.Fatal("late grant")
		}
		r.ReleaseJoined()
		requireCover(t, next.BindNested(fresh))
		next.ReleaseJoined()
		if p.q.used != initial || p.q.children != k || p.interior.live != 0 {
			t.Fatal("successor release", p.q.used, p.q.children)
		}
	})
}
