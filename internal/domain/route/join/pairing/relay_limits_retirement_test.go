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
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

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
			l.receipt.Charged, l.err = p.ServeLimited(t.Context(), local, hello, 32<<20, func() error { return nil }, capacity, nil, nil)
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
				if len(trace.observed()) != 0 || len(b) != 0 || s.used != 21129 || s.transfer.cover.Position[0] != 0 {
					t.Fatal("output after stop", len(trace.observed()), len(b), s.used, err)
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

func TestJoinLimitReadyGrantPrecedesOppositeBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, remote := net.Pipe()
		defer remote.Close()
		defer local.Close()
		p := &joinPair{owner: NewPairing(nil), stopped: make(chan struct{})}
		for i := range p.sides {
			p.sides[i] = &joinSide{pair: p, ctx: t.Context(), conn: local, limit: 32 << 20,
				hello: ardp.Hello{Deadline: time.Now().Add(time.Minute)},
				transfer: &limitRelay{grant: 262144, sendOffer: 262144, receiveOffer: 262144,
					cover: framing.JoinCover{End: [2]uint64{262144, 262144}, Protected: 60791}}}
		}
		s, peer := p.sides[0], p.sides[1]
		s.transfer.cover.Position[1], peer.transfer.cover.Position[0] = 131104, 131104
		s.transfer.cover.End[1], peer.transfer.cover.End[0] = 393248, 393248
		s.transfer.sendOffer, peer.transfer.receiveOffer = 393248, 393248
		raw, err := ardp.EncodeJoinFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte{1}})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- s.outputLimited(peer, raw) }()
		want := append(ardp.JoinFeedback(ardp.KindJoinGrant, 393248), raw...)
		got := make([]byte, len(want))
		if _, err := io.ReadFull(remote, got); err != nil || !bytes.Equal(got, want) {
			t.Fatal("ready grant held behind opposite BYTES", err)
		}
		if err := <-done; err != nil || s.used != uint64(len(want)) {
			t.Fatal("control or body settlement", s.used, err)
		}
	})
}

// The clean result has been delivered, while another original writer or
// observer seals the pair before the terminal path can take its owner lock.
func TestJoinTerminalRefusesASealBeforeTerminalAdmission(t *testing.T) {
	p := &joinPair{owner: NewPairing(nil), stopped: make(chan struct{})}
	for i := range p.sides {
		local, remote := net.Pipe()
		defer local.Close()
		defer remote.Close()
		p.sides[i] = &joinSide{pair: p, conn: local, ctx: t.Context(),
			hello: ardp.Hello{Deadline: time.Now().Add(time.Minute)}}
	}
	completed := make(chan joinPumpResult)
	finished := make(chan struct{})
	writes := 0
	p.owner.mu.Lock()
	go func() {
		p.finishRelay(p.sides, completed, func(*joinSide, byte) error {
			writes++
			return nil
		})
		close(finished)
	}()
	completed <- joinPumpResult{terminal: true}
	retired := errors.New("original JOIN authority lost")
	p.sealLocked(retired)
	p.owner.mu.Unlock()
	completed <- joinPumpResult{}
	<-finished
	if writes != 0 || !errors.Is(p.err, retired) {
		t.Fatal("retired pair tried to send a clean terminal or lost its refusal", writes, p.err)
	}
}
