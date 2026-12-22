//go:build join_limits

package channel

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// The pipes replace only the outer Carrier. Both role TLS layers run
// the normal Go handshake and retained record writer over real Sessions.
// Install local lanes directly for framing, with no presentation or RESULT.
type physicalSide struct {
	q               *Budget
	entry, interior *Session
	child, role     *Lane
	second          *Lane
	stream, extra   *tls.Conn
	r, neighbor     *JoinReservation
	base            joinAmounts
	cancel          context.CancelFunc
}

func nestedSides(t *testing.T, wrap func(net.Conn) net.Conn) [2]*physicalSide {
	t.Helper()
	return nestedSidesAt(t, 0, wrap)
}

func nestedSidesAt(t *testing.T, wrapped int, wrap func(net.Conn) net.Conn) [2]*physicalSide {
	t.Helper()
	return nestedFixture(t, wrapped, wrap, false)
}

func nestedFixture(t *testing.T, wrapped int, wrap func(net.Conn) net.Conn, siblings bool) [2]*physicalSide {
	t.Helper()
	end := time.Now().Add(time.Minute)
	a, b := net.Pipe()
	if wrap != nil {
		if wrapped == 0 {
			a = wrap(a)
		} else {
			b = wrap(b)
		}
	}
	sides := [2]*physicalSide{{}, {}}
	parent := func(q *Budget, conn net.Conn) *Session {
		release, err := q.HoldControl()
		requireCover(t, err)
		t.Cleanup(release)
		w, err := q.ReserveForwardingReceive()
		requireCover(t, err)
		s := Prepare(t.Context(), conn, end, 32<<20, nil, false, q, Handlers{})
		requireCover(t, s.UseForwardingReceive(w))
		return s
	}
	for i, p := range sides {
		p.q = NewBudget(4 << 20)
		p.entry = parent(p.q, []net.Conn{a, b}[i])
		p.child = lifecycleLane(t, p.entry, 1)
		p.child.openEmitted = true
		p.child.forwardingChild = true
		if !p.entry.borrowForwardingWindowLocked(p.child) {
			t.Fatal("window")
		}
		p.entry.Start()
	}
	t.Cleanup(func() {
		for _, p := range sides {
			p.entry.Retire(net.ErrClosed)
		}
		for _, p := range sides {
			if p.r != nil {
				p.r.ReleaseJoined()
				p.neighbor.ReleaseJoined()
				p.cancel()
			}
			if p.interior != nil {
				_ = p.interior.Close()
			}
			_ = p.entry.Close()
		}
	})
	for _, p := range sides {
		requireCover(t, p.entry.announceForwardingCredit(p.child))
	}
	c, d := framingTLS(t, sides[0].child, sides[1].child, end)
	for i, p := range sides {
		p.interior = parent(p.q, transport.Retain([]*tls.Conn{c, d}[i]))
		ctx, cancel := context.WithCancel(t.Context())
		p.cancel = cancel
		var err error
		p.r, err = p.interior.ReserveJoin(ctx, ctx, p.entry, p.child, 32<<20, false)
		requireCover(t, err)
		p.neighbor, err = p.interior.ReserveJoin(t.Context(), t.Context(), p.entry, p.child, 32<<20, siblings)
		requireCover(t, err)
		if siblings {
			if extra, err := p.interior.ReserveJoin(t.Context(), t.Context(), p.entry, p.child, 32<<20, false); extra != nil || !errors.Is(err, ErrJoinCapacity) || p.interior.live != 0 {
				t.Fatal("third side before OPEN")
			}
		}
		p.role = lifecycleLane(t, p.interior, 1)
		p.role.openEmitted = true
		p.role.forwardingChild = true
		if !p.interior.borrowForwardingWindowLocked(p.role) {
			t.Fatal("Interior window")
		}
		if siblings {
			p.second = lifecycleLane(t, p.interior, 3)
			// Preserve the ordinary opener's identifier floor after Finish.
			p.interior.next = 5
			p.second.openEmitted = true
			p.second.forwardingChild = true
		}
		p.interior.Start()
	}
	for _, p := range sides {
		requireCover(t, p.interior.announceForwardingCredit(p.role))
	}
	sides[0].stream, sides[1].stream = framingTLS(t, sides[0].role, sides[1].role, end)
	if siblings {
		sides[0].extra, sides[1].extra = framingTLS(t, sides[0].second, sides[1].second, end)
	}
	synctest.Wait()
	for _, p := range sides {
		p.base = joinAmounts{p.r.gross, p.interior.used, p.entry.used}
		// Both admissions just fit, with zero unpromised bytes.
		for _, s := range p.r.parents() {
			s.limit = s.used + s.joins.live
		}
		if siblings {
			bindSiblings(t, p)
			continue
		}
		// Leave one byte less than the two input length tables.
		const competing = (4 << 20) - 3915952 - 61680 + 1
		if !p.q.reserve(competing) {
			t.Fatal("test budget")
		}
		if !errors.Is(p.r.BindNested(p.stream), ErrJoinCapacity) || p.q.used != 3915952+competing || p.interior.joins.nested != nil || p.entry.joins.nested != nil {
			t.Fatal("partial binding on queue shortage")
		}
		p.q.release(competing)
		requireCover(t, p.r.BindNested(p.stream))
	}
	return sides
}

func transferNested(t *testing.T, a, b *physicalSide, n int) {
	t.Helper()
	body := bytes.Repeat([]byte{byte(n%251 + 1)}, n)
	done := make(chan error, 1)
	go func() { done <- a.r.WriteNested(body) }()
	dst := make([]byte, 65536)
	got, err := b.r.ReadNested(dst)
	if err != nil || got != n || !bytes.Equal(body, dst[:got]) {
		t.Fatalf("received %d of %d: %v", got, n, err)
	}
	requireCover(t, <-done)
	synctest.Wait()
}

func TestJoinLimitNestedTLSFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sides := nestedSides(t, nil)
		for i, p := range sides {
			other := sides[1-i]
			var slots [2]*byte
			for _, n := range []int{65536, 65536, 65536, 65472} {
				transferNested(t, p, other, n)
				for j, account := range p.r.nested.accounts {
					b := account.envelope
					if len(b) != 16400 || !bytes.Equal(b, make([]byte, 16400)) {
						t.Fatal("missing or uncleared enclosing frame", j)
					}
					if slots[j] != nil && slots[j] != &b[0] {
						t.Fatal("replaced enclosing frame", j)
					}
					slots[j] = &b[0]
				}
				if slots[0] == slots[1] {
					t.Fatal("shared enclosing frame across levels")
				}
			}
			if p.r.WriteNested([]byte{1}) == nil {
				t.Fatal("uncovered fifth frame")
			}
			if p.r.flow[0].position != 262144 || other.r.flow[1].position != 262144 {
				t.Fatal("direction")
			}
		}
		for i, p := range sides {
			for j, parent := range p.r.parents() {
				a, peer := parent.joins.nested, sides[1-i].r.parents()[j].joins.nested
				if len(a.lengths.buf) != 30840 || a.lengths.head != 2*20 || a.data[1] != peer.data[0] || a.control[1] != peer.control[0] {
					t.Fatal("record count or unmatched physical charge", j, a.lengths.head, a.control, peer.control)
				}
			}
		}
		for _, p := range sides {
			if p.base[0]-p.r.gross != 524288 {
				t.Fatal("JOIN debit", p.r.gross)
			}
			for i, s := range p.r.parents() {
				a := s.joins.nested
				want := []uint64{262904, 263664}[i]
				if a.data != ([2]uint64{want, want}) || s.used-p.base[i+1] != 2*want+a.control[0]+a.control[1] ||
					a.control[0] == 0 || a.control[1] == 0 || a.lengths.used != 0 || a.incoming != 0 ||
					s.outputHeldLocked() != 0 || s.joins.selected != 0 || !s.solventNested() {
					t.Fatalf("level %d data %v controls %v actual %d incoming %d", i, a.data, a.control, s.used-p.base[i+1], a.incoming)
				}
				t.Logf("parent %d each way %d CREDIT %v actual %d", i+1, want, a.control, s.used-p.base[i+1])
			}
			p.r.ReleaseJoined()
			p.r.Release()
			if p.q.used != 3588208 || p.interior.joins.live != 3878418 || p.entry.joins.live != 5060124 {
				t.Fatal("sibling cover", p.q.used)
			}
			f, err := p.neighbor.SelectSend(65536)
			requireCover(t, err)
			requireCover(t, f.Cancel())
		}
	})
}

type nestedGate struct {
	net.Conn
	entered, resume chan struct{}
	fail            bool
	skip            int
}

func (g *nestedGate) Write(body []byte) (int, error) {
	if g.skip > 0 {
		g.skip--
		return g.Conn.Write(body)
	}
	if g.entered != nil {
		close(g.entered)
		g.entered = nil
		<-g.resume
		if g.fail {
			_, err := g.Conn.Write(body[:3])
			return 3, errors.Join(io.ErrShortWrite, err)
		}
	}
	return g.Conn.Write(body)
}

// Pause only the peer's next Read after it has accepted an Entry header.
// The writer remains the real, deadline-sensitive pipe. Never reopen the
// reader to make the operation or its physical join complete.
type nestedPausedReader struct {
	net.Conn
	pause           bool
	blocked, resume chan struct{}
}

func (c *nestedPausedReader) Read(b []byte) (int, error) {
	if c.pause {
		c.pause = false
		close(c.blocked)
		<-c.resume
	}
	return c.Conn.Read(b)
}

func blockedNestedSides(t *testing.T, sender int) (*physicalSide, *physicalSide, <-chan struct{}) {
	t.Helper()
	c := &nestedPausedReader{blocked: make(chan struct{}), resume: make(chan struct{})}
	sides := nestedSidesAt(t, 1-sender, func(peer net.Conn) net.Conn { c.Conn = peer; return c })
	t.Cleanup(func() { close(c.resume) })
	// Both readers are already inside the pipe waiting for a header.
	synctest.Wait()
	c.pause = true
	return sides[sender], sides[1-sender], c.blocked
}

func checkNestedReturn(t *testing.T, p *physicalSide) {
	t.Helper()
	p.r.ReleaseJoined()
	p.r.ReleaseJoined()
	synctest.Wait()
	if p.q.used != 3588208 || p.interior.joins.live != 3878418 || p.entry.joins.live != 5060124 ||
		p.entry.outputHeldLocked() != 0 || p.interior.outputHeldLocked() != 0 ||
		p.r.flow[0].active != nil || p.r.flow[0].position != 0 || p.r.flow[1].position != 0 {
		t.Fatal("wrong settlement or sibling coverage", p.q.used, p.interior.joins.live, p.entry.joins.live)
	}
}

func nestedSynctest(t *testing.T, name string, run func(*testing.T)) {
	t.Helper()
	t.Run(name, func(t *testing.T) { synctest.Test(t, run) })
}

func TestJoinLimitNestedBlockedData(t *testing.T) {
	for sender := range 2 {
		for _, cancel := range []bool{false, true} {
			for _, size := range []int{1, 65536} {
				nestedSynctest(t, fmt.Sprintf("sender%d/%d/cancel%t", sender, size, cancel), func(t *testing.T) {
					p, _, blocked := blockedNestedSides(t, sender)
					done := make(chan error, 1)
					go func() { done <- p.r.WriteNested(make([]byte, size)) }()
					<-blocked
					synctest.Wait()
					if !p.entry.writing || !p.interior.writing || p.q.used != 3977632 || p.r.flow[0].active == nil {
						t.Fatal("missing active writers")
					}
					start := time.Now()
					if cancel {
						p.cancel()
					} else {
						p.r.Release()
					}
					err := <-done
					elapsed := time.Since(start)
					t.Logf("DATA sender=%d size=%d cancel=%t elapsed=%v", sender, size, cancel, elapsed)
					checkNestedReturn(t, p)
					if !errors.Is(err, os.ErrDeadlineExceeded) || cancel && !errors.Is(err, context.Canceled) || !errors.Is(p.child.physicalErr, os.ErrDeadlineExceeded) {
						t.Errorf("lost cause: %v, Entry %v", err, p.child.physicalErr)
					}
					want := joinAmounts{17, 55, 93}
					if size == 65536 {
						want = joinAmounts{65552, 16294, 16332}
					}
					if got := (joinAmounts{p.base[0] - p.r.gross, p.interior.used - p.base[1], p.entry.used - p.base[2]}); got != want {
						t.Errorf("charges %v want %v", got, want)
					}
					if elapsed != 0 {
						t.Errorf("DATA interruption took %v", elapsed)
					}
				})
			}
		}
	}
}

func TestJoinLimitNestedBlockedCredit(t *testing.T) {
	for sender := range 2 {
		for _, mode := range []string{"release", "earlier", "cancel"} {
			nestedSynctest(t, fmt.Sprintf("sender%d/%s", sender, mode), func(t *testing.T) {
				p, peer, blocked := blockedNestedSides(t, sender)
				want := time.Second
				if mode == "earlier" {
					want = 250 * time.Millisecond
					requireCover(t, p.child.Bound(time.Now().Add(want)))
				}
				requireCover(t, peer.r.WriteNested(make([]byte, 33000)))
				<-blocked
				synctest.Wait()
				if p.child.creditDone == nil || p.entry.joins.nested.control[0] != 20 || !p.entry.activeControl || p.entry.active != p.child {
					t.Fatal("missing selected CREDIT")
				}
				start := time.Now()
				readEnd := p.child.readEnd
				var joined <-chan struct{}
				if mode == "cancel" {
					// No payload ticket or Release can drive this interruption.
					joined = p.child.creditDone
					p.cancel()
				} else {
					done := make(chan struct{})
					joined = done
					go func() { p.r.ReleaseJoined(); close(done) }()
				}
				synctest.Wait()
				p.r.lock()
				p.q.mu.Lock()
				if p.r.released || p.q.used != 3977632 || p.entry.stopped || p.child.closed || !p.child.readEnd.Equal(readEnd) {
					t.Error("early release or shared read interruption")
				}
				p.q.mu.Unlock()
				p.r.unlock()
				if mode != "cancel" {
					time.Sleep(want / 2)
					p.r.Release()
				}
				<-joined
				elapsed := time.Since(start)
				t.Logf("CREDIT sender=%d mode=%s elapsed=%v", sender, mode, elapsed)
				checkNestedReturn(t, p)
				if p.entry.used-p.base[2] != 33264 || p.interior.used-p.base[1] != 33130 || p.base[0] != p.r.gross {
					t.Error("credit charges", p.entry.used-p.base[2], p.interior.used-p.base[1])
				}
				if !errors.Is(p.child.creditErr, os.ErrDeadlineExceeded) || !errors.Is(p.child.physicalErr, os.ErrDeadlineExceeded) {
					t.Errorf("lost CREDIT failure: %v, physical %v", p.child.creditErr, p.child.physicalErr)
				}
				if elapsed != want {
					t.Errorf("CREDIT interruption took %v want %v", elapsed, want)
				}
			})
		}
	}
}

type nestedDeadline struct {
	net.Conn
	failure          error
	applying, finish chan struct{}
}

func (c *nestedDeadline) SetWriteDeadline(end time.Time) error {
	if c.applying != nil && time.Until(end) <= time.Second {
		close(c.applying)
		<-c.finish
	}
	if c.failure != nil {
		return c.failure
	}
	return c.Conn.SetWriteDeadline(end)
}

func TestJoinLimitNestedUnstartedEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &nestedDeadline{}
		p := nestedSides(t, func(conn net.Conn) net.Conn { c.Conn = conn; return c })[0]
		c.failure = errors.New("deadline refused before Entry write")
		if err := p.r.WriteNested(make([]byte, 65536)); !errors.Is(err, c.failure) {
			t.Fatal("lost deadline failure", err)
		}
		synctest.Wait()
		if p.base[0]-p.r.gross != 65552 || p.interior.used-p.base[1] != 16294 || p.entry.used != p.base[2] || p.entry.outputHeldLocked() != 0 ||
			p.entry.availableLocked() != 0 || p.interior.availableLocked() != 0 || p.r.flow[0].position != 0 {
			t.Fatal("unstarted Entry debit")
		}
	})
}

func TestJoinLimitNestedPartialInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &nestedGate{fail: true}
		sides := nestedSides(t, func(c net.Conn) net.Conn { g.Conn = c; return g })
		p, peer := sides[0], sides[1]
		entered := make(chan struct{})
		g.skip, g.entered, g.resume = 1, entered, make(chan struct{})
		sent, read := make(chan error, 1), make(chan error, 1)
		dst := bytes.Repeat([]byte{17}, 65536)
		go func() { sent <- p.r.WriteNested(make([]byte, 65536)) }()
		go func() {
			n, err := peer.r.ReadNested(dst)
			if n != 0 {
				t.Error("partial input delivered")
			}
			read <- err
		}()
		<-entered
		synctest.Wait()
		if peer.interior.used-peer.base[1] != 16294 || peer.entry.used-peer.base[2] != 16332 || peer.r.gross != peer.base[0] || peer.r.flow[1].position != 0 {
			t.Fatal("first piece mischarged")
		}
		close(g.resume)
		if err := <-sent; !errors.Is(err, io.ErrShortWrite) {
			t.Fatal("sender", err)
		}
		if err := <-read; err == nil {
			t.Fatal("receiver accepted short input")
		}
		synctest.Wait()
		if p.interior.used-p.base[1] != 32588 || p.entry.used-p.base[2] != 32664 || p.base[0]-p.r.gross != 65552 || peer.r.gross != peer.base[0] ||
			peer.interior.used-peer.base[1] != 16294 || peer.entry.used-peer.base[2] != 16332 || peer.r.flow[1].position != 0 || !bytes.Equal(dst, bytes.Repeat([]byte{17}, 65536)) {
			t.Fatal("partial debit or exposure")
		}
	})
}

func TestJoinLimitNestedCreditReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &nestedGate{}
		sides := nestedSides(t, func(c net.Conn) net.Conn { g.Conn = c; return g })
		p, peer := sides[0], sides[1]
		entered := make(chan struct{})
		g.entered, g.resume = entered, make(chan struct{})
		requireCover(t, peer.r.WriteNested(make([]byte, 33000)))
		<-entered
		synctest.Wait()
		if p.child.creditDone == nil || p.entry.joins.nested.control[0] != 20 {
			t.Fatal("missing credit")
		}
		p.r.Release()
		synctest.Wait()
		if p.r.released || p.q.used != 3915952+61680 {
			t.Fatal("CREDIT still owns work", p.q.used)
		}
		close(g.resume)
		p.r.ReleaseJoined()
		if p.q.used != 3588208 || p.entry.used-p.base[2] != 33016+3*76+20 {
			t.Fatal("credit settlement", p.q.used, p.entry.used-p.base[2])
		}
	})
}

func TestJoinLimitNestedDeadlineJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &nestedGate{}
		d := &nestedDeadline{Conn: g, applying: make(chan struct{}), finish: make(chan struct{})}
		sides := nestedSides(t, func(c net.Conn) net.Conn { g.Conn = c; return d })
		p, peer := sides[0], sides[1]
		entered := make(chan struct{})
		g.entered, g.resume = entered, make(chan struct{})
		requireCover(t, peer.r.WriteNested(make([]byte, 33000)))
		<-entered
		p.r.Release()
		<-d.applying
		// A pending physical deadline must not hold either parent lock.
		ticket, err := p.neighbor.SelectSend(1)
		requireCover(t, err)
		requireCover(t, ticket.Cancel())
		close(g.resume)
		synctest.Wait()
		if p.child.creditDone != nil || p.r.released || p.q.used != 3977632 {
			t.Error("reservation did not outlive its deadline effect")
		}
		close(d.finish)
		checkNestedReturn(t, p)
		ticket, err = p.neighbor.SelectSend(65536)
		requireCover(t, err)
		requireCover(t, ticket.Cancel())
	})
}

func TestJoinLimitNestedPhysicalReturn(t *testing.T) {
	for _, fail := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			g := &nestedGate{fail: fail}
			p := nestedSides(t, func(c net.Conn) net.Conn { g.Conn = c; return g })[0]
			entered := make(chan struct{})
			g.entered, g.resume = entered, make(chan struct{})
			done, joined := make(chan error, 1), make(chan struct{})
			go func() { done <- p.r.WriteNested(make([]byte, 65536)) }()
			<-entered
			go func() { p.r.ReleaseJoined(); close(joined) }()
			synctest.Wait()
			if p.q.used != 3915952+61680 || p.r.released || p.interior.used-p.base[1] != 16294 || p.entry.used-p.base[2] != 16332 ||
				p.interior.availableLocked() != 0 || p.entry.availableLocked() != 0 {
				t.Fatal("premature return or double charge", p.q.used)
			}
			select {
			case <-joined:
				t.Fatal("early join")
			default:
			}
			ticket, err := p.neighbor.SelectSend(65536)
			requireCover(t, err)
			if p.interior.joins.selected != 65742 || p.entry.joins.selected != 65932 {
				t.Fatal("neighbor's selection")
			}
			requireCover(t, ticket.Cancel())
			close(g.resume)
			err = <-done
			if err == nil || fail && !errors.Is(err, io.ErrShortWrite) {
				t.Fatal("original failure", err)
			}
			<-joined
			synctest.Wait()
			p.r.ReleaseJoined()
			if p.q.used != 3588208 || p.r.flow[0].position != 0 || p.base[0]-p.r.gross != 65552 ||
				p.interior.used-p.base[1] != 16294 || p.entry.used-p.base[2] != 16332 ||
				p.interior.paidOutputHeld != 0 || p.entry.paidOutputHeld != 0 {
				t.Fatal("partial settlement", p.q.used)
			}
		})
	}
}

func TestJoinLimitNestedCoverage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sides := nestedSides(t, nil)
		p := sides[0]
		if p.neighbor.BindNested(p.stream) == nil || p.r.BindNested(sides[1].stream) == nil {
			t.Fatal("second or foreign binding")
		}
		if _, err := p.r.SelectSend(1); err == nil {
			t.Fatal("second debit path")
		}
		for i, v := range []*uint64{&p.r.gross, &p.interior.limit, &p.entry.limit} {
			old := *v
			if i == 0 {
				*v = p.r.held[0]
			}
			*v--
			if !errors.Is(p.r.WriteNested([]byte{1}), ErrJoinCapacity) {
				t.Fatal("uncovered write", i)
			}
			*v = old
			if (joinAmounts{p.r.gross, p.interior.used, p.entry.used}) != p.base || p.r.flow[0].active != nil {
				t.Fatal("partial selection", i)
			}
		}
		transferNested(t, p, sides[1], 1)
		if p.base[0]-p.r.gross != 17 || p.interior.used-p.base[1] != 55 || p.entry.used-p.base[2] != 93 {
			t.Fatal("minimum frame")
		}
	})
}

func TestJoinLimitNestedCancelBetweenRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := nestedSides(t, nil)[0]
		p.child.credit = 16316
		done := make(chan error, 1)
		go func() { done <- p.r.WriteNested(make([]byte, 65536)) }()
		synctest.Wait()
		if p.interior.writing || p.entry.writing || len(p.child.waiters) == 0 || p.interior.used-p.base[1] != 16294 || p.entry.used-p.base[2] != 16332 {
			t.Fatal("second piece took the writer")
		}
		p.cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		synctest.Wait()
		if p.r.flow[0].position != 0 || p.base[0]-p.r.gross != 65552 || p.interior.paidOutputHeld != 0 || p.entry.paidOutputHeld != 0 || p.interior.availableLocked() != 0 || p.entry.availableLocked() != 0 {
			t.Fatal("lost or doubled unstarted remainder")
		}
	})
}

func TestJoinLimitNestedCancelBeforeWrite(t *testing.T) {
	for _, outer := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			p := nestedSides(t, nil)[0]
			l := p.role
			if outer {
				l = p.child
				l.credit = 16315
			} else {
				l.credit = 16277
			}
			before := p.r.held
			done := make(chan error, 2)
			go func() { done <- p.r.WriteNested(make([]byte, 65536)) }()
			go func() {
				n, err := p.r.ReadNested(make([]byte, 65536))
				if n != 0 {
					t.Error("partial delivery")
				}
				done <- err
			}()
			synctest.Wait()
			if p.interior.joins.selected != 65742 || p.entry.joins.selected != 65932 || p.interior.writing || p.entry.writing || len(l.waiters) == 0 {
				t.Fatal("missing blocked selection")
			}
			p.cancel()
			for range 2 {
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatal("cancel", err)
				}
			}
			synctest.Wait()
			if p.r.held != before || (joinAmounts{p.r.gross, p.interior.used, p.entry.used}) != p.base || p.interior.joins.selected != 0 || p.entry.joins.selected != 0 {
				t.Fatal("unstarted debit")
			}
			p.r.ReleaseJoined()
			p.r.ReleaseJoined()
			if p.q.used != 3588208 {
				t.Fatal("wrong release", p.q.used)
			}
		})
	}
}

func TestJoinLimitNestedDuplex(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sides := nestedSides(t, nil)
		for _, n := range []int{16239, 16240, 16241, 65536} {
			body := [2][]byte{bytes.Repeat([]byte{19}, n), bytes.Repeat([]byte{21}, n)}
			done := make(chan error, 2)
			for i, p := range sides {
				go func() { done <- p.r.WriteNested(body[i]) }()
			}
			for range 2 {
				requireCover(t, <-done)
			}
			synctest.Wait()
			for i, p := range sides {
				if p.interior.joins.nested.data[1] == 0 || p.entry.joins.nested.data[1] == 0 {
					t.Fatal("missing input debit")
				}
				before := p.r.flow[1].position
				if p.r.flow[0].position != before+uint64(n+16) {
					t.Fatal("read ahead advanced C")
				}
				dst := make([]byte, 65536)
				got, err := p.r.ReadNested(dst)
				requireCover(t, err)
				if !bytes.Equal(dst[:got], body[1-i]) {
					t.Fatal("duplex body")
				}
			}
			synctest.Wait()
		}
	})
}

// Hold a non-paid nested output before physical completion. Causal payload
// and returned-CREDIT retirement become visible only after the lower write
// succeeds; refusal, error, partial output and cancellation retain them.
type nestedOutputWire struct {
	net.Conn
	mu              sync.Mutex
	mode            string
	armed           bool
	entered, resume chan struct{}
}

func (w *nestedOutputWire) arm(mode string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.mode, w.armed = mode, true
}

func (w *nestedOutputWire) SetWriteDeadline(end time.Time) error {
	w.mu.Lock()
	if w.armed && w.mode == "refused" {
		w.armed = false
		w.mu.Unlock()
		close(w.entered)
		<-w.resume
		return errors.New("deadline refused before nested output")
	}
	w.mu.Unlock()
	return w.Conn.SetWriteDeadline(end)
}

func (w *nestedOutputWire) Write(b []byte) (int, error) {
	w.mu.Lock()
	hold := w.armed && w.mode != "refused" && len(b) == nestedCreditWire+joinOverhead && b[6] == ardp.KindBytes
	if hold {
		w.armed = false
	}
	mode := w.mode
	w.mu.Unlock()
	if !hold {
		return w.Conn.Write(b)
	}
	close(w.entered)
	<-w.resume
	switch mode {
	case "error":
		return 0, errors.New("nested output error")
	case "partial":
		n, err := w.Conn.Write(b[:10])
		if err == nil && n == 10 {
			err = io.ErrShortWrite
		}
		return n, err
	case "success":
		return w.Conn.Write(b)
	case "canceled-success":
		return len(b), nil
	}
	return 0, errors.New("unknown nested output mode")
}

type nestedOutputState struct {
	live, held2               uint64
	payload2, payloadDispatch uint64
	credits2, creditsDispatch uint8
	control2, enclosed2, enc2 uint64
	pending                   bool
}

func nestedAccountStateLocked(p *physicalSide) nestedOutputState {
	s := nestedOutputState{live: p.entry.joins.live, pending: p.entry.joins.pendingNestedOutput.valid}
	if a := p.entry.joins.nested; a != nil {
		s.held2, s.payload2, s.credits2 = a.owner.held[2], a.payload[0], a.credits[1].count
		s.control2, s.enclosed2, s.enc2 = a.control[0], a.enclosed[0], a.enc[0]
	}
	if m := p.entry.joins.dispatch; m != nil {
		s.payloadDispatch, s.creditsDispatch = m.payload[0], m.credits[1].count
	}
	return s
}

func nestedOutputStateOf(p *physicalSide) nestedOutputState {
	p.entry.mu.Lock()
	defer p.entry.mu.Unlock()
	return nestedAccountStateLocked(p)
}

func seedNestedOutput(t *testing.T, p *physicalSide, siblings bool) nestedOutputState {
	t.Helper()
	p.interior.mu.Lock()
	p.interior.limit += 1 << 16
	p.interior.mu.Unlock()
	p.entry.mu.Lock()
	defer p.entry.mu.Unlock()
	p.entry.limit += 1 << 16
	if a := p.entry.joins.nested; a == nil || !a.credits[1].push(20) {
		t.Fatal("nested credit seed")
	} else {
		a.credits[1].floor = 0
	}
	if siblings {
		m := p.entry.joins.dispatch
		if m == nil || !m.credits[1].push(20) {
			t.Fatal("dispatch credit seed")
		} else {
			m.credits[1].floor = 0
		}
	}
	return nestedAccountStateLocked(p)
}

func TestJoinLimitNestedOutputCommit(t *testing.T) {
	for _, siblings := range []bool{false, true} {
		for _, mode := range []string{"refused", "error", "partial", "success", "canceled-success"} {
			nestedSynctest(t, fmt.Sprintf("siblings=%t/%s", siblings, mode), func(t *testing.T) {
				w := &nestedOutputWire{entered: make(chan struct{}), resume: make(chan struct{})}
				unblock := sync.OnceFunc(func() { close(w.resume) })
				defer unblock()
				ends := nestedFixture(t, 0, func(c net.Conn) net.Conn { w.Conn = c; return w }, siblings)
				p := ends[0]
				base := seedNestedOutput(t, p, siblings)
				w.arm(mode)
				written := make(chan error, 1)
				go func() {
					written <- writeConsumedCredit(p.interior, p.role, ardp.Frame{Kind: ardp.KindCredit, Lane: p.role.id, Body: binary.BigEndian.AppendUint32(nil, 1)}, false)
				}()
				<-w.entered
				synctest.Wait()
				during := nestedOutputStateOf(p)
				if !during.pending || during.payload2 != 0 || during.payloadDispatch != 0 ||
					during.credits2 != 1 || siblings && during.creditsDispatch != 1 ||
					during.control2 != nestedCreditWire+joinOverhead || during.enclosed2 != nestedCreditWire+joinOverhead ||
					during.enc2 != nestedCreditWire+joinOverhead || during.live != base.live-(nestedCreditWire+joinOverhead) {
					t.Fatalf("pending causal state %+v base %+v", during, base)
				}
				if mode == "canceled-success" {
					p.cancel()
				}
				unblock()
				err := <-written
				synctest.Wait()
				after := nestedOutputStateOf(p)
				if after.pending {
					t.Fatal("pending nested output survived its physical return")
				}
				if mode == "success" {
					if err != nil {
						t.Fatal("successful nested output", err)
					}
					wantLive := base.live - (nestedCreditWire + joinOverhead) + 20
					wantDispatch := uint64(0)
					if siblings {
						wantLive += 20
						wantDispatch = 42
					}
					if after.payload2 != 42 || after.payloadDispatch != wantDispatch || after.credits2 != 0 ||
						siblings && after.creditsDispatch != 0 || after.live != wantLive ||
						after.held2 != base.held2-(nestedCreditWire+joinOverhead)+20 {
						t.Fatalf("successful causal commit %+v base %+v", after, base)
					}
					return
				}
				if mode != "canceled-success" && err == nil {
					t.Fatal("failed nested output returned no error")
				}
				if mode == "canceled-success" && err != nil {
					t.Fatalf("canceled successful nested output returned %v", err)
				}
				if after.payload2 != 0 || after.payloadDispatch != 0 || after.credits2 != 1 || siblings && after.creditsDispatch != 1 {
					t.Fatalf("%s released causal state %+v base %+v", mode, after, base)
				}
				wantLive := base.live - (nestedCreditWire + joinOverhead)
				wantHeld := base.held2 - (nestedCreditWire + joinOverhead)
				if mode == "refused" {
					wantLive, wantHeld = base.live, base.held2
				} else if mode == "canceled-success" && after.live == base.live {
					t.Fatal("canceled nested output restored coverage")
				}
				if after.live != wantLive || after.held2 != wantHeld {
					t.Fatalf("%s live/held %d/%d want %d/%d", mode, after.live, after.held2, wantLive, wantHeld)
				}
				if mode == "refused" && (after.control2 != 0 || after.enclosed2 != 0 || after.enc2 != 0) {
					t.Fatalf("refused nested output did not roll back charges %+v", after)
				}
			})
		}
	}
}

func TestJoinLimitNestedCreditOtherDeadline(t *testing.T) {
	for _, entryBlocked := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			p := nestedSides(t, nil)[0]
			blocked, other := p.role, p.child
			if entryBlocked {
				blocked, other = other, blocked
			}
			p.r.lock()
			blocked.credit = 0
			p.r.unlock()
			done := make(chan error, 1)
			go func() { done <- p.r.waitNestedCredit(p.role, 17) }()
			synctest.Wait()
			start := time.Now()
			requireCover(t, other.SetWriteDeadline(start.Add(time.Millisecond)))
			if err := <-done; !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(start) != time.Millisecond {
				t.Fatal("missed tighter deadline on funded lane", entryBlocked, err, time.Since(start))
			}
		})
	}
}
