//go:build join_limits

package channel

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// A wire peer supplies reports independently of the holder. The initial
// transaction and waiting writer both run on the actual holder stream.
func limitedHolder(t *testing.T, limit uint64) (*LimitedJoin, net.Conn) {
	t.Helper()
	local, peer := net.Pipe()
	return openLimitHolder(t, t.Context(), local, peer, limit, NewBudget(327744)), peer
}

func openLimitHolder(t *testing.T, ctx context.Context, local, peer net.Conn, limit uint64, q *Budget) *LimitedJoin {
	t.Helper()
	return openHolderFunding(t, ctx, local, peer, limit, q, nil)
}

func openHolderFunding(t *testing.T, ctx context.Context, local, peer net.Conn, limit uint64, q *Budget, present LimitedPresentation) *LimitedJoin {
	t.Helper()
	t.Cleanup(func() { _ = peer.Close() })
	req := ardp.JoinRequest{Side: 1, Secret: [32]byte{1}, Nonce: [32]byte{2}, Context: [32]byte{3}, Deadline: time.Now().Add(time.Second).UTC()}
	end := time.Now().Add(time.Minute)
	var h *LimitedJoin
	var err error
	opened := make(chan struct{})
	go func() {
		defer close(opened)
		h, err = OpenLimitedJoin(ctx, local, req, end, limit, func() error { return nil }, q, present)
	}()
	if f, e := ardp.ReadFrame(peer); e != nil || f.Kind != 10 || f.Lane != 1 || len(f.Body) != 4096 {
		t.Fatal(e)
	}
	body := make([]byte, 16384)
	body[0], body[33], body[39], body[47] = 2, 3, 4, 4
	requireCover(t, ardp.WriteFrame(peer, ardp.Frame{Kind: 11, Lane: 1, Body: body}))
	<-opened
	requireCover(t, err)
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func limitRead(t *testing.T, c net.Conn, kind byte, n int) []byte {
	t.Helper()
	var header [16]byte
	_, err := io.ReadFull(c, header[:])
	requireCover(t, err)
	if string(header[:6]) != "ARDP\x00\x03" || header[6] != kind || header[7] != 0 || binary.BigEndian.Uint32(header[8:]) != 1 || int(binary.BigEndian.Uint32(header[12:])) != n {
		t.Fatal("unexpected header", header, kind, n)
	}
	b := make([]byte, n)
	_, err = io.ReadFull(c, b)
	requireCover(t, err)
	return b
}

func limitGrant(t *testing.T, c net.Conn, end uint64) {
	t.Helper()
	raw := binary.BigEndian.AppendUint64([]byte("ARDP\x00\x03\x0f\x00\x00\x00\x00\x01\x00\x00\x00\x08"), end)
	_, err := c.Write(raw)
	requireCover(t, err)
	synctest.Wait()
}

func TestJoinLimitOfferBoundary(t *testing.T) {
	for _, gap := range []int{1, 16, 17, 18, 79, 80, 81} {
		t.Run(fmt.Sprint(gap), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, peer := limitedHolder(t, 32<<20)
				done := make(chan error, 1)
				for _, n := range []int{65536, 65504 - gap} {
					go func() { _, err := h.Write(make([]byte, n)); done <- err }()
					limitRead(t, peer, ardp.KindBytes, n)
					requireCover(t, <-done)
				}
				data := make([]byte, 64)
				for i := range data {
					data[i] = byte(i)
				}
				go func() { _, err := h.Write(data); done <- err }()
				first := len(data)
				if gap >= 17 {
					first = min(first, gap-16)
				}
				got := limitRead(t, peer, ardp.KindBytes, first)
				pos := uint64(131072 - gap + 16 + first)
				if pos >= 131072 {
					offer := limitRead(t, peer, ardp.KindJoinOffer, 16)
					if binary.BigEndian.Uint64(offer) != pos+262144 || binary.BigEndian.Uint64(offer[8:]) != 262144 {
						t.Fatal("wrong offer", offer)
					}
				}
				if first < len(data) {
					got = append(got, limitRead(t, peer, ardp.KindBytes, len(data)-first)...)
					pos += uint64(16 + len(data) - first)
				}
				requireCover(t, <-done)
				synctest.Wait()
				if !bytes.Equal(got, data) || h.cover.Position[0] != pos || h.grant != 262144 || h.requested {
					t.Fatal("wrong payload or charge", got, h.cover.Position[0], h.grant, h.requested)
				}
			})
		})
	}
}

func TestJoinLimitLateRemainders(t *testing.T) {
	for _, left := range []int{0, 1, 16, 17, 18, 65551, 65552} {
		t.Run(fmt.Sprint(left), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, c := limitedHolder(t, 32<<20)
				done := make(chan error, 1)
				write := func(n int) { go func() { _, err := h.Write(bytes.Repeat([]byte{9}, n)); done <- err }() }
				// Leave the chosen amount under the original grant.
				full := 262144 - left
				for full > 0 {
					size := min(full, 65552)
					if 262144-left-full == 65552 {
						size = 65520
					}
					write(size - 16)
					limitRead(t, c, 6, size-16)
					requireCover(t, <-done)
					full -= size
					if pos := 262144 - left - full; pos == 131072 || pos == 262144 {
						if b := limitRead(t, c, 14, 16); binary.BigEndian.Uint64(b) != uint64(pos+262144) {
							t.Fatal("offer")
						}
					}
				}
				synctest.Wait()
				if h.requested || h.cover.Position[0] != uint64(262144-left) {
					t.Fatal("idle demand")
				}
				write(65536)
				pos := uint64(262144 - left)
				if left < 17 {
					limitRead(t, c, 16, 0)
					before := h.used
					for _, residual := range []int{left, max(1, left), 16, 16, left} {
						limitGrant(t, c, pos+uint64(residual))
						if !h.requested || h.cover.Position[0] != pos {
							t.Fatal("lost demand")
						}
					}
					if h.used != before+5*24 {
						t.Fatal("duplicate demand or lost charge", h.used-before)
					}
					limitGrant(t, c, pos+17)
				}
				n := max(1, left-16)
				if b := limitRead(t, c, 6, n); !bytes.Equal(b, bytes.Repeat([]byte{9}, n)) {
					t.Fatal("wrong split")
				}
				if left > 0 {
					end := pos + uint64(n+16) + 262144
					if b := limitRead(t, c, 14, 16); binary.BigEndian.Uint64(b) != end {
						t.Fatal("second offer", b, end)
					}
				}
				synctest.Wait()
				if n < 65536 {
					limitRead(t, c, 16, 0)
					limitGrant(t, c, 393216)
					limitRead(t, c, 6, 65536-n)
				}
				requireCover(t, <-done)
				synctest.Wait()
				want := pos + 65552
				if n < 65536 {
					want += 16
				}
				if h.cover.Position[0] != want || h.requested {
					t.Fatal("completion", h.cover)
				}
			})
		})
	}
}

func TestJoinLimitLateInvalidGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, c := limitedHolder(t, 32<<20)
		limitGrant(t, c, 262145)
		if n, err := h.Wait(); !errors.Is(err, errJoinFrame) || n != 21129+24 {
			t.Fatal(n, err)
		}
	})
}

// The separate balance vector drives the existing one-shot exchange on
// two independent Sessions. The test supplies frame bytes only. No token
// presentation, durable spend, launch authority or Connection exists here.
func TestJoinLimitLateBalance(t *testing.T) {
	for _, unsolicited := range []bool{false, true} {
		t.Run(fmt.Sprint(unsolicited), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				end := time.Now().Add(time.Minute)
				account := func() (*Session, net.Conn, *Lane) {
					a, b := net.Pipe()
					s := Prepare(t.Context(), a, end, 16777216, nil, false, NewBudget(4<<20), Handlers{})
					lane := lifecycleLane(t, s, 1)
					s.Start()
					t.Cleanup(func() { _ = b.Close(); _ = s.Close() })
					return s, b, lane
				}
				x, c, xLane := account()
				y, d, yLane := account()
				done := make(chan error, 1)
				accept := func() {
					_, err := c.Write([]byte("ARDP\x00\x03\x05\x00\x00\x00\x00\x00\x00\x00\x00\x05\x00\x00\x01\x00\x00"))
					requireCover(t, err)
					synctest.Wait()
				}
				if unsolicited {
					accept()
					<-x.readerDone
					if !x.stopped || x.limit != 16777216 {
						t.Fatal("unsolicited ACCEPT")
					}
					return
				}
				go func() {
					done <- probeParentExchange(x, t.Context(), t.Context(), ardp.Hello{Purpose: ardp.PurposeForwarding, Deadline: end}, func(context.Context, ardp.Hello) ([]byte, error) { return make([]byte, 354), nil })
				}()
				if f, err := ardp.ReadFrame(c); err != nil || f.Kind != 2 || len(f.Body) != 355 {
					t.Fatal(err)
				}
				doneTraffic := make(chan error, 1)
				charge := func(s *Session, l *Lane, c net.Conn, n int) {
					go func() { doneTraffic <- s.write(l, ardp.Frame{Kind: 6, Lane: 1, Body: make([]byte, n-16)}, false) }()
					limitRead(t, c, 6, n-16)
					requireCover(t, <-doneTraffic)
				}
				charge(x, xLane, c, 93)
				charge(y, yLane, d, 55)
				synctest.Wait()
				if x.limit-x.used != 16776752 || y.limit-y.used != 16777161 {
					t.Fatal("old balance")
				}
				accept()
				requireCover(t, <-done)
				if x.limit-x.used != 50331163 || y.limit-y.used != 16777161 || x.exchange != nil {
					t.Fatal("carry", x.limit-x.used, y.limit-y.used)
				}
				accept()
				<-x.readerDone
				if x.limit != 50331648 || !x.stopped || y.stopped {
					t.Fatal("replay")
				}
			})
		})
	}
}

func TestJoinLimitLateExhaustion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// 627337 covers the initial maximum after setup. Spend the
		// remaining 21129 free bytes on one final partial extension.
		h, c := limitedHolder(t, 627337)
		done := make(chan error, 1)
		go func() { _, err := h.Write(make([]byte, 262144-64+21129-16+1)); done <- err }()
		for _, n := range []int{65536, 65504, 65536, 65504} {
			limitRead(t, c, 6, n)
		}
		if end := binary.BigEndian.Uint64(limitRead(t, c, 14, 16)); end != 283273 {
			t.Fatal("final backed offer", end)
		}
		limitRead(t, c, 16, 0)
		limitGrant(t, c, 283273)
		limitRead(t, c, 6, 21113)
		limitRead(t, c, 16, 0)
		if b := limitRead(t, c, 9, 1); b[0] != 2 {
			t.Fatal("expected exhaustion")
		}
		requireCover(t, ardp.WriteFrame(c, ardp.Frame{Kind: 9, Lane: 1, Body: []byte{2}}))
		if err := <-done; !errors.Is(err, ErrJoinCapacity) {
			t.Fatal(err)
		}
		used, _ := h.Wait()
		if used != 21129+283273+32+32+24+34 {
			t.Fatal("terminal cost", used)
		}
	})
}

func TestJoinLimitLateHeader(t *testing.T) {
	// The ordinary JOIN decoder still rejects all three kinds. A wrong
	// direction, CREDIT, bad flags, extra bytes or excessive grant use
	// must fail after the header, without consuming even one body byte.
	for _, b := range [][]byte{ardp.JoinFeedback(14, 262144, 262144), ardp.JoinFeedback(15, 262144), ardp.JoinFeedback(16)} {
		if ardp.ValidJoinHeader(b[:16]) {
			t.Fatal("serving grammar widened")
		}
	}
	for _, tc := range []struct {
		kind, flags, lane byte
		length            uint32
		holder            bool
	}{{14, 0, 1, 16, true}, {15, 0, 1, 8, false}, {16, 1, 1, 0, true}, {16, 0, 0, 0, false}, {16, 0, 1, 1, false},
		{14, 0, 1, 15, false}, {15, 0, 1, 9, true}, {7, 0, 1, 4, false}, {6, 0, 1, 0, true}, {6, 0, 1, 65537, false}, {6, 0, 1, 2, true}} {
		raw := []byte("ARDP\x00\x03\x00\x00\x00\x00\x00\x01\x00\x00\x00\x00x")
		raw[6], raw[7], raw[11] = tc.kind, tc.flags, tc.lane
		binary.BigEndian.PutUint32(raw[12:], tc.length)
		r := bytes.NewReader(raw)
		if _, err := ardp.ReadLimitedJoin(r, make([]byte, 65552), tc.holder, func() uint64 { return 17 }, nil); err == nil || r.Len() != 1 {
			t.Fatal(tc, err, r.Len())
		}
	}
}

// Hold the fifth selected BYTES on either side of physical emission.
// In the emitted case the original successful return crosses cancellation.
type selectedJoinBytes struct {
	net.Conn
	frames, emit int
	release      <-chan struct{}
}

func (c *selectedJoinBytes) Write(b []byte) (int, error) {
	if b[6] == ardp.KindBytes {
		c.frames++
		if c.frames == 5 {
			if c.emit == 0 {
				<-c.release
				return 0, transport.MarkUnstartedWrite(net.ErrClosed)
			}
			n, err := c.Conn.Write(b[:c.emit])
			<-c.release
			if n < len(b) && err == nil {
				err = net.ErrClosed
			}
			return n, err
		}
	}
	return c.Conn.Write(b)
}

func TestJoinLimitLateSelectedBytes(t *testing.T) {
	for _, emit := range []int{0, 1, 65552} {
		t.Run(fmt.Sprintf("emitted=%d", emit), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				local, peer := net.Pipe()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				release := make(chan struct{})
				out := &selectedJoinBytes{Conn: local, emit: emit, release: release}
				q := NewBudget(327744)
				h := openLimitHolder(t, ctx, out, peer, 32<<20, q)
				unblock := sync.OnceFunc(func() { close(release) })
				defer unblock()
				done := make(chan error, 1)
				var written int
				go func() {
					var err error
					written, err = h.Write(make([]byte, 262144-64+65536))
					done <- err
				}()
				for i, n := range []int{65536, 65504, 65536, 65504} {
					limitRead(t, peer, 6, n)
					if i%2 == 1 && binary.BigEndian.Uint64(limitRead(t, peer, 14, 16)) != uint64(262144+(i+1)*65536) {
						t.Fatal("offer")
					}
				}
				limitRead(t, peer, 16, 0)
				limitGrant(t, peer, 393216)
				switch emit {
				case 1:
					var b [1]byte
					if _, err := io.ReadFull(peer, b[:]); err != nil || b[0] != 'A' {
						t.Fatal("missing ARDP prefix", err)
					}
				case 65552:
					limitRead(t, peer, 6, 65536)
				}
				const before = 21129 + 262144 + 2*32 + 16 + 24
				cancel()
				synctest.Wait()
				if h.grant != 393216 || out.frames != 5 || h.cover.Position[0] != 262144+65552 || h.used != before+65552 ||
					h.pending == nil || h.pending.n != 262144-64 || q.used != 327744 || q.children != 1 {
					t.Fatal("selected write or reservation lost", h.grant, out.frames, h.cover, h.used, q.used)
				}
				select {
				case <-h.done:
					t.Fatal("early join")
				case <-done:
					t.Fatal("early Write return")
				default:
				}
				unblock()
				if err := <-done; !errors.Is(err, context.Canceled) || errors.Is(err, net.ErrClosed) != (emit == 1) || written != 262144-64 {
					t.Fatal("late completion", written, err)
				}
				want := uint64(before)
				if emit > 0 {
					want += 65552
				}
				if used, err := h.Wait(); !errors.Is(err, context.Canceled) || used != want || out.frames != 5 || q.used != 0 || q.children != 0 || h.pending != nil || h.cover != (JoinCover{}) {
					t.Fatal("settlement", used, err, q.used, q.children)
				}
			})
		})
	}
}

// Hold one selected counted control frame at physical output, then cancel
// the original context. The account seals under its lock, and an unstarted,
// partial or successful late result neither releases nor charges it again.
type limitedSealConn struct {
	net.Conn
	mu                      sync.Mutex
	target                  byte
	mode                    string
	armed                   bool
	entered, resume         chan struct{}
	closeEntered, closeGo   chan struct{}
	closeOnce, writeEntered sync.Once
}

func (c *limitedSealConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	hold := c.armed && len(b) >= ardp.HeaderSize && b[6] == c.target
	if hold {
		c.armed = false
	}
	mode := c.mode
	c.mu.Unlock()
	if !hold {
		return c.Conn.Write(b)
	}
	c.writeEntered.Do(func() { close(c.entered) })
	<-c.resume
	switch mode {
	case "unstarted":
		return 0, transport.MarkUnstartedWrite(net.ErrClosed)
	case "partial":
		n, err := c.Conn.Write(b[:8])
		if err == nil && n == 8 {
			err = io.ErrShortWrite
		}
		return n, err
	default:
		return c.Conn.Write(b)
	}
}

func (c *limitedSealConn) Close() error {
	c.closeOnce.Do(func() { close(c.closeEntered) })
	<-c.closeGo
	return c.Conn.Close()
}

func TestJoinLimitCancelSealsSelectedControl(t *testing.T) {
	for _, mode := range []string{"unstarted", "partial", "success"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				local, peer := net.Pipe()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				c := &limitedSealConn{Conn: local, target: ardp.KindJoinOffer, mode: mode, armed: true,
					entered: make(chan struct{}), resume: make(chan struct{}),
					closeEntered: make(chan struct{}), closeGo: make(chan struct{})}
				unblock := sync.OnceFunc(func() { close(c.resume) })
				unblockClose := sync.OnceFunc(func() { close(c.closeGo) })
				defer unblock()
				defer unblockClose()
				q := NewBudget(327744)
				h := openLimitHolder(t, ctx, c, peer, 32<<20, q)
				done := make(chan error, 1)
				go func() {
					_, err := h.Write(make([]byte, 131104))
					done <- err
				}()
				for _, n := range []int{65536, 65504} {
					limitRead(t, peer, ardp.KindBytes, n)
				}
				<-c.entered
				synctest.Wait()
				before := h.FeedbackSnapshot()
				if before.Sealed || before.Busy == 0 || before.Offers[1] != 1 {
					t.Fatalf("selected offer not charged: %+v", before)
				}
				cancel()
				<-c.closeEntered
				synctest.Wait()
				sealed := h.FeedbackSnapshot()
				if !sealed.Sealed || sealed.Busy != before.Busy || sealed.Offers != before.Offers ||
					sealed.Grants != before.Grants || sealed.Demands != before.Demands {
					t.Fatalf("cancellation did not seal synchronously: before %+v sealed %+v", before, sealed)
				}
				unblock()
				switch mode {
				case "success":
					limitRead(t, peer, ardp.KindJoinOffer, 16)
				case "partial":
					var raw [8]byte
					if _, err := io.ReadFull(peer, raw[:]); err != nil {
						t.Fatal("partial prefix", err)
					}
				}
				synctest.Wait()
				late := h.FeedbackSnapshot()
				if !late.Sealed || late.Busy != before.Busy || late.Offers != before.Offers ||
					late.Grants != before.Grants || late.Demands != before.Demands {
					t.Fatalf("late %s result changed sealed account: before %+v late %+v", mode, before, late)
				}
				unblockClose()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatal("write result", err)
				}
				used, err := h.Wait()
				if !errors.Is(err, context.Canceled) || used == 0 || q.used != 0 || q.children != 0 {
					t.Fatal("settlement", used, err, q.used, q.children)
				}
			})
		})
	}
}

func TestJoinLimitGrantDuringPartialDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, peer := limitedHolder(t, 32<<20)
		done := make(chan error, 1)
		go func() { _, err := h.Write(make([]byte, 2*65536)); done <- err }()
		limitRead(t, peer, ardp.KindBytes, 65536)
		limitRead(t, peer, ardp.KindBytes, 65504)
		offer := limitRead(t, peer, ardp.KindJoinOffer, 16)
		limitRead(t, peer, ardp.KindBytes, 32)
		requireCover(t, <-done)
		requireCover(t, ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte("abc")}))
		var dst [3]byte
		_, err := io.ReadFull(h, dst[:1])
		requireCover(t, err)
		limitGrant(t, peer, binary.BigEndian.Uint64(offer))
		if h.grant != 393216 {
			t.Fatal("reverse grant stuck behind unread bytes")
		}
		go func() { done <- ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte("d")}) }()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("second body admitted before first drained")
		default:
		}
		_, err = io.ReadFull(h, dst[1:])
		requireCover(t, err)
		if string(dst[:]) != "abc" {
			t.Fatal("first body overwritten")
		}
		requireCover(t, <-done)
		requireCover(t, ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindEOF, Lane: 1}))
		if n, err := h.Read(dst[:]); n != 1 || err != nil || dst[0] != 'd' {
			t.Fatal("EOF overtook final byte", n, err)
		}
		if _, err := h.Read(dst[:]); err != io.EOF {
			t.Fatal("missing EOF", err)
		}
	})
}

func TestJoinLimitCrossedGracefulClose(t *testing.T) {
	for _, outcome := range []string{"written", "expired", "failed"} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, peer := limitedHolder(t, 32<<20)
				h.Seal()
				start := time.Now()
				done := make(chan error, 1)
				go func() { done <- h.CloseGraceful(start.Add(time.Second)) }()
				// Read one byte of our CLOSE, leaving the physical write in progress.
				var frame [17]byte
				_, err := io.ReadFull(peer, frame[:1])
				requireCover(t, err)
				requireCover(t, ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{0}}))
				synctest.Wait()
				if !h.peerClosed || h.ctx.Err() != nil {
					t.Fatal("peer CLOSE interrupted active output", context.Cause(h.ctx))
				}
				switch outcome {
				case "written":
					_, err = io.ReadFull(peer, frame[1:])
					requireCover(t, err)
					if frame[6] != ardp.KindClose || frame[16] != 0 {
						t.Fatal("wrong CLOSE")
					}
					if err = <-done; !errors.Is(err, io.EOF) || h.CleanupResult() != nil {
						t.Fatal(err, h.CleanupResult())
					}
				case "expired":
					if err = <-done; !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != time.Second {
						t.Fatal(err, time.Since(start))
					}
				case "failed":
					requireCover(t, peer.Close())
					if err = <-done; err == nil || h.CleanupResult() == nil {
						t.Fatal("lost physical failure", err, h.CleanupResult())
					}
				}
			})
		})
	}
}

func TestJoinLimitEntryCloseUsesOrdinaryBalance(t *testing.T) {
	l := &Lane{s: &Session{limit: 32 << 20}}
	a := &nestedAccount{level: 2, lane: l}
	c := joinCapacity{nested: a}
	if c.ownsOutput(l, ardp.KindClose) {
		t.Error("Entry CLOSE charged to JOIN")
	}
	if !c.ownsOutput(l, ardp.KindBytes) {
		t.Fatal("lost enclosure")
	}
	if covered, err := c.convertNested(l, 1, ardp.KindClose, 17, true, 0); covered || err != nil || a.terminal != [2]uint64{} {
		t.Fatal("charged incoming Entry CLOSE", covered, err, a.terminal)
	}
	a.level = 1
	if !c.ownsOutput(l, ardp.KindClose) {
		t.Fatal("lost Interior CLOSE")
	}
}

func TestJoinLimitGracefulCloseBoundsPhysicalWriteAndReply(t *testing.T) {
	for _, readClose := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			h, peer := limitedHolder(t, 32<<20)
			h.Seal()
			start := time.Now()
			done := make(chan error, 1)
			go func() { done <- h.CloseGraceful(start.Add(time.Second)) }()
			if readClose {
				limitRead(t, peer, ardp.KindClose, 1)
			}
			if err := <-done; !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != time.Second {
				t.Fatal("lost graceful bound", readClose, err, time.Since(start))
			}
		})
	}
}
