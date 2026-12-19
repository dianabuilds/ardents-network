//go:build join_limits

package pairing

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// Observe actual wire calls. Gates stop a selected frame at its original
// position. They never inject credit, acknowledge data or run the pump.
type tracedLeg struct {
	net.Conn
	mu     sync.Mutex
	frames [][]byte
	hold   func([]byte)
}

func (c *tracedLeg) Write(b []byte) (int, error) {
	c.frames = append(c.frames, bytes.Clone(b))
	c.mu.Lock()
	hold := c.hold
	c.mu.Unlock()
	if hold != nil {
		hold(b)
	}
	return c.Conn.Write(b)
}

func (c *tracedLeg) kinds(kind byte) [][]byte {
	var out [][]byte
	for _, b := range c.frames {
		if b[6] == kind {
			out = append(out, b)
		}
	}
	return out
}

func (c *tracedLeg) cost() uint64 {
	var sum uint64
	for _, b := range c.frames {
		sum += uint64(len(b))
	}
	return sum
}

type limitLeg struct {
	holder, relay  *tracedLeg
	stream         *framing.LimitedJoin
	opened, joined chan struct{}
	cancel         context.CancelFunc
	cap            *InitialCapacity
	queue          *framing.Budget
	charged        uint64
	openErr, err   error
}

func limitPair(t *testing.T, allowance uint64) (*Pairing, *framing.Budget, [2]*limitLeg) {
	t.Helper()
	p := NewPairing(nil)
	q := framing.NewBudget(262208)
	var legs [2]*limitLeg
	for i := range legs {
		capacity, err := ReserveInitialCapacity(q, 32<<20)
		if err != nil {
			t.Fatal(err)
		}
		a, b := net.Pipe()
		l := &limitLeg{holder: &tracedLeg{Conn: a}, relay: &tracedLeg{Conn: b}, cap: capacity, queue: framing.NewBudget(327744), opened: make(chan struct{}), joined: make(chan struct{})}
		legs[i] = l
		ctx, cancel := context.WithCancel(t.Context())
		l.cancel = cancel
		t.Cleanup(func() { cancel(); capacity.Release() })
		req, err := ardp.DecodeInitialJoinRequest(initialRequest(i))
		if err != nil {
			t.Fatal(err)
		}
		hello := ardp.Hello{Purpose: ardp.PurposeDataJoin, ProfileDigest: [32]byte{3}, Deadline: time.Now().Add(time.Minute)}
		check := func() error { return nil }
		go func() {
			defer close(l.joined)
			l.charged, l.err = p.ServeLimited(ctx, l.relay, hello, allowance, check, capacity, nil)
		}()
		go func() {
			defer close(l.opened)
			l.stream, l.openErr = framing.OpenLimitedJoin(ctx, l.holder, req, hello.Deadline, allowance, check, l.queue)
		}()
	}
	for i, l := range legs {
		<-l.opened
		if l.openErr != nil {
			t.Fatal(l.openErr)
		}
		if !bytes.Equal(l.holder.frames[0][16:], initialRequest(i)) {
			t.Fatal("operation")
		}
	}
	synctest.Wait()
	return p, q, legs
}

func transferBody(t *testing.T, x, y *limitLeg, n int) {
	t.Helper()
	want := bytes.Repeat([]byte{byte(n + len(x.holder.frames))}, n)
	if m, err := x.stream.Write(want); m != n || err != nil {
		t.Fatal(m, err)
	}
	got := make([]byte, n)
	if _, err := io.ReadFull(y.stream, got); err != nil || !bytes.Equal(want, got) {
		t.Fatal("delivery", err)
	}
	synctest.Wait()
}

func finishLimits(t *testing.T, p *Pairing, q *framing.Budget, legs [2]*limitLeg) {
	t.Helper()
	for _, l := range legs {
		if err := l.stream.CloseWrite(); err != nil {
			t.Fatal("EOF", err)
		}
	}
	for _, l := range legs {
		if _, err := l.stream.Read(make([]byte, 1)); err != io.EOF {
			t.Fatal("missing EOF", err)
		}
	}
	synctest.Wait()
	if err := legs[0].stream.Finish(); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal("terminal", err)
	}
	for _, l := range legs {
		<-l.joined
		used, err := l.stream.Wait()
		want := 617 + l.holder.cost() + l.relay.cost()
		if l.err != nil || !errors.Is(err, io.EOF) || used != want || l.charged != want {
			t.Fatal("final accounts", used, l.charged, want, l.err, err)
		}
		l.cap.Release()
		assertInitialBudget(t, l.queue, 327744)
	}
	if len(p.entries) != 0 {
		t.Fatal("pair retained")
	}
	assertInitialBudget(t, q, 262208)
}

func gateOffers(c *tracedLeg, kind byte, gates ...chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hold = func(b []byte) {
		if b[6] != kind || len(gates) == 0 {
			return
		}
		ch := gates[0]
		gates = gates[1:]
		<-ch
	}
}

func TestJoinLimitLateGrant(t *testing.T) {
	for sender := range 2 {
		t.Run(fmt.Sprint(sender), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, q, legs := limitPair(t, 32<<20)
				x, y := legs[sender], legs[1-sender]
				offer, later, grant := make(chan struct{}), make(chan struct{}), make(chan struct{})
				gateOffers(y.holder, 14, offer, later)
				gateOffers(x.relay, 15, grant)
				pair := p.entries[[32]byte{4}]
				in, out := pair.sides[sender], pair.sides[1-sender]
				for i, n := range []int{65536, 65536, 65536, 65472} {
					transferBody(t, x, y, n)
					pos := []uint64{65552, 131104, 196656, 262144}[i]
					if in.transfer.cover.Position != [2]uint64{0, pos} || out.transfer.cover.Position != [2]uint64{pos, 0} ||
						in.transfer.grant != 262144 || len(x.holder.kinds(16)) != 0 {
						t.Fatal("frontier", i)
					}
					if i == 1 {
						if len(x.holder.kinds(14)) != 1 || len(y.holder.kinds(14)) != 1 ||
							!bytes.Equal(x.holder.kinds(14)[0], []byte("ARDP\x00\x03\x0e\x00\x00\x00\x00\x01\x00\x00\x00\x10\x00\x00\x00\x00\x00\x06\x00\x20\x00\x00\x00\x00\x00\x04\x00\x00")) ||
							binary.BigEndian.Uint64(y.holder.kinds(14)[0][24:]) != 393248 {
							t.Fatal("first offers")
						}
					}
				}
				want := bytes.Repeat([]byte{87}, 131072)
				done := make(chan error, 1)
				go func() {
					n, err := x.stream.Write(want)
					if n != len(want) {
						err = errors.Join(err, io.ErrShortWrite)
					}
					done <- err
				}()
				assertWaiting := func() {
					t.Helper()
					synctest.Wait()
					select {
					case err := <-done:
						t.Fatal("early write", err)
					default:
					}
					if len(x.holder.kinds(6)) != 4 || len(y.holder.kinds(6)) != 0 || len(x.holder.kinds(16)) != 1 || len(y.relay.kinds(16)) != 1 ||
						!bytes.Equal(x.holder.kinds(16)[0], []byte("ARDP\x00\x03\x10\x00\x00\x00\x00\x01\x00\x00\x00\x00")) ||
						!bytes.Equal(x.holder.kinds(16)[0], y.relay.kinds(16)[0]) {
						t.Fatal("demand or early data")
					}
				}
				assertWaiting()
				if len(x.relay.kinds(15)) != 0 || !in.transfer.requested || !in.transfer.relayed {
					t.Fatal("before receive offer")
				}
				close(offer)
				assertWaiting()
				if len(x.relay.kinds(15)) != 1 || !bytes.Equal(x.relay.kinds(15)[0], []byte("ARDP\x00\x03\x0f\x00\x00\x00\x00\x01\x00\x00\x00\x08\x00\x00\x00\x00\x00\x06\x00\x20")) {
					t.Fatal("grant")
				}
				close(grant)
				got := make([]byte, len(want))
				if _, err := io.ReadFull(y.stream, got); err != nil || !bytes.Equal(got, want) {
					t.Fatal(err)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				var sizes []int
				for i, b := range x.holder.kinds(6) {
					if !bytes.Equal(b, y.relay.kinds(6)[i]) {
						t.Fatal("relay changed BYTES")
					}
					sizes = append(sizes, len(b)-16)
				}
				if !slices.Equal(sizes, []int{65536, 65536, 65536, 65472, 65536, 65536}) ||
					len(x.holder.kinds(16)) != 1 || len(x.relay.kinds(15)) != 1 || in.transfer.cover.Position[1] != 393248 ||
					out.transfer.cover.Position[0] != 393248 || in.transfer.grant != 393248 || len(y.holder.kinds(6)) != 0 {
					t.Fatal("late grant", sizes)
				}
				close(later)
				synctest.Wait()
				finishLimits(t, p, q, legs)
			})
		})
	}
}

func TestJoinLimitLateDuplex(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Both send offers restore H after three total frames. After
		// four, gross is below M. Receive offers now require demand.
		p, q, legs := limitPair(t, 856129)
		for i, l := range legs {
			transferBody(t, l, legs[1-i], 65536)
		}
		second := make(chan struct{})
		offers := make(chan struct{}, 2)
		for _, l := range legs {
			gateOffers(l.relay, 6, second)
			l.holder.mu.Lock()
			l.holder.hold = func(b []byte) {
				if b[6] == 14 && binary.BigEndian.Uint64(b[24:]) == 262144 {
					offers <- struct{}{}
				}
			}
			l.holder.mu.Unlock()
		}
		for _, l := range legs {
			if n, err := l.stream.Write(make([]byte, 65536)); n != 65536 || err != nil {
				t.Fatal(n, err)
			}
		}
		<-offers
		<-offers
		close(second)
		for _, l := range legs {
			if _, err := io.ReadFull(l.stream, make([]byte, 65536)); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		for _, size := range []int{65536, 65472} {
			for i, l := range legs {
				transferBody(t, l, legs[1-i], size)
			}
		}
		var writes [2]chan error
		grant := make(chan struct{})
		demands := make(chan struct{})
		for _, l := range legs {
			l.relay.mu.Lock()
			l.relay.hold = func(b []byte) {
				switch b[6] {
				case 16:
					<-demands
				case 15:
					<-grant
				}
			}
			l.relay.mu.Unlock()
		}
		for i, l := range legs {
			writes[i] = make(chan error, 1)
			go func() { _, err := l.stream.Write([]byte{byte(i + 1)}); writes[i] <- err }()
		}
		synctest.Wait()
		close(demands)
		synctest.Wait()
		for i, l := range legs {
			if len(l.holder.kinds(16)) != 1 || len(l.relay.kinds(16)) != 1 || len(l.relay.kinds(15)) != 1 || len(l.holder.kinds(6)) != 4 {
				t.Fatal("each writer must wait", i, len(l.holder.kinds(16)), len(l.relay.kinds(16)), len(l.relay.kinds(15)))
			}
			if g := binary.BigEndian.Uint64(l.relay.kinds(15)[0][16:]); g != 262144+835000-585079-131104 {
				t.Fatal("partial intersection", g)
			}
		}
		close(grant)
		for i, l := range legs {
			var b [1]byte
			if _, err := io.ReadFull(l.stream, b[:]); err != nil || b[0] != byte(2-i) {
				t.Fatal("duplex", b, err)
			}
			if err := <-writes[i]; err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		finishLimits(t, p, q, legs)
	})
}

func TestJoinLimitLateCancel(t *testing.T) {
	for _, expire := range []bool{false, true} {
		t.Run(fmt.Sprint(expire), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, q, legs := limitPair(t, 32<<20)
				x, y := legs[0], legs[1]
				// Retain an actual selected grant beyond the original stop.
				offer, grant := make(chan struct{}), make(chan struct{})
				gateOffers(y.holder, 14, offer)
				gateOffers(x.relay, 15, grant)
				for _, n := range []int{65536, 65536, 65536, 65472} {
					transferBody(t, x, y, n)
				}
				done := make(chan error, 1)
				go func() { _, err := x.stream.Write([]byte{1}); done <- err }()
				synctest.Wait()
				close(offer)
				synctest.Wait()
				if len(x.relay.kinds(15)) != 1 {
					t.Fatal("no grant")
				}
				for _, l := range legs {
					l.cap.Release()
					l.cap.Release()
				}
				if expire {
					time.Sleep(time.Minute)
				} else {
					x.cancel()
				}
				if err := <-done; err == nil {
					t.Fatal("resumed after stop")
				}
				synctest.Wait()
				assertInitialBudget(t, q, 0)
				pair := p.entries[[32]byte{4}]
				if pair == nil || !pair.sealed || pair.sides[0].transfer.cover.Protected == 0 || pair.sides[0].used != 21129+262144+32+16+24 {
					t.Fatal("early release or charge lost")
				}
				close(grant)
				for _, l := range legs {
					<-l.joined
					if l.err == nil {
						t.Fatal("late success")
					}
					if _, err := l.stream.Wait(); err == nil {
						t.Fatal("missing holder failure")
					}
					assertInitialBudget(t, l.queue, 327744)
				}
				if len(x.holder.kinds(6)) != 4 || x.charged != 21129+262144+32+16+24 || len(p.entries) != 0 {
					t.Fatal("late grant changed outcome")
				}
				assertInitialBudget(t, q, 262208)
			})
		})
	}
}

// Keep the receiving owners and their actual streams. Tests may supply
// the exact lower connection or delay consumption of either RESULT.
func limitedPeers(t *testing.T, wrap func(net.Conn, net.Conn) (net.Conn, net.Conn)) (*Pairing, *framing.Budget, [2]*initialPeer) {
	t.Helper()
	p := NewPairing(nil)
	q := framing.NewBudget(262208)
	var legs [2]*initialPeer
	for i := range legs {
		local, remote := net.Pipe()
		if i == 0 && wrap != nil {
			local, remote = wrap(local, remote)
		}
		t.Cleanup(func() { _ = remote.Close() })
		capacity, err := ReserveInitialCapacity(q, 32<<20)
		if err != nil {
			t.Fatal(err)
		}
		l := &initialPeer{conn: remote, cap: capacity, done: make(chan struct{})}
		legs[i] = l
		go func() {
			defer close(l.done)
			hello := ardp.Hello{Purpose: ardp.PurposeDataJoin, ProfileDigest: [32]byte{3}, Deadline: time.Now().Add(time.Minute)}
			l.receipt.Charged, l.err = p.ServeLimited(t.Context(), local, hello, 32<<20, func() error { return nil }, capacity, nil)
		}()
		if err := ardp.WriteFrame(remote, ardp.Frame{Kind: 10, Lane: 1, Body: initialRequest(i)}); err != nil {
			t.Fatal(err)
		}
	}
	return p, q, legs
}

// Drive crossing, duplicate and inconsistent reports from wire peers.
// This harness does not implement a holder, choose its limits or relay data.
func TestJoinLimitLateIntersection(t *testing.T) {
	for sender := range 2 {
		for _, first := range []bool{false, true} {
			t.Run(fmt.Sprint(sender, first), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					p, q, legs := limitedPeers(t, nil)
					x, y := legs[sender].conn, legs[1-sender].conn
					readInitial(t, legs[sender], sender, true)
					pair := p.entries[[32]byte{4}]
					// First BYTES cannot be consumed after just one success.
					done := make(chan error, 1)
					frame := func(n int) {
						raw, err := ardp.EncodeJoinFrame(ardp.Frame{Kind: 6, Lane: 1, Body: make([]byte, n)})
						if err != nil {
							t.Fatal(err)
						}
						go func() { _, err := x.Write(raw); done <- err }()
					}
					frame(65536)
					synctest.Wait()
					select {
					case <-done:
						t.Fatal("read before second RESULT")
					default:
					}
					readInitial(t, legs[1-sender], 1-sender, true)
					for i, n := range []int{65536, 65536, 65536, 65472} {
						if i != 0 {
							frame(n)
						}
						if _, err := io.ReadFull(y, make([]byte, n+16)); err != nil {
							t.Fatal(err)
						}
						if err := <-done; err != nil {
							t.Fatal(err)
						}
					}
					send := func(c net.Conn, b []byte) {
						if _, err := c.Write(b); err != nil {
							t.Fatal(err)
						}
						synctest.Wait()
					}
					const pos = 262144
					offer := func(c net.Conn, a, b uint64) { send(c, ardp.JoinFeedback(14, a, b)) }
					if first {
						offer(x, pos+27, pos)
					}
					offer(y, pos, pos+1)
					send(x, ardp.JoinFeedback(16))
					raw := make([]byte, 16)
					if _, err := io.ReadFull(y, raw); err != nil || raw[6] != 16 {
						t.Fatal(err, raw)
					}
					offer(x, pos+27, pos)
					offer(y, pos, pos+1)
					send(x, ardp.JoinFeedback(16))
					synctest.Wait()
					in, out := pair.sides[sender], pair.sides[1-sender]
					if in.transfer.grant != pos || in.activeKind != 0 || out.activeKind != 0 || !in.transfer.relayed {
						t.Fatal("request reset on crossed update")
					}
					offer(y, pos, pos+28)
					g := make([]byte, 24)
					if _, err := io.ReadFull(x, g); err != nil || g[6] != 15 || binary.BigEndian.Uint64(g[16:]) != pos+27 {
						t.Fatal("minimum", err)
					}
					offer(y, pos, pos+28)
					send(x, ardp.JoinFeedback(16))
					want := uint64(21129 + pos + 32 + 3*16 + 24)
					if first {
						want += 32
					}
					if in.activeKind != 0 || out.activeKind != 0 || in.used != want || out.used != 21129+pos+4*32+16 {
						t.Fatal("duplicate or missed debit", in.used, out.used)
					}
					// Advance past both old ends. Neither a stale sender nor
					// a stale receiver may change the retained intersection.
					frame(1)
					if _, err := io.ReadFull(y, make([]byte, 17)); err != nil {
						t.Fatal(err)
					}
					if err := <-done; err != nil {
						t.Fatal(err)
					}
					offer(x, pos, pos)
					offer(y, pos, pos+1)
					if in.transfer.sendOffer != pos+27 || out.transfer.receiveOffer != pos+28 || in.transfer.grant != pos+27 ||
						in.activeKind != 0 || out.activeKind != 0 || in.used != want+17+32 || out.used != 21129+pos+5*32+16+17 {
						t.Fatal("dominated offer changed grant or generated feedback", in.used, out.used)
					}
					// A new send end crossed with a receive regression seals
					// both streams without another grant.
					send(y, []byte("ARDP\x00\x03\x06\x00\x00\x00\x00\x01\x00\x00\x00\x01x"))
					if _, err := io.ReadFull(x, make([]byte, 17)); err != nil {
						t.Fatal(err)
					}
					offer(y, pos+1, pos+27)
					for _, l := range legs {
						<-l.done
						if !errors.Is(l.err, errLimitedInput) {
							t.Fatal("crossed offer", l.err)
						}
						l.cap.Release()
					}
					assertInitialBudget(t, q, 262208)
				})
			})
		}
	}
}

// Isolate the admission point. Delay the second external observation
// while the output side changes. Keep the pump's result out of finishRelay
// until the competing writer returns, so dispatch cannot mask a late seal.
func TestJoinLimitLateAdmission(t *testing.T) {
	for _, event := range []string{"seal", "cancel", "refused", "observed", "unobserved"} {
		t.Run(event, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				local, remote := net.Pipe()
				defer remote.Close()
				defer local.Close()
				trace := &tracedLeg{Conn: local}
				p := &joinPair{owner: NewPairing(nil), stopped: make(chan struct{})}
				hello := ardp.Hello{Deadline: time.Now().Add(time.Minute)}
				s := &joinSide{pair: p, ctx: ctx, conn: trace, hello: hello, used: 21129, limit: 32 << 20}
				peer := &joinSide{pair: p, ctx: t.Context(), hello: hello}
				p.sides = [2]*joinSide{s, peer}
				peer.transfer = &limitRelay{wake: make(chan struct{}, 1)}
				s.transfer = &limitRelay{receiveOffer: 262144, cover: framing.JoinCover{End: [2]uint64{262144, 262144}, Protected: 60791}}
				refusal := errors.New("duty unavailable")
				changed, checking, resume := make(chan struct{}), make(chan struct{}), make(chan struct{})
				s.check = func() error {
					select {
					case <-changed:
						return refusal
					default:
						return nil
					}
				}
				peer.check = func() error {
					close(checking)
					<-resume
					if event == "refused" {
						return refusal
					}
					return nil
				}
				raw := []byte("ARDP\x00\x03\x06\x00\x00\x00\x00\x01\x00\x00\x00\x01x")
				done := make(chan error, 1)
				go func() { done <- s.outputLimited(peer, raw) }()
				<-checking
				switch event {
				case "seal":
					p.owner.mu.Lock()
					p.sealLocked(refusal)
					p.owner.mu.Unlock()
				case "cancel":
					cancel() // no AfterFunc or pair seal to rescue currentCaller
				case "unobserved", "observed":
					close(changed)
					if event == "observed" {
						read := make(chan joinPumpResult, 1)
						go func() { read <- s.pumpLimits(peer) }()
						if _, err := remote.Write(ardp.JoinFeedback(14, 262144, 262144)); err != nil {
							t.Fatal(err)
						}
						if r := <-read; !errors.Is(r.err, refusal) {
							t.Fatal("missing refusal", r.err)
						}
					}
				}
				got := make(chan []byte, 1)
				go func() { b, _ := io.ReadAll(remote); got <- b }()
				close(resume)
				err := <-done
				_ = local.Close()
				b := <-got
				if event != "cancel" && (!p.sealed || !errors.Is(p.err, refusal)) {
					t.Fatal("refusal escaped before seal", err, p.err)
				}
				if event == "unobserved" {
					// Only the post-I/O observation can see this change.
					if !errors.Is(err, refusal) || !bytes.Equal(b, raw) || s.used != 21129+17 || s.transfer.cover.Position[0] != 17 {
						t.Fatal("post-write observation", err, s.used, len(b))
					}
					return
				}
				if len(trace.frames) != 0 || len(b) != 0 || s.used != 21129 || s.transfer.cover.Position[0] != 0 {
					t.Fatal("output after stop", len(trace.frames), len(b), s.used, err)
				}
				if event == "cancel" && !errors.Is(err, context.Canceled) || event == "refused" && !errors.Is(err, refusal) {
					t.Fatal("lost refusal", err)
				}
			})
		})
	}
}

// Expire only the selected lower Lane write. Its actual attempt counters
// supply FrameOutput.Unstarted. Keep the physical close outstanding after
// settlement to inspect the original pair before reservation return.
type limitedLower struct {
	*framing.Lane
	kind                               byte
	selected, refuse, closing, release chan struct{}
}

func (c *limitedLower) NetConn() net.Conn { return c.Lane }
func (c *limitedLower) Write(b []byte) (int, error) {
	if b[6] == c.kind {
		close(c.selected)
		<-c.refuse
		if err := c.Lane.SetWriteDeadline(time.Now()); err != nil {
			return 0, err
		}
	}
	return c.Lane.Write(b)
}

func (c *limitedLower) Close() error {
	close(c.closing)
	<-c.release
	return c.Lane.Close()
}

func TestJoinLimitLateUnstartedRelay(t *testing.T) {
	for _, kind := range []byte{ardp.KindBytes, ardp.KindClose} {
		t.Run(fmt.Sprint(kind), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				nested := func(c net.Conn) *framing.Lane {
					parent, l, err := framing.PrepareJoined(t.Context(), c, time.Now().Add(time.Minute), 1<<20, nil, framing.NewBudget(1<<20))
					if err != nil {
						t.Fatal(err)
					}
					parent.Start()
					t.Cleanup(func() { _ = parent.Close() })
					return l
				}
				c := &limitedLower{kind: kind, selected: make(chan struct{}), refuse: make(chan struct{}), closing: make(chan struct{}), release: make(chan struct{})}
				p, q, legs := limitedPeers(t, func(local, remote net.Conn) (net.Conn, net.Conn) {
					c.Lane = nested(local)
					return c, nested(remote)
				})
				refuse, release := sync.OnceFunc(func() { close(c.refuse) }), sync.OnceFunc(func() { close(c.release) })
				defer refuse()
				defer release()
				for i, l := range legs {
					readInitial(t, l, i, true)
					l.cap.Release()
				}
				pair := p.entries[[32]byte{4}]
				s := pair.sides[0]
				if err := ardp.WriteFrame(legs[1].conn, ardp.Frame{Kind: kind, Lane: 1, Body: []byte{0}}); err != nil {
					t.Fatal(err)
				}
				<-c.selected
				p.mu.Lock()
				before, debit := s.transfer.cover, s.used
				p.mu.Unlock()
				if debit != 21129+17 || kind == ardp.KindBytes && before.Position[0] != 17 || kind == ardp.KindClose && before.Protected != 60791-17 {
					t.Fatal("missing selected debit", debit, before)
				}
				assertInitialBudget(t, q, 0)
				refuse()
				<-c.closing
				p.mu.Lock()
				after, debit, sealed := s.transfer.cover, s.used, pair.sealed
				p.mu.Unlock()
				if !sealed || debit != 21129 || after.Position != [2]uint64{} || after.End != [2]uint64{262144, 262144} || after.Protected != 60791 {
					t.Fatal("lost obligation", debit, after)
				}
				for _, l := range legs {
					if l.cap.take() {
						t.Fatal("reused claim")
					}
					select {
					case <-l.done:
						t.Fatal("returned before Close")
					default:
					}
				}
				assertInitialBudget(t, q, 0)
				release()
				for i, l := range legs {
					<-l.done
					if !errors.Is(l.err, os.ErrDeadlineExceeded) || l.receipt.Charged != uint64(21129+i*17) || l.cap.take() || pair.sides[i].transfer != nil {
						t.Fatal("joined accounting", i, l.receipt.Charged, l.err)
					}
				}
				if len(p.entries) != 0 {
					t.Fatal("pair retained")
				}
				assertInitialBudget(t, q, 262208)
			})
		})
	}
}
