//go:build join_limits

package channel

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// The pipes replace only the outer Carrier. Both role TLS layers run
// the normal Go handshake and retained record writer over real Sessions.
// Install local lanes directly for framing, with no presentation or RESULT.
type physicalSide struct {
	q               *Budget
	entry, interior *Session
	child, role     *Lane
	stream          *tls.Conn
	r, neighbor     *JoinReservation
	base            joinAmounts
	cancel          context.CancelFunc
}

func nestedSides(t *testing.T, wrap func(net.Conn) net.Conn) [2]*physicalSide {
	t.Helper()
	end := time.Now().Add(time.Minute)
	a, b := net.Pipe()
	if wrap != nil {
		a = wrap(a)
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
		p.neighbor, err = p.interior.ReserveJoin(t.Context(), t.Context(), p.entry, p.child, 32<<20, false)
		requireCover(t, err)
		p.role = lifecycleLane(t, p.interior, 1)
		p.role.openEmitted = true
		p.role.forwardingChild = true
		if !p.interior.borrowForwardingWindowLocked(p.role) {
			t.Fatal("Interior window")
		}
		p.interior.Start()
	}
	for _, p := range sides {
		requireCover(t, p.interior.announceForwardingCredit(p.role))
	}
	sides[0].stream, sides[1].stream = framingTLS(t, sides[0].role, sides[1].role, end)
	synctest.Wait()
	for _, p := range sides {
		p.base = joinAmounts{p.r.gross, p.interior.used, p.entry.used}
		// Both admissions just fit, with zero unpromised bytes.
		for _, s := range p.r.parents() {
			s.limit = s.used + s.joins.live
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
			for _, n := range []int{65536, 65536, 65536, 65472} {
				transferNested(t, p, other, n)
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
				if cap(a.receipts) != 15420-20 || a.data[1] != peer.data[0] || a.control[1] != peer.control[0] {
					t.Fatal("record count or unmatched physical charge", j, cap(a.receipts), a.control, peer.control)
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
					a.control[0] == 0 || a.control[1] == 0 || len(a.receipts) != 0 || a.incoming != 0 ||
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

type nestedDeadline struct {
	net.Conn
	failure error
}

func (c *nestedDeadline) SetWriteDeadline(end time.Time) error {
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
