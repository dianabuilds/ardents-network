//go:build join_limits

package pairing

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"sort"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

// Hold a real report at the Rendezvous reader and a real grant at its writer.
// The two independent directions and physical Session readers stay live.
type observedLeg struct {
	gateMu sync.Mutex
	net.Conn
	first, later, grant   chan struct{}
	in, out               [17]int
	sent, received        uint64
	firstGrant            uint64
	recordsIn, recordsOut int
	holdWrite             func([]byte)
}

func (l *observedLeg) gate(f func([]byte)) {
	l.gateMu.Lock()
	defer l.gateMu.Unlock()
	l.holdWrite = f
}

func (l *observedLeg) Read(b []byte) (int, error) {
	n, err := l.Conn.Read(b)
	l.received += uint64(n)
	if n == 16 && string(b[:4]) == "ARDP" {
		k := b[6]
		l.in[k]++
		l.recordsIn += (16 + int(binary.BigEndian.Uint32(b[12:])) + 16255) / 16256
		if k == 14 && l.first != nil {
			if l.in[k] == 1 {
				<-l.first
			} else {
				<-l.later
			}
		}
	}
	return n, err
}
func (l *observedLeg) Write(b []byte) (int, error) {
	k := b[6]
	l.out[k]++
	l.recordsOut += (len(b) + 16255) / 16256
	l.gateMu.Lock()
	hold := l.holdWrite
	l.gateMu.Unlock()
	if hold != nil {
		hold(b)
	}
	if k == 15 && l.out[k] == 1 {
		l.firstGrant = binary.BigEndian.Uint64(b[16:])
	}
	if k == 15 && l.grant != nil {
		<-l.grant
	}
	n, err := l.Conn.Write(b)
	l.sent += uint64(n)
	return n, err
}

type nestedLeg struct {
	wire          *observedLeg
	h             *channel.LimitedJoin
	totals        func() [2]uint64
	receipts      func() [2]parentFrames
	used          uint64
	cancel        context.CancelFunc
	checkNeighbor func()
	done          chan error
}

func startNestedPair(t *testing.T, allowance uint64, siblings bool) [2]*nestedLeg {
	t.Helper()
	pair := NewPairing(nil)
	q := channel.NewBudget(262208)
	end := time.Now().Add(time.Minute)
	var legs [2]*nestedLeg
	opened := make(chan error, 2)
	for i := range legs {
		local, budget, conn, totals, receipts, neighbor := nestedHolderPath(t, allowance, siblings)
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		l := &nestedLeg{cancel: cancel, checkNeighbor: neighbor, wire: &observedLeg{Conn: conn}, done: make(chan error, 1), totals: totals, receipts: receipts}
		legs[i] = l
		capacity, err := ReserveInitialCapacity(q, 32<<20)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(capacity.Release)
		req := ardp.JoinRequest{Side: byte(i + 1), Secret: [32]byte{4}, Context: [32]byte{5}, Nonce: [32]byte{byte(90 + i)}, Deadline: time.Now().Add(10 * time.Second).UTC().Truncate(time.Second)}
		hello := ardp.Hello{Purpose: ardp.PurposeDataJoin, ProfileDigest: [32]byte{3}, Deadline: end}
		check := func() error { return nil }
		go func() {
			var err error
			l.used, err = pair.ServeLimited(ctx, l.wire, hello, allowance, check, capacity, nil)
			l.done <- err
		}()
		go func() {
			var err error
			l.h, err = channel.OpenLimitedJoin(ctx, local, req, end, allowance, check, budget)
			opened <- err
		}()
	}
	for range 2 {
		if err := <-opened; err != nil {
			t.Fatal("setup", err)
		}
	}
	synctest.Wait()
	return legs
}

func TestJoinLimitNestedPairLateGrant(t *testing.T) {
	for sender := range 2 {
		t.Run(fmt.Sprint(sender), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				legs := startNestedPair(t, 32<<20, false)
				x, y := legs[sender], legs[1-sender]
				y.wire.first, y.wire.later, x.wire.grant = make(chan struct{}), make(chan struct{}), make(chan struct{})
				var base [2][2]uint64
				var initial [2][2]parentFrames
				for i, l := range legs {
					base[i] = l.totals()
					initial[i] = l.receipts()
					if base[i] != [2]uint64{20512 + 3*38, 20512 + 3*76} {
						t.Fatal("setup totals", base[i])
					}
				}
				for i, n := range []int{65536, 65536, 65536, 65472} {
					want := bytes.Repeat([]byte{byte(i + 1)}, n)
					if got, err := x.h.Write(want); got != n || err != nil {
						t.Fatal("write", i, got, err)
					}
					got := make([]byte, n)
					if _, err := io.ReadFull(y.h, got); err != nil || !bytes.Equal(want, got) {
						t.Fatal("read", i, err)
					}
					synctest.Wait()
				}
				done := make(chan error, 1)
				want := bytes.Repeat([]byte{33}, 131072)
				go func() {
					n, err := x.h.Write(want)
					if n != len(want) {
						err = errors.Join(err, io.ErrShortWrite)
					}
					done <- err
				}()
				synctest.Wait()
				if x.wire.in[6] != 4 || x.wire.in[16] != 1 || x.wire.out[15] != 0 || y.wire.in[6] != 0 || y.wire.out[16] != 1 {
					t.Fatal("blocked", x.wire.in, x.wire.out, y.wire.in, y.wire.out)
				}
				for i, l := range legs {
					totals := l.totals()
					for level, f := range l.receipts() {
						want := []uint64{262904, 263664}[level]
						for dir := range 2 {
							prev := initial[i][level]
							bytes := f.Data[dir] - prev.Data[dir]
							count := f.Pieces[dir] - prev.Pieces[dir]
							if dir == 0 && i == sender || dir == 1 && i != sender {
								if bytes != want || count != 20 {
									t.Fatal("actual data", i, level, dir, bytes, count)
								}
							} else if bytes != 0 || count != 0 {
								t.Fatal("reverse data", i, level, bytes, count)
							}
						}
						var delta uint64
						for d := range 2 {
							b := initial[i][level]
							delta += f.Data[d] - b.Data[d] + f.Other[d] - b.Other[d] + f.Terminal[d] - b.Terminal[d] + f.Credit[d] - b.Credit[d]
						}
						if totals[level]-base[i][level] != delta {
							t.Fatal("Session debit", i, level, totals, delta)
						}
						t.Logf("holder %d level %d data %d CREDIT %v", i, level+1, want, f.Credit)
					}
				}
				close(y.wire.first)
				synctest.Wait()
				if x.wire.out[15] != 1 || x.wire.firstGrant != 393248 || x.wire.in[6] != 4 {
					t.Fatal("in flight")
				}
				close(x.wire.grant)
				got := make([]byte, len(want))
				if _, err := io.ReadFull(y.h, got); err != nil || !bytes.Equal(got, want) {
					t.Fatal("late", err)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				close(y.wire.later)
				for _, l := range legs {
					if err := l.h.CloseWrite(); err != nil {
						t.Fatal(err)
					}
				}
				for _, l := range legs {
					if _, err := l.h.Read(got); err != io.EOF {
						t.Fatal("EOF", err)
					}
				}
				if err := x.h.Finish(); err != nil && !errors.Is(err, io.EOF) {
					t.Fatal("finish", err)
				}
				for _, l := range legs {
					err := <-l.done
					used, herr := l.h.Wait()
					if err != nil || !errors.Is(herr, io.EOF) || used != 617+l.wire.sent+l.wire.received || used != l.used {
						t.Fatal("joined", err, herr, used, l.used)
					}
				}
				synctest.Wait()
				for _, l := range legs {
					totals := l.totals()
					for level, observed := range l.receipts() {
						projected := l.wire.sent + l.wire.received + uint64((l.wire.recordsIn+l.wire.recordsOut)*(level+1)*38)
						controls := observed.Credit[0] + observed.Credit[1] + observed.Terminal[0] + observed.Terminal[1]
						actual := observed.Data[0] + observed.Data[1] + observed.Other[0] + observed.Other[1]
						if actual != projected || totals[level] != projected+controls {
							t.Fatal("whole path including 14–16 and termination", level, totals, observed, projected)
						}
					}
				}
			})
		})
	}
}

type parentFrames struct {
	Offers                  [2]int
	Data                    [2]uint64
	Pieces                  [2]int
	Credit, Terminal, Other [2]uint64
}

func (p parentFrames) since(base parentFrames) parentFrames {
	for d := range 2 {
		p.Data[d] -= base.Data[d]
		p.Pieces[d] -= base.Pieces[d]
		p.Credit[d] -= base.Credit[d]
		p.Terminal[d] -= base.Terminal[d]
		p.Other[d] -= base.Other[d]
		p.Offers[d] -= base.Offers[d]
	}
	return p
}

type testFrameDecoder struct {
	entry                         bool
	offers                        int
	header                        [16]byte
	have                          int
	left                          uint32
	data, credit, terminal, other uint64
	pieces                        int
}

// Observe complete ARDP frames on the peer's original Entry and Interior,
// including short header/body reads. Retain lengths only.
func (d *testFrameDecoder) observe(b []byte) {
	for len(b) > 0 {
		if d.have != len(d.header) {
			n := copy(d.header[d.have:], b)
			b = b[n:]
			d.have += n
			if d.have < len(d.header) {
				continue
			}
			d.left = binary.BigEndian.Uint32(d.header[12:])
		}
		n := min(len(b), int(d.left))
		b = b[n:]
		d.left -= uint32(n)
		if d.left != 0 {
			continue
		}
		size := 16 + uint64(binary.BigEndian.Uint32(d.header[12:]))
		if d.header[6] == 6 && size == 70 {
			d.offers++
		}
		switch {
		case d.header[6] == 6 && size > 200:
			d.data += size
			d.pieces++
		case d.header[6] == 7 || d.entry && d.header[6] == 6 && size == 58:
			d.credit += size
		case d.header[6] == 9 || d.entry && d.header[6] == 6 && size == 55:
			d.terminal += size
		default:
			d.other += size
		}
		d.have = 0
	}
}

type testParentWire struct {
	net.Conn
	frames [2]testFrameDecoder
}

func (c *testParentWire) NetConn() net.Conn { return c.Conn }
func (c *testParentWire) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.frames[0].observe(b[:n])
	return n, err
}
func (c *testParentWire) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.frames[1].observe(b[:n])
	return n, err
}
func (c *testParentWire) totals() (v parentFrames) {
	for i, d := range c.frames {
		v.Offers[i] = d.offers
		v.Data[i], v.Pieces[i], v.Credit[i], v.Terminal[i], v.Other[i] = d.data, d.pieces, d.credit, d.terminal, d.other
	}
	return
}

func nestedTLS(t *testing.T, al, bl net.Conn, end time.Time) (*tls.Conn, *tls.Conn) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: end, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, public, key)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the ordinary role reader, including its prepaid 16 KiB input.
	// The local experiment starts at admission and selects no serving edition.
	var server *tls.Conn
	accepted := make(chan error, 1)
	go func() {
		conn, err := roletls.AcceptRole(t.Context(), bl, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, end)
		server = conn
		accepted <- err
	}()
	var pinned [32]byte
	copy(pinned[:], public)
	secured, err := roletls.OpenRole(t.Context(), al, pinned, end)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-accepted; err != nil {
		t.Fatal(err)
	}
	return secured, server
}

func nestedHolderPath(t *testing.T, allowance uint64, siblings bool) (net.Conn, *channel.Budget, net.Conn, func() [2]uint64, func() [2]parentFrames, func()) {
	t.Helper()
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	left, right := net.Pipe()
	observed := [2]*testParentWire{nil, {Conn: right, frames: [2]testFrameDecoder{{entry: true}, {entry: true}}}}
	q, peerBudget := channel.NewBudget(4<<20), channel.NewBudget(4<<20)
	// Each peer's ordinary session reader emits the actual accepted Lane.
	parent := func(b *channel.Budget, wire net.Conn) (*channel.Session, chan *channel.Lane) {
		t.Helper()
		var in chan *channel.Lane
		handler := channel.Handlers{}
		if b == peerBudget {
			in = make(chan *channel.Lane, 1)
			handler.Open = func(ctx context.Context, l *channel.Lane, _ []byte) error { in <- l; <-ctx.Done(); return nil }
		}
		release, err := b.HoldControl()
		if err != nil {
			t.Fatal(err)
		}
		s := channel.Prepare(t.Context(), wire, end, 32<<20, nil, false, b, handler)
		window, err := b.ReserveForwardingReceive()
		if err == nil {
			err = s.UseForwardingReceive(window)
		}
		if err != nil {
			t.Fatal(err)
		}
		s.Start()
		t.Cleanup(func() { _ = s.Close(); release() })
		return s, in
	}
	target := ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Deadline: end, Purpose: uint8(ardp.PurposeForwarding)}
	entry, _ := parent(q, left)
	peerEntry, outer := parent(peerBudget, observed[1])
	child, err := entry.Open(t.Context(), t.Context(), ardp.EncodeOpen(target, false))
	if err != nil {
		t.Fatal("Entry OPEN", err)
	}
	a, b := nestedTLS(t, child, <-outer, end)
	interior, _ := parent(q, transport.Retain(a))
	observed[0] = &testParentWire{Conn: transport.Retain(b)}
	peerInterior, inner := parent(peerBudget, observed[0])
	target.Purpose = uint8(ardp.PurposeDataJoin)
	target.RecipientNodeID = [32]byte{2}
	res, err := interior.ReserveJoinTarget(t.Context(), t.Context(), entry, child, allowance, false, target)
	if err != nil {
		t.Fatal("reserve", err)
	}
	t.Cleanup(res.ReleaseJoined)
	var neighbor *channel.JoinReservation
	if siblings {
		target.RecipientNodeID = [32]byte{3}
		neighbor, err = interior.ReserveJoinTarget(t.Context(), t.Context(), entry, child, 32<<20, true, target)
		if err != nil {
			t.Fatal("reserve neighbor", err)
		}
		t.Cleanup(neighbor.ReleaseJoined)
	}
	role, err := res.OpenTarget()
	if err != nil {
		t.Fatal("Interior OPEN", err)
	}
	t.Cleanup(role.FinishDiscardInput)
	a, b = nestedTLS(t, role, <-inner, end)
	if err := role.BeginRole(); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	var checkNeighbor func()
	if siblings {
		l, err := neighbor.OpenTarget()
		if err != nil {
			t.Fatal("neighbor OPEN", err)
		}
		t.Cleanup(l.FinishDiscardInput)
		c, d := nestedTLS(t, l, <-inner, end)
		if err := l.BeginRole(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if err := res.BindNestedSiblings(a, neighbor, c); err != nil {
			t.Fatal("joint bind", err)
		}
		peer, err := transport.RetainBoundedTLS(d, 16256)
		if err != nil {
			t.Fatal(err)
		}
		checkNeighbor = func() {
			want := []byte("other live side")
			read := make(chan error, 1)
			go func() {
				got, err := ardp.ReadFrame(peer)
				if err == nil && !bytes.Equal(got.Body, want) {
					err = io.ErrUnexpectedEOF
				}
				read <- err
			}()
			// Let the ordinary peer lend its now available Forwarding window
			// before the surviving holder ever asks to write another frame.
			synctest.Wait()
			if !peerInterior.Live() || !peerEntry.Live() || !interior.Live() || !entry.Live() {
				t.Fatal("neighbor lost its parent after the first child joined")
			}
			if err := neighbor.WriteNested(want); err != nil {
				t.Fatal("neighbor write", err)
			}
			if err := <-read; err != nil {
				t.Fatal("neighbor read", err)
			}
		}
	} else if err = res.BindNested(a); err != nil {
		t.Fatal("bind", err)
	}
	remote, err := transport.RetainBoundedTLS(b, 16256)
	if err != nil {
		t.Fatal(err)
	}
	// Search the original session's published low-water witness only at
	// quiescent barriers, where selected output is zero.
	used := func(s *channel.Session) uint64 {
		return (32 << 20) + 1 - uint64(sort.Search((32<<20)+1, func(i int) bool { return !s.HasRemaining(uint64(i)) }))
	}
	base := [2]uint64{used(interior), used(entry)}
	initial := [2]parentFrames{observed[0].totals(), observed[1].totals()}
	return a, q, remote, func() [2]uint64 { return [2]uint64{used(interior) - base[0], used(entry) - base[1]} }, func() [2]parentFrames {
		return [2]parentFrames{observed[0].totals().since(initial[0]), observed[1].totals().since(initial[1])}
	}, checkNeighbor
}

func nestedBody(t *testing.T, x, y *nestedLeg, n int) {
	t.Helper()
	want := bytes.Repeat([]byte{byte(n + 9)}, n)
	if m, err := x.h.Write(want); m != n || err != nil {
		t.Fatal("write", m, err)
	}
	got := make([]byte, n)
	if _, err := io.ReadFull(y.h, got); err != nil || !bytes.Equal(want, got) {
		t.Fatal("read", err)
	}
	synctest.Wait()
}

func TestJoinLimitNestedPairCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		legs := startNestedPair(t, 32<<20, true)
		x, y := legs[0], legs[1]
		y.wire.first, x.wire.grant = make(chan struct{}), make(chan struct{})
		for _, n := range []int{65536, 65536, 65536, 65472} {
			nestedBody(t, x, y, n)
		}
		demand := make(chan error, 1)
		go func() { _, err := x.h.Write([]byte{7}); demand <- err }()
		synctest.Wait()
		close(y.wire.first)
		synctest.Wait()
		if x.wire.in[16] != 1 || x.wire.firstGrant != 393248 {
			t.Fatal("no selected grant")
		}
		x.cancel()
		if err := <-demand; err == nil {
			t.Fatal("resumed after stop")
		}
		select {
		case <-x.done:
			t.Fatal("joined before grant returned")
		default:
		}
		close(x.wire.grant)
		for _, l := range legs {
			if err := <-l.done; err == nil {
				t.Fatal("missing relay cancellation")
			}
			if _, err := l.h.Wait(); err == nil {
				t.Fatal("missing holder cancellation")
			}
			l.checkNeighbor()
		}
		if x.wire.in[6] != 4 {
			t.Fatal("late grant admitted data")
		}
	})
}

func TestJoinLimitNestedPairDuplex(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		legs := startNestedPair(t, 856129, false)
		for i, l := range legs {
			nestedBody(t, l, legs[1-i], 65536)
		}
		second := make(chan struct{})
		for _, l := range legs {
			l.wire.gate(func(b []byte) {
				if b[6] == 6 {
					<-second
				}
			})
		}
		for _, l := range legs {
			if _, err := l.h.Write(make([]byte, 65536)); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		for _, l := range legs {
			if l.receipts()[0].Offers[0] != 1 {
				t.Fatal("missing physical send offer")
			}
		}
		close(second)
		for _, l := range legs {
			if _, err := io.ReadFull(l.h, make([]byte, 65536)); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		for _, l := range legs {
			l.wire.gate(nil)
		}
		for _, n := range []int{65536, 65472} {
			for i, l := range legs {
				nestedBody(t, l, legs[1-i], n)
			}
		}
		demands, grant := make(chan struct{}), make(chan struct{})
		var done [2]chan error
		for _, l := range legs {
			l.wire.gate(func(b []byte) {
				switch b[6] {
				case 16:
					<-demands
				case 15:
					<-grant
				}
			})
		}
		for i, l := range legs {
			done[i] = make(chan error, 1)
			go func() { _, err := l.h.Write([]byte{byte(i + 1)}); done[i] <- err }()
		}
		synctest.Wait()
		close(demands)
		synctest.Wait()
		for i, l := range legs {
			if l.wire.in[6] != 4 || l.wire.in[16] != 1 || l.wire.out[16] != 1 || l.wire.out[15] != 1 {
				t.Fatal("duplex wait", i, l.wire.in, l.wire.out)
			}
		}
		close(grant)
		for i, l := range legs {
			var b [1]byte
			if _, err := io.ReadFull(l.h, b[:]); err != nil || b[0] != byte(2-i) {
				t.Fatal("duplex", b, err)
			}
			if err := <-done[i]; err != nil {
				t.Fatal(err)
			}
		}
		for _, l := range legs {
			l.cancel()
		}
		for _, l := range legs {
			<-l.done
			_, _ = l.h.Wait()
		}
	})
}
