//go:build join_limits

package channel

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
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
