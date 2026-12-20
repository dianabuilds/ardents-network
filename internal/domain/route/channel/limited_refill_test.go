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
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func TestJoinLimitRefillHeader(t *testing.T) {
	for _, tc := range []struct {
		kind, lane      byte
		n               uint32
		holder, allowed bool
	}{
		{2, 0, 355, true, true}, {5, 0, 5, false, true}, {2, 1, 355, false, true}, {5, 1, 5, true, true},
		{2, 0, 354, false, true}, {2, 0, 356, false, true}, {5, 0, 4, true, true}, {5, 0, 6, true, true},
		{2, 0, 355, false, false}, {5, 0, 5, true, false}, {6, 0, 1, true, true}, {15, 0, 8, true, true},
	} {
		raw := []byte("ARDP\x00\x03\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00x")
		raw[6], raw[11] = tc.kind, tc.lane
		binary.BigEndian.PutUint32(raw[12:], tc.n)
		r := bytes.NewReader(raw)
		if _, err := ardp.ReadLimitedJoin(r, make([]byte, 371), tc.holder, func() uint64 { return 17 }, func() bool { return tc.allowed }); err == nil || r.Len() != 1 {
			t.Fatal(tc, r.Len(), err)
		}
	}
}

type heldAdmit struct {
	net.Conn
	release chan struct{}
	failure error
}

func (c *heldAdmit) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if b[6] == 2 {
		<-c.release
		err = errors.Join(err, c.failure)
	}
	return n, err
}

func TestJoinLimitRefillCrossing(t *testing.T) {
	for _, outcome := range []string{"success", "failure", "cancel", "deadline", "wrong-window", "refused"} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := net.Pipe()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				w := &heldAdmit{Conn: a, release: make(chan struct{})}
				if outcome == "failure" {
					w.failure = io.ErrShortWrite
				}
				q := NewBudget(327744)
				const initial = 627337
				marks := 0
				h := openHolderFunding(t, ctx, w, b, initial, q, func(context.Context) ([]byte, error) {
					marks++
					return make([]byte, 354), nil
				})
				done := make(chan error, 1)
				go func() { _, err := h.Write([]byte{1}); done <- err }()
				limitRead(t, b, 6, 1)
				requireCover(t, <-done)
				admit, err := ardp.ReadFrame(b)
				if err != nil || admit.Kind != 2 || admit.Lane != 0 || len(admit.Body) != 355 || admit.Body[0] != 2 {
					t.Fatal("ADMIT", err)
				}
				reply := []byte("ARDP\x00\x03\x05\x00\x00\x00\x00\x00\x00\x00\x00\x05\x00\x00\x01\x00\x00")
				switch outcome {
				case "wrong-window":
					reply[20] = 1
				case "refused":
					reply[16], reply[18] = 1, 0
				}
				_, err = b.Write(reply)
				requireCover(t, err)
				synctest.Wait()
				const charged = 21129 + 17 + 371 + 21
				if h.limit != initial || h.used != charged || marks != 1 || h.grant != 262144 || h.offered != [2]uint64{262144, 262144} {
					t.Fatal("unsettled input", h.limit, h.used, h.grant, h.offered)
				}
				switch outcome {
				case "cancel":
					cancel()
				case "deadline":
					end, _ := h.ctx.Deadline()
					time.Sleep(time.Until(end) - time.Nanosecond)
					synctest.Wait()
					if h.ctx.Err() != nil {
						t.Fatal("premature timeout")
					}
					time.Sleep(time.Nanosecond)
				}
				synctest.Wait()
				if q.used != 327744 {
					t.Fatal("premature return")
				}
				close(w.release)
				synctest.Wait()
				want := uint64(initial)
				if outcome == "success" {
					want += 32 << 20
					if h.limit != want || h.grant != 262144 || h.cover.Protected != 81920-21129-371-21 {
						t.Fatal("wrong installation", h.limit, h.grant, h.cover)
					}
					// A second header must retire without even reading its body.
					_, err = b.Write(reply[:16])
					requireCover(t, err)
				}
				used, err := h.Wait()
				if err == nil || errors.Is(err, io.EOF) || used != charged || h.limit != want || marks != 1 || q.used != 0 ||
					outcome == "failure" && !errors.Is(err, io.ErrShortWrite) ||
					outcome == "cancel" && !errors.Is(err, context.Canceled) ||
					outcome == "deadline" && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, os.ErrDeadlineExceeded) {
					t.Fatal("join", err, used, h.limit, q.used)
				}
			})
		})
	}
}

func TestJoinLimitRefillThreshold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := net.Pipe()
		calls := 0
		short := &RefillShortage{Cause: errors.New("no local fixture")}
		h := openHolderFunding(t, t.Context(), a, b, (16<<20)+21129+17, NewBudget(327744), func(context.Context) ([]byte, error) {
			calls++
			return nil, short
		})
		for _, want := range []int{0, 1, 1} {
			done := make(chan error, 1)
			go func() { _, err := h.Write([]byte{7}); done <- err }()
			limitRead(t, b, 6, 1)
			requireCover(t, <-done)
			synctest.Wait()
			if calls != want || want == 1 && h.refill.shortage != short {
				t.Fatal("threshold or retry", calls, want)
			}
		}
	})
}

// The reader has verified ACCEPT and then CLOSE. Only the writer can
// still prove successful output. Its original lifetime and failures apply.
func TestJoinLimitRefillCrossedClose(t *testing.T) {
	checkCrossedClose(t, 0, io.EOF)
	t.Run("exhausted", func(t *testing.T) {
		checkCrossedClose(t, 2, ErrJoinCapacity)
	})
}

func checkCrossedClose(t *testing.T, terminal byte, cause error) {
	outcomes := []string{"early", "late", "failure", "cancel", "deadline", "tail"}
	if terminal == 0 {
		outcomes = append(outcomes, "refused")
	}
	for _, outcome := range outcomes {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := net.Pipe()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				w := &heldAdmit{Conn: a, release: make(chan struct{})}
				if outcome == "failure" {
					w.failure = io.ErrShortWrite
				}
				q := NewBudget(327744)
				const initial = 627337
				h := openHolderFunding(t, ctx, w, b, initial, q, func(context.Context) ([]byte, error) {
					return make([]byte, 354), nil
				})
				done := make(chan error, 1)
				go func() { done <- h.CloseWrite() }()
				limitRead(t, b, 8, 0)
				requireCover(t, <-done)
				requireCover(t, ardp.WriteFrame(b, ardp.Frame{Kind: 6, Lane: 1, Body: []byte{7}}))
				var data [1]byte
				if _, err := io.ReadFull(h, data[:]); err != nil || data[0] != 7 {
					t.Fatal("delivery", err)
				}
				if f, err := ardp.ReadFrame(b); err != nil || f.Kind != 2 || f.Lane != 0 {
					t.Fatal("ADMIT", err)
				}
				reply, err := ardp.AcceptFrame(0, Window)
				requireCover(t, err)
				requireCover(t, ardp.WriteFrame(b, reply))
				requireCover(t, ardp.WriteFrame(b, ardp.Frame{Kind: 8, Lane: 1}))
				if _, err := h.Read(data[:]); err != io.EOF {
					t.Fatal("missing EOF", err)
				}
				synctest.Wait()
				if h.limit != initial || h.refill.phase != refillCrossed {
					t.Fatal("premature credit")
				}
				status := terminal
				switch outcome {
				case "early":
					close(w.release)
				case "tail":
					go func() { done <- h.Finish() }()
				case "refused":
					status = 1
				}
				synctest.Wait()
				requireCover(t, ardp.WriteFrame(b, ardp.Frame{Kind: 9, Lane: 1, Body: []byte{status}}))
				synctest.Wait()
				var wantErr error
				switch outcome {
				case "failure":
					wantErr = io.ErrShortWrite
				case "cancel":
					cancel()
					wantErr = context.Canceled
				case "deadline", "tail":
					end, _ := h.ctx.Deadline()
					if outcome == "tail" {
						end = time.Now().Add(time.Second)
					}
					time.Sleep(time.Until(end) - time.Nanosecond)
					if h.ctx.Err() != nil {
						t.Error("early termination", context.Cause(h.ctx))
					}
					time.Sleep(time.Nanosecond)
					wantErr = context.DeadlineExceeded
				case "refused":
					wantErr = errJoinFrame
				}
				if outcome != "early" {
					synctest.Wait()
					if h.limit != initial || q.used != 327744 || len(done) != 0 {
						t.Error("early accounting or release")
					}
					close(w.release)
				}
				used, err := h.Wait()
				if used != 21587 || q.used != 0 || h.grant != 262144 || h.offered != [2]uint64{262144, 262144} {
					t.Fatal("final accounting", used, q.used, h.grant)
				}
				if outcome != "refused" && errors.Is(err, errJoinFrame) {
					t.Fatal("verified CLOSE rejected", err)
				}
				if wantErr == nil {
					if !OnlyCancellation(err, cause) || h.limit != initial+(32<<20) {
						t.Fatal("lost settled exchange", err, h.limit)
					}
				} else if !errors.Is(err, wantErr) || errors.Is(err, io.EOF) || h.limit != initial {
					t.Fatal("lost failure or late credit", err, h.limit)
				}
				if status == 2 && !errors.Is(err, ErrJoinCapacity) {
					t.Fatal("lost peer exhaustion", err)
				}
				if outcome == "tail" && !errors.Is(<-done, wantErr) {
					t.Fatal("Finish lost deadline")
				}
			})
		})
	}
}

func TestJoinLimitRefillFinish(t *testing.T) {
	for _, stage := range []string{"preparing", "selected", "missing", "remote-before-accept", "exhausted-before-accept"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := net.Pipe()
				q := NewBudget(327744)
				started, joined := make(chan struct{}), make(chan struct{})
				h := openHolderFunding(t, t.Context(), a, b, 627337, q, func(ctx context.Context) ([]byte, error) {
					close(started)
					defer close(joined)
					if stage == "preparing" {
						<-ctx.Done()
						return nil, ctx.Err()
					}
					return make([]byte, 354), nil
				})
				done := make(chan error, 1)
				go func() { _, err := h.Write([]byte{7}); done <- err }()
				limitRead(t, b, 6, 1)
				requireCover(t, <-done)
				<-started
				if stage != "preparing" {
					f, err := ardp.ReadFrame(b)
					if err != nil || f.Kind != 2 {
						t.Fatal("missing request", err)
					}
				}
				go func() { done <- h.CloseWrite() }()
				limitRead(t, b, 8, 0)
				requireCover(t, <-done)
				requireCover(t, ardp.WriteFrame(b, ardp.Frame{Kind: 8, Lane: 1}))
				if _, err := h.Read(make([]byte, 1)); err != io.EOF {
					t.Fatal("EOF", err)
				}
				if stage == "remote-before-accept" || stage == "exhausted-before-accept" {
					status := byte(0)
					if stage == "exhausted-before-accept" {
						status = 2
					}
					requireCover(t, ardp.WriteFrame(b, ardp.Frame{Kind: 9, Lane: 1, Body: []byte{status}}))
					used, err := h.Wait()
					if !errors.Is(err, errJoinFrame) || h.limit != 627337 || used != 21129+17+371+32+17 || q.used != 0 {
						t.Fatal("CLOSE cannot replace ACCEPT", used, err)
					}
					return
				}
				go func() { done <- h.Finish() }()
				synctest.Wait()
				<-joined
				if stage != "preparing" {
					time.Sleep(time.Second - time.Nanosecond)
					synctest.Wait()
					q.mu.Lock()
					held := q.used
					q.mu.Unlock()
					if len(done) != 0 || h.limit != 627337 || held != 327744 {
						t.Fatal("early termination or payment")
					}
					if stage == "missing" {
						time.Sleep(time.Nanosecond)
						if err := <-done; !errors.Is(err, context.DeadlineExceeded) || h.limit != 627337 || q.used != 0 {
							t.Fatal("missing ACCEPT", err)
						}
						return
					}
					f, err := ardp.AcceptFrame(0, Window)
					requireCover(t, err)
					requireCover(t, ardp.WriteFrame(b, f))
				}
				limitRead(t, b, 9, 1)
				requireCover(t, <-done)
				requireCover(t, ardp.WriteFrame(b, ardp.Frame{Kind: 9, Lane: 1, Body: []byte{0}}))
				used, err := h.Wait()
				want := uint64(21129 + 17 + 32 + 34)
				if stage == "selected" {
					want += 392
				}
				if !errors.Is(err, io.EOF) || used != want || q.used != 0 {
					t.Fatal("finish", err, used)
				}
			})
		})
	}
}

type holderAdmitGate struct {
	net.Conn
	mu     sync.Mutex
	admits int
	hook   func(net.Conn, []byte, int) (int, error)
}

func (c *holderAdmitGate) Write(b []byte) (int, error) {
	if len(b) >= 7 && b[6] == ardp.KindAdmit {
		c.mu.Lock()
		c.admits++
		n := c.admits
		c.mu.Unlock()
		if c.hook != nil {
			return c.hook(c.Conn, b, n)
		}
	}
	return c.Conn.Write(b)
}

// wirePeer owns the opposite end of a holder's local pipe. It answers offered
// coverage with grants and admits with ACCEPT unless a scenario replaces the
// second response. Every frame byte read and successfully written is counted
// so holder and peer accounting views can be compared exactly.
type wirePeer struct {
	conn      net.Conn
	writeMu   sync.Mutex
	offered   uint64
	granted   uint64
	received  int
	recvBytes uint64
	sentBytes uint64
	admits    [][]byte
	accepts   int
	eofs      int
	closes    []byte
	bad       bool
	err       error
	done      chan struct{}
	onAdmit   func(*wirePeer, int, []byte) error
}

func (p *wirePeer) readFrame() (byte, uint32, []byte, error) {
	var header [16]byte
	n, err := io.ReadFull(p.conn, header[:])
	p.recvBytes += uint64(n)
	if err != nil {
		return 0, 0, nil, err
	}
	if string(header[:4]) != "ARDP" || binary.BigEndian.Uint16(header[4:6]) != 3 || header[7] != 0 {
		return 0, 0, nil, errors.New("unexpected wire header")
	}
	length := binary.BigEndian.Uint32(header[12:16])
	if length > 65536 {
		return 0, 0, nil, errors.New("oversized wire frame")
	}
	body := make([]byte, length)
	n, err = io.ReadFull(p.conn, body)
	p.recvBytes += uint64(n)
	if err != nil {
		return 0, 0, nil, err
	}
	return header[6], binary.BigEndian.Uint32(header[8:12]), body, nil
}

func (p *wirePeer) write(raw []byte) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	n, err := p.conn.Write(raw)
	if err == nil && n == len(raw) {
		p.sentBytes += uint64(n)
	}
	if err == nil && n != len(raw) {
		err = io.ErrShortWrite
	}
	return err
}

func (p *wirePeer) grant(end uint64) error {
	raw := binary.BigEndian.AppendUint64([]byte("ARDP\x00\x03\x0f\x00\x00\x00\x00\x01\x00\x00\x00\x08"), end)
	return p.write(raw)
}

func (p *wirePeer) accept(status byte, window uint32) error {
	body := make([]byte, 5)
	body[0] = status
	if status == 0 {
		binary.BigEndian.PutUint32(body[1:], window)
	}
	raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindAccept, Lane: 0, Body: body})
	if err != nil {
		return err
	}
	if err := p.write(raw); err != nil {
		return err
	}
	p.accepts++
	return nil
}

func (p *wirePeer) closeFrame(status byte) error {
	raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{status}})
	if err != nil {
		return err
	}
	return p.write(raw)
}

func (p *wirePeer) eofFrame() error {
	raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindEOF, Lane: 1})
	if err != nil {
		return err
	}
	return p.write(raw)
}

func runWirePeer(p *wirePeer) {
	defer close(p.done)
	for {
		kind, lane, body, err := p.readFrame()
		if err != nil {
			p.err = err
			return
		}
		switch kind {
		case ardp.KindBytes:
			if lane != 1 || len(body) == 0 {
				p.err = errors.New("unexpected BYTES shape")
				return
			}
			for _, c := range body {
				if c != byte(p.received/65520+1) {
					p.bad = true
				}
				p.received++
			}
		case 14:
			if lane != 1 || len(body) != 16 {
				p.err = errors.New("unexpected OFFER shape")
				return
			}
			send := binary.BigEndian.Uint64(body[:8])
			if send > p.offered {
				p.offered = send
			}
			if send > p.granted {
				p.granted = send
				if err := p.grant(send); err != nil {
					p.err = err
					return
				}
			}
		case 16:
			if lane != 1 || len(body) != 0 {
				p.err = errors.New("unexpected DEMAND shape")
				return
			}
			// A demand asks only for credit inside the last offer, which this
			// peer already granted up to that offered end. No answer can
			// advance the grant before a new OFFER arrives.
			if p.offered > p.granted {
				p.err = errors.New("unexpected ungranted offer")
				return
			}
		case ardp.KindAdmit:
			if lane != 0 || len(body) != 355 || body[0] != 2 {
				p.err = errors.New("unexpected ADMIT shape")
				return
			}
			p.admits = append(p.admits, bytes.Clone(body))
			if p.onAdmit != nil {
				if err := p.onAdmit(p, len(p.admits), body); err != nil {
					p.err = err
					return
				}
			} else if err := p.accept(0, Window); err != nil {
				p.err = err
				return
			}
		case ardp.KindEOF:
			if lane != 1 || len(body) != 0 {
				p.err = errors.New("unexpected EOF shape")
				return
			}
			p.eofs++
		case ardp.KindClose:
			if lane != 1 || len(body) != 1 {
				p.err = errors.New("unexpected CLOSE shape")
				return
			}
			p.closes = append(p.closes, body[0])
			if err := p.closeFrame(body[0]); err != nil {
				p.err = err
				return
			}
		default:
			p.err = errors.New("unexpected wire frame")
			return
		}
	}
}

// After one successful exchange the holder rearms. A second sequential
// exchange installs exactly one more 32 MiB increment with fresh tokens and
// full accounting. Failures of the second exchange never install a second
// increment and preserve every already charged byte and the returned queue.
func TestJoinLimitRefillRearm(t *testing.T) {
	for _, scenario := range []string{
		"success", "crossing-failure", "partial", "held",
		"wrong-status", "wrong-window", "close-0", "close-1", "close-2",
		"duplicate-accept",
	} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const initial = uint64(21129 + 606208)
				const firstLimit = initial + (32 << 20)
				const secondLimit = firstLimit + (32 << 20)
				local, peerConn := net.Pipe()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				budget := NewBudget(327744)
				var gate *holderAdmitGate
				var written, releaseCh chan struct{}
				var releaseOnce sync.Once
				release := func() {
					releaseOnce.Do(func() {
						if releaseCh != nil {
							close(releaseCh)
						}
					})
				}
				if scenario == "crossing-failure" || scenario == "partial" || scenario == "held" {
					gate = &holderAdmitGate{Conn: local}
					local = gate
					releaseCh = make(chan struct{})
					switch scenario {
					case "crossing-failure":
						written = make(chan struct{})
						gate.hook = func(conn net.Conn, b []byte, n int) (int, error) {
							if n != 2 {
								return conn.Write(b)
							}
							m, err := conn.Write(b)
							close(written)
							<-releaseCh
							if err != nil {
								return m, err
							}
							return m, io.ErrShortWrite
						}
					case "partial":
						gate.hook = func(conn net.Conn, b []byte, n int) (int, error) {
							if n != 2 {
								return conn.Write(b)
							}
							half := len(b) / 2
							m, err := conn.Write(b[:half])
							if err != nil {
								return m, err
							}
							return m, io.ErrShortWrite
						}
					case "held":
						gate.hook = func(conn net.Conn, b []byte, n int) (int, error) {
							if n != 2 {
								return conn.Write(b)
							}
							return 0, io.ErrClosedPipe
						}
					}
				}
				presented2 := make(chan struct{}, 1)
				presentGate := make(chan struct{})
				var presentOnce sync.Once
				releasePresent := func() { presentOnce.Do(func() { close(presentGate) }) }
				defer releasePresent()
				var tokens [][]byte
				marks := 0
				gated := scenario != "success" && scenario != "duplicate-accept"
				present := func(ctx context.Context) ([]byte, error) {
					marks++
					token := make([]byte, 354)
					token[0] = byte(marks)
					token[353] = byte(marks)
					tokens = append(tokens, bytes.Clone(token))
					if gated && marks == 2 {
						presented2 <- struct{}{}
						select {
						case <-presentGate:
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					}
					return token, nil
				}
				h := openHolderFunding(t, ctx, local, peerConn, initial, budget, present)
				p := &wirePeer{conn: peerConn, done: make(chan struct{})}
				if scenario == "wrong-status" || scenario == "wrong-window" ||
					scenario == "close-0" || scenario == "close-1" || scenario == "close-2" {
					p.onAdmit = func(p *wirePeer, n int, body []byte) error {
						if n == 1 {
							return p.accept(0, Window)
						}
						switch scenario {
						case "wrong-status":
							return p.accept(1, 0)
						case "wrong-window":
							return p.accept(0, Window+1)
						case "close-0":
							return p.closeFrame(0)
						case "close-1":
							return p.closeFrame(1)
						default:
							return p.closeFrame(2)
						}
					}
				}
				go runWirePeer(p)
				defer func() { <-p.done }()
				defer release()
				defer func() { _ = peerConn.Close() }()
				var crossedErr chan error
				abort := make(chan struct{})
				defer close(abort)
				if scenario == "crossing-failure" {
					crossedErr = make(chan error, 1)
					go func() {
						select {
						case <-written:
						case <-abort:
							return
						}
						synctest.Wait()
						h.mu.Lock()
						phase, limit, used := h.refill.phase, h.limit, h.used
						h.mu.Unlock()
						var err error
						if phase != refillCrossed || limit != firstLimit {
							err = fmt.Errorf("crossed state phase %d limit %d used %d", phase, limit, used)
						}
						budget.mu.Lock()
						held := budget.used
						budget.mu.Unlock()
						if err == nil && held != 327744 {
							err = fmt.Errorf("queue released before return %d", held)
						}
						crossedErr <- err
						release()
					}()
				}
				chunks := 400
				if scenario == "success" {
					chunks = 320
				}
				if scenario == "duplicate-accept" {
					chunks = 3
				}
				sent := 0
				var writeErr error
				released := false
				for i := 0; i < chunks; i++ {
					want := bytes.Repeat([]byte{byte(i + 1)}, 65520)
					n, err := h.Write(want)
					sent += n
					if err != nil {
						writeErr = err
						break
					}
					if n != len(want) {
						writeErr = io.ErrShortWrite
						break
					}
					if gated {
						select {
						case <-presented2:
							released = true
						default:
						}
						if released {
							break
						}
					}
				}
				if gated {
					if !released {
						select {
						case <-presented2:
						case <-p.done:
							t.Fatalf("holder ended before second presentation: writeErr=%v marks=%d", writeErr, marks)
						}
					}
					// Let outstanding offers and grants settle while the second
					// presentation is still held, so only the selected ADMIT and
					// its response are in flight after release.
					synctest.Wait()
					releasePresent()
				}
				var usedBefore uint64
				if scenario == "duplicate-accept" {
					synctest.Wait()
					h.mu.Lock()
					usedBefore = h.used
					phase := h.refill.phase
					limit := h.limit
					h.mu.Unlock()
					if phase != refillIdle || limit != firstLimit {
						t.Fatal("before duplicate", phase, limit)
					}
					raw, err := ardp.EncodeFrame(ardp.Frame{
						Kind: ardp.KindAccept, Lane: 0, Body: []byte{0, 0, 1, 0, 0},
					})
					if err != nil {
						t.Fatal(err)
					}
					_ = p.write(raw)
				}
				if scenario == "success" {
					synctest.Wait()
					h.mu.Lock()
					phase := h.refill.phase
					beforeFinish := h.limit
					h.mu.Unlock()
					if phase != refillIdle || beforeFinish != secondLimit {
						t.Fatalf("before finish phase=%d limit=%d writeErr=%v marks=%d tokens=%d admits=%d peerErr=%v", phase, beforeFinish, writeErr, marks, len(tokens), len(p.admits), p.err)
					}
					var b [1]byte
					if err := p.eofFrame(); err != nil {
						t.Fatal("peer EOF", err)
					}
					if err := h.CloseWrite(); err != nil {
						t.Fatal("holder EOF", err)
					}
					if _, err := h.Read(b[:]); err != io.EOF {
						t.Fatal("holder EOF read", err)
					}
					if err := h.Finish(); err != nil && !errors.Is(err, io.EOF) {
						t.Fatal("finish", err)
					}
				}
				used, waitErr := h.Wait()
				if scenario == "crossing-failure" {
					if err := <-crossedErr; err != nil {
						t.Fatal(err)
					}
				}
				<-p.done
				budget.mu.Lock()
				held := budget.used
				budget.mu.Unlock()
				if held != 0 {
					t.Fatal("queue or capacity not returned", scenario, held)
				}
				h.mu.Lock()
				limit := h.limit
				h.mu.Unlock()
				base := uint64(21129) + p.recvBytes + p.sentBytes
				if p.bad || p.received != sent {
					t.Fatal("delivered stream", scenario, p.received, sent, p.bad)
				}
				if scenario == "success" {
					if writeErr != nil || !errors.Is(waitErr, io.EOF) {
						t.Fatal("clean outcome", writeErr, waitErr)
					}
					if limit != secondLimit || used != base {
						t.Fatal("success accounting", limit, used, base)
					}
					if balance := limit - used; balance == 0 || balance > 64<<20 {
						t.Fatal("success balance", balance)
					}
					if marks != 2 || len(tokens) != 2 || len(p.admits) != 2 || p.accepts != 2 ||
						p.eofs != 1 || len(p.closes) != 1 || p.closes[0] != 0 {
						t.Fatal("success exchanges", marks, len(tokens), len(p.admits), p.accepts, p.eofs, p.closes)
					}
					seen := map[byte]bool{}
					for i, body := range p.admits {
						if len(body) != 355 || body[0] != 2 || !bytes.Equal(body[1:], tokens[i]) ||
							seen[tokens[i][0]] {
							t.Fatal("admit token", i)
						}
						seen[tokens[i][0]] = true
					}
				} else if scenario == "duplicate-accept" {
					if writeErr != nil || waitErr == nil || errors.Is(waitErr, io.EOF) || errors.Is(waitErr, ErrJoinCapacity) {
						t.Fatal("duplicate outcome", writeErr, waitErr)
					}
					if limit != firstLimit || used != usedBefore || used != base || marks != 1 || len(p.admits) != 1 ||
						p.accepts != 1 {
						t.Fatal("duplicate accounting", limit, used, usedBefore, base, marks, len(p.admits), p.accepts)
					}
				} else {
					wantErr := error(io.ErrShortWrite)
					extra := uint64(0)
					switch scenario {
					case "held":
						wantErr = io.ErrClosedPipe
						extra = 371
					case "partial":
						extra = uint64(371 - (ardp.HeaderSize+355)/2)
					case "crossing-failure":
						wantErr = io.ErrShortWrite
					default:
						wantErr = nil
					}
					if scenario == "wrong-status" || scenario == "wrong-window" ||
						scenario == "close-0" || scenario == "close-1" || scenario == "close-2" {
						if writeErr != nil || waitErr == nil || waitErr.Error() != "route JOIN frame outside reservation" {
							t.Fatal("response refusal", writeErr, waitErr)
						}
					} else if writeErr != nil || !errors.Is(waitErr, wantErr) {
						t.Fatal("write failure", scenario, writeErr, waitErr)
					}
					if limit != firstLimit || used != base+extra || marks != 2 || len(tokens) != 2 ||
						bytes.Equal(tokens[0], tokens[1]) {
						t.Fatal("failure accounting", limit, used, base, extra, marks, len(tokens))
					}
					admits, accepts := 2, 2
					if scenario == "partial" || scenario == "held" {
						admits, accepts = 1, 1
					}
					if scenario == "close-0" || scenario == "close-1" || scenario == "close-2" {
						accepts = 1
					}
					if len(p.admits) != admits || p.accepts != accepts {
						t.Fatal("failure exchanges", scenario, len(p.admits), p.accepts, admits, accepts)
					}
					for i, body := range p.admits {
						if len(body) != 355 || body[0] != 2 || !bytes.Equal(body[1:], tokens[i]) {
							t.Fatal("failure admit token", scenario, i)
						}
					}
				}
			})
		})
	}
}
