//go:build join_limits

package pairing

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/synctest"
	"time"

	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// Send the demand before preparation completes, or deliver the grant
// while its writer is still inside the one request at that position.
func TestJoinLimitRefillDemand(t *testing.T) {
	for _, cross := range []bool{false, true} {
		t.Run(fmt.Sprint(cross), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limits, funding, f := localFunding(1)
				p, q, legs := openLimitPair(t, limits, funding)
				x, y := legs[0], legs[1]
				for range 4 {
					transferBody(t, x, y, 65520)
				}
				gate := make(chan struct{})
				if cross {
					gateOffers(x.holder, 16, gate)
				}
				done := make(chan error, 1)
				go func() { _, err := x.stream.Write([]byte{7}); done <- err }()
				synctest.Wait()
				if len(x.holder.kinds(16)) != 1 || len(y.holder.kinds(2)) != 0 || len(done) != 0 {
					t.Fatal("expected one pending demand")
				}
				close(f.mark)
				close(f.spend)
				synctest.Wait()
				if len(x.relay.kinds(15)) != 1 || len(y.relay.kinds(5)) != 1 || f.marks != 1 || f.spends != 1 {
					t.Fatal("missing response")
				}
				if cross && (len(done) != 0 || len(x.holder.kinds(6)) != 4) {
					t.Fatal("crossing request did not retain its turn")
				}
				close(gate)
				var b [1]byte
				if _, err := io.ReadFull(y.stream, b[:]); err != nil || b[0] != 7 {
					t.Fatal(err)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if len(x.holder.kinds(16)) != 1 || len(x.relay.kinds(15)) != 1 {
					t.Fatal("duplicate wake")
				}
				finishLimits(t, p, q, legs)
			})
		})
	}
}

func TestJoinLimitRefillShortage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limits, funding, f := localFunding(0)
		short := &framing.RefillShortage{Cause: errors.New("no local fixture")}
		funding[0].present = func(context.Context) ([]byte, error) { f.marks++; return nil, short }
		_, q, legs := openLimitPair(t, limits, funding)
		x, y := legs[0], legs[1]
		for range 4 {
			transferBody(t, x, y, 65520)
		}
		// The live protection has already paid setup. After the original
		// window, exactly 21,129 free bytes remain for a final frame.
		transferBody(t, x, y, 21113)
		grants := x.relay.kinds(15)
		if len(grants) != 1 || binary.BigEndian.Uint64(grants[0][16:]) != 262144+21129 {
			t.Fatal("smaller extension")
		}
		if n, err := x.stream.Write([]byte{9}); n != 0 || !errors.Is(err, short) {
			t.Fatal("retained shortage", n, err)
		}
		if f.marks != 1 || f.spends != 0 || len(x.holder.kinds(2)) != 0 || len(x.holder.kinds(9)) != 1 || x.holder.kinds(9)[0][16] != 2 {
			t.Fatal("retried or missing exhaustion")
		}
		for _, l := range legs {
			<-l.joined
			l.cap.Release()
			if _, err := l.stream.Wait(); err == nil {
				t.Fatal("clean success on exhaustion")
			}
		}
		assertInitialBudget(t, q, 262208)
	})
}

// The sender has one final partial extension and no purchase permission.
// The receiving holder can prepare but has not selected ADMIT at CLOSE(2).
func TestJoinLimitRefillPeerExhaustion(t *testing.T) {
	for sender := range 2 {
		for _, outcome := range []string{"before", "interrupted", "held", "owner", "late-owner"} {
			t.Run(fmt.Sprintf("sender%d/%s", sender, outcome), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					peerExhaustion(t, sender, outcome)
				})
			})
		}
	}
}

func peerExhaustion(t *testing.T, sender int, outcome string) {
	t.Helper()
	receiver := 1 - sender
	var limits [2]uint64
	limits[sender], limits[receiver] = smallSide, (16<<20)+21129
	var funding [2]refillLeg
	short := &framing.RefillShortage{Cause: errors.New("no local purchase")}
	owner := errors.New("preparation failed")
	interrupted, release := make(chan struct{}), make(chan struct{})
	held := outcome == "held" || outcome == "late-owner"
	failed := outcome == "owner" || outcome == "late-owner"
	calls := 0
	funding[receiver].present = func(ctx context.Context) ([]byte, error) {
		calls++
		if outcome != "before" {
			<-ctx.Done()
			close(interrupted)
			if held {
				<-release
			}
		}
		if failed {
			return nil, owner
		}
		return nil, short
	}
	p, q, legs := openLimitPair(t, limits, funding)
	x, y := legs[sender], legs[receiver]
	transferCoveredRange(t, x, y)
	if n, err := x.stream.Write([]byte{1}); n != 0 || !errors.Is(err, framing.ErrJoinCapacity) {
		t.Fatal("sender exhaustion", n, err)
	}
	synctest.Wait()
	if outcome != "before" {
		select {
		case <-interrupted:
		default:
			t.Error("active preparation after CLOSE")
		}
	}
	if held {
		assertInitialBudget(t, y.queue, 0)
		close(release)
	}
	for _, l := range legs {
		<-l.joined
		l.stream.Wait()
	}
	if calls != 1 || len(p.entries) != 0 {
		t.Fatal("preparation count or retained pair", calls)
	}
	for i, l := range legs {
		used, err := l.stream.Wait()
		want := uint64(304524)
		if i == receiver {
			want = 304483
		}
		if i == receiver && failed {
			if !errors.Is(err, framing.ErrJoinCapacity) || !errors.Is(err, owner) {
				t.Fatal("lost peer or owner error", err)
			}
		} else if !framing.OnlyCancellation(err, framing.ErrJoinCapacity) {
			t.Fatal("expected only peer exhaustion", i, err)
		}
		terminal := l.relay.kinds(9)
		if len(terminal) != 1 || terminal[0][16] != 2 || len(l.holder.kinds(2)) != 0 || len(l.relay.kinds(5)) != 0 ||
			used != want || l.charged != want || 617+l.holder.cost()+l.relay.cost() != want {
			t.Fatal("unexpected exchange or terminal charge", i, used, l.charged, want)
		}
		l.cap.Release()
		assertInitialBudget(t, l.queue, 327744)
	}
	assertInitialBudget(t, q, 262208)
}

func transferCoveredRange(t *testing.T, x, y *limitLeg) {
	t.Helper()
	for range 4 {
		transferBody(t, x, y, 65520)
	}
	transferBody(t, x, y, 21113)
}

// The receiver has seen ACCEPT on its own account. The sender has no
// purchase permission and exhausts the last partial grant on its side.
func TestJoinLimitRefillAcceptedAtExhaustion(t *testing.T) {
	for sender := range 2 {
		for _, early := range []bool{true, false} {
			t.Run(fmt.Sprintf("sender%d/returnFirst=%t", sender, early), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					receiver := 1 - sender
					limits, funding, f := localFunding(receiver)
					limits[sender], limits[receiver] = smallSide, (16<<20)+21129
					p, q, legs := openLimitPair(t, limits, funding)
					x, y := legs[sender], legs[receiver]
					side := p.entries[[32]byte{4}].sides[receiver]
					transferCoveredRange(t, x, y)
					release := make(chan struct{})
					y.holder.returnAdmit = release
					close(f.mark)
					close(f.spend)
					synctest.Wait()
					if len(y.holder.kinds(2)) != 1 || len(y.relay.kinds(5)) != 1 || side.limit != limits[receiver]+(32<<20) {
						t.Fatal("missing receiver exchange")
					}
					if early {
						close(release)
						synctest.Wait()
					}
					if n, err := x.stream.Write([]byte{1}); n != 0 || !errors.Is(err, framing.ErrJoinCapacity) {
						t.Fatal("sender exhaustion", n, err)
					}
					synctest.Wait()
					if got := y.relay.kinds(9); len(got) != 1 || got[0][16] != 2 {
						t.Fatal("missing CLOSE(2)")
					}
					if !early {
						assertInitialBudget(t, y.queue, 0)
						close(release)
					}
					for i, l := range legs {
						<-l.joined
						used, err := l.stream.Wait()
						want := uint64(304524)
						if i == receiver {
							want = 304483 + 371 + 21
						}
						if !framing.OnlyCancellation(err, framing.ErrJoinCapacity) ||
							used != want || l.charged != want || 617+l.holder.cost()+l.relay.cost() != want {
							t.Fatal("terminal", i, err, used, l.charged, want)
						}
						l.cap.Release()
						assertInitialBudget(t, l.queue, 327744)
					}
					if f.marks != 1 || f.spends != 1 || len(p.entries) != 0 {
						t.Fatal("repeated exchange or retained pair")
					}
					assertInitialBudget(t, q, 262208)
				})
			})
		}
	}
}

// One covered byte and two EOFs need no purchase. Finish from either holder
// must retire the same preparation, even if its owner returns after CLOSE.
func TestJoinLimitRefillPaidFinish(t *testing.T) {
	for low := range 2 {
		for first := range 2 {
			for _, outcome := range []string{
				"short-before", "short-at", "short-late", "cancel", "unused",
				"owner", "mixed", "token", "deadline",
			} {
				t.Run(fmt.Sprintf("low%d/first%d/%s", low, first, outcome), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						paidFinish(t, low, first, outcome)
					})
				})
			}
		}
	}
}

func paidFinish(t *testing.T, low, first int, outcome string) {
	t.Helper()
	limits, funding, f := localFunding(low)
	short := &framing.RefillShortage{Cause: errors.New("no stock before presentation")}
	owner := errors.New("owner failed")
	interrupted, release := make(chan struct{}), make(chan struct{})
	var wantErr error
	switch outcome {
	case "owner", "mixed":
		wantErr = owner
	case "token":
		wantErr = short
	case "deadline":
		wantErr = context.DeadlineExceeded
	}
	funding[low].present = func(ctx context.Context) ([]byte, error) {
		f.marks++
		if outcome == "short-before" {
			return nil, short
		}
		<-ctx.Done()
		close(interrupted)
		if outcome == "short-at" {
			return nil, short
		}
		<-release
		switch outcome {
		case "short-late":
			return nil, short
		case "unused":
			return make([]byte, 354), nil
		case "owner":
			return nil, owner
		case "mixed":
			return nil, errors.Join(ctx.Err(), short, owner)
		case "token":
			return make([]byte, 354), short
		case "deadline":
			return nil, context.DeadlineExceeded
		default:
			return nil, ctx.Err()
		}
	}
	p, q, legs := openLimitPair(t, limits, funding)
	transferBody(t, legs[0], legs[1], 1)
	if f.marks != 1 || f.spends != 0 {
		t.Fatal("preparation did not start exactly once")
	}
	for _, leg := range legs {
		if err := leg.stream.CloseWrite(); err != nil {
			t.Fatal("EOF", err)
		}
	}
	for _, leg := range legs {
		if _, err := leg.stream.Read(make([]byte, 1)); err != io.EOF {
			t.Fatal("missing EOF", err)
		}
	}
	synctest.Wait()
	finished := make(chan error, 1)
	go func() { finished <- legs[first].stream.Finish() }()
	waited := make(chan struct{})
	go func() { legs[low].stream.Wait(); close(waited) }()
	synctest.Wait()
	if outcome != "short-before" {
		select {
		case <-interrupted:
		default:
			t.Error("preparation still active")
		}
		if outcome != "short-at" {
			select {
			case <-waited:
				t.Error("Wait returned before the owner")
			default:
			}
			assertInitialBudget(t, legs[low].queue, 0)
		}
	}
	close(release)
	<-waited
	if err := <-finished; err != nil && !framing.OnlyCancellation(err, io.EOF) {
		if first != low || wantErr == nil || !errors.Is(err, wantErr) {
			t.Fatal("Finish", err)
		}
	}
	for i, leg := range legs {
		<-leg.joined
		used, err := leg.stream.Wait()
		if i == low && wantErr != nil {
			if !errors.Is(err, wantErr) {
				t.Fatal("lost owner error", err)
			}
		} else if !framing.OnlyCancellation(err, io.EOF) {
			t.Fatal("expected clean EOF", err)
		}
		want := uint64(21129 + 17 + 2*16 + 17)
		if i == first {
			want += 17
		}
		if leg.err != nil || used != want || leg.charged != want || 617+leg.holder.cost()+leg.relay.cost() != want ||
			len(leg.holder.kinds(2)) != 0 || len(leg.relay.kinds(5)) != 0 {
			t.Fatal("terminal charges", used, leg.charged, want, leg.err)
		}
		leg.cap.Release()
		assertInitialBudget(t, leg.queue, 327744)
	}
	if f.marks != 1 || f.spends != 0 || len(p.entries) != 0 {
		t.Fatal("unexpected purchase or retained pair")
	}
	assertInitialBudget(t, q, 262208)
}

func TestJoinLimitRefillStop(t *testing.T) {
	for _, stage := range []string{"owner", "selected", "deadline", "wrong-balance", "duplicate"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limits, funding, f := localFunding(0)
				release := make(chan struct{})
				if stage == "owner" || stage == "wrong-balance" {
					funding[0].receive = func(ctx context.Context, remaining uint64, token []byte) (uint64, error) {
						f.spends++
						<-release
						if stage == "wrong-balance" {
							return 32 << 20, nil
						}
						return remaining + (32 << 20), nil
					}
				}
				p, q, legs := openLimitPair(t, limits, funding)
				x, y := legs[0], legs[1]
				for range 4 {
					transferBody(t, x, y, 65520)
				}
				close(f.mark)
				synctest.Wait()
				done := make(chan error, 1)
				go func() { _, err := x.stream.Write([]byte{7}); done <- err }()
				synctest.Wait()
				s := p.entries[[32]byte{4}].sides[0]
				if f.spends != 1 || len(x.holder.kinds(16)) != 1 || s.limit != smallSide || len(done) != 0 {
					t.Fatal("missing wait")
				}
				for _, l := range legs {
					l.cap.Release()
				}
				switch stage {
				case "duplicate":
					// A second ADMIT header on the live leg cannot acquire
					// another callback, even while the first is outstanding.
					_, err := x.holder.Conn.Write(x.holder.kinds(2)[0][:16])
					if err != nil {
						t.Fatal(err)
					}
				case "wrong-balance":
					close(release)
				default:
					if stage != "owner" {
						gateOffers(x.relay, 5, release)
						close(f.spend)
						synctest.Wait()
						if len(x.relay.kinds(5)) != 1 || s.limit != smallSide+(32<<20) {
							t.Fatal("ACCEPT not selected")
						}
					}
					if stage == "deadline" {
						time.Sleep(time.Minute)
					} else {
						x.cancel()
					}
					synctest.Wait()
					assertInitialBudget(t, q, 0)
					if !s.pair.sealed || s.transfer == nil || s.transfer.cover.Protected == 0 || len(x.holder.kinds(6)) != 4 {
						t.Fatal("released or resumed before physical join")
					}
					close(release)
				}
				if err := <-done; err == nil {
					t.Fatal("resumed after stop")
				}
				for _, l := range legs {
					<-l.joined
					if l.err == nil {
						t.Fatal("clean pair after failure")
					}
					if _, err := l.stream.Wait(); err == nil {
						t.Fatal("clean holder after failure")
					}
					assertInitialBudget(t, l.queue, 327744)
				}
				assertInitialBudget(t, q, 262208)
				if f.spends != 1 || f.marks != 1 || len(x.holder.kinds(6)) != 4 || len(x.relay.kinds(15)) != 0 ||
					(stage != "selected" && stage != "deadline" && (s.limit != smallSide || len(x.relay.kinds(5)) != 0)) {
					t.Fatal("late effect", s.limit)
				}
			})
		})
	}
}
