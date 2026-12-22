//go:build join_limits

package pairing

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	channel "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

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
				for i, n := range []int{65536, 65504, 65536, 65504} {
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
				want := bytes.Repeat([]byte{33}, 131072-2*16)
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
				if x.wire.out[15] != 1 || x.wire.firstGrant != 393216 || x.wire.in[6] != 4 {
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

// Sustained nested TLS exchange beyond twelve control obligations per kind
// and direction. Both real levels carry exact bytes and report exact parent
// debits, queue return and a preserved sibling. Live sampling bounds the
// simultaneous slots, 8 KiB busy coverage and 16 KiB protected floor.
type nestedTransferPeak struct {
	mu              sync.Mutex
	offers, grants  [2]uint8
	demands         [2]uint8
	total           int
	busy, protected uint64
	samples         int
	allKinds        bool
}

func (p *nestedTransferPeak) observe(s channel.JoinFeedbackSnapshot) {
	if s.Protected == 0 && s.Busy == 0 && s.Offers == [2]uint8{} && s.Grants == [2]uint8{} && s.Demands == [2]uint8{} {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.samples++
	total := 0
	for d := range 2 {
		p.offers[d] = max(p.offers[d], s.Offers[d])
		p.grants[d] = max(p.grants[d], s.Grants[d])
		p.demands[d] = max(p.demands[d], s.Demands[d])
		total += int(s.Offers[d]) + int(s.Grants[d]) + int(s.Demands[d])
	}
	p.total = max(p.total, total)
	if s.Offers[0]|s.Offers[1] != 0 && s.Grants[0]|s.Grants[1] != 0 && s.Demands[0]|s.Demands[1] != 0 {
		p.allKinds = true
	}
	p.busy = max(p.busy, s.Busy)
	if p.protected == 0 || s.Protected < p.protected {
		p.protected = s.Protected
	}
}

func (p *nestedTransferPeak) checkBounds(t *testing.T, leg, kind int) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.samples == 0 {
		t.Fatal("no live samples", leg, kind)
	}
	if p.busy > 8<<10 || p.protected < 16<<10 {
		t.Fatalf("leg %d view %d busy/floor %d/%d", leg, kind, p.busy, p.protected)
	}
	for d := range 2 {
		if p.offers[d] > 12 || p.grants[d] > 12 || p.demands[d] > 12 {
			t.Fatalf("leg %d view %d peak slots %v/%v/%v", leg, kind, p.offers, p.grants, p.demands)
		}
	}
}

func (p *nestedTransferPeak) check(t *testing.T, leg, kind int) {
	t.Helper()
	p.checkBounds(t, leg, kind)
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.allKinds {
		t.Fatalf("leg %d view %d missing control classes", leg, kind)
	}
}

func TestJoinLimitNestedSustainedDuplex(t *testing.T) {
	for _, siblings := range []bool{false, true} {
		for _, first := range []int{0, 1} {
			t.Run(fmt.Sprintf("siblings=%t/first=%d", siblings, first), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					legs := startNestedPair(t, 32<<20, siblings)
					pair := legs[0].pair
					pair.mu.Lock()
					entry := pair.entries[[32]byte{4}]
					pair.mu.Unlock()
					if entry == nil {
						t.Fatal("pair entry")
					}
					var peaks [2][2]nestedTransferPeak
					for i, l := range legs {
						i, l := i, l
						l.wire.first = make(chan struct{})
						l.wire.later = l.wire.first
						l.wire.onSample(func() {
							peaks[i][0].observe(l.h.FeedbackSnapshot())
							pair.mu.Lock()
							side := entry.sides[l.side]
							var relay channel.JoinFeedbackSnapshot
							if side != nil && side.transfer != nil && side.limit >= side.used {
								relay = side.transfer.cover.FeedbackSnapshot(side.limit - side.used)
							}
							pair.mu.Unlock()
							peaks[i][1].observe(relay)
						})
					}
					const size = 4<<20 + 131072
					want := [2][]byte{bytes.Repeat([]byte{0x5a}, size), bytes.Repeat([]byte{0xa5}, size)}
					type outcome struct {
						err  error
						read bool
					}
					done := make(chan outcome, 4)
					write := func(i int) {
						go func() {
							n, err := legs[i].h.Write(want[i])
							if n != len(want[i]) {
								err = errors.Join(err, io.ErrShortWrite)
							}
							done <- outcome{err: err}
						}()
					}
					read := func(i int) {
						go func() {
							got := make([]byte, size)
							_, err := io.ReadFull(legs[i].h, got)
							if err == nil && !bytes.Equal(got, want[1-i]) {
								err = errors.New("delivered bytes differ")
							}
							done <- outcome{err: err, read: true}
						}()
					}
					write(first)
					synctest.Wait()
					write(1 - first)
					read(0)
					read(1)

					// Let both writers exhaust available credit before accepting
					// another OFFER on each leg. Immediate feedback can avoid
					// DEMAND altogether. Exercise 32 such turns, then let the
					// remaining offers and close proceed without a gate.
					for range 32 {
						synctest.Wait()
						for _, l := range legs {
							select {
							case l.wire.first <- struct{}{}:
							default:
							}
						}
					}
					for _, l := range legs {
						close(l.wire.first)
					}
					for range 4 {
						if o := <-done; o.err != nil {
							t.Fatal("transfer", o.read, o.err)
						}
					}
					synctest.Wait()
					for _, l := range legs {
						l.wire.onSample(nil)
					}
					for i, l := range legs {
						if l.wire.in[ardp.KindJoinOffer] <= 12 || l.wire.out[ardp.KindJoinGrant] <= 12 ||
							l.wire.in[ardp.KindJoinDemand] <= 12 {
							t.Fatal("more than twelve controls expected", i, l.wire.in[14], l.wire.out[15], l.wire.in[16], l.wire.out[16])
						}
						t.Logf("leg %d wire offers=%d grants=%d demands=%d (in/out)", i, l.wire.in[ardp.KindJoinOffer], l.wire.out[ardp.KindJoinGrant], l.wire.in[ardp.KindJoinDemand]+l.wire.out[ardp.KindJoinDemand])
						for kind := range 2 {
							peaks[i][kind].check(t, i, kind)
							p := &peaks[i][kind]
							t.Logf("leg %d view %d peak offers=%v grants=%v demands=%v total=%d busy=%d floor=%d samples=%d", i, kind, p.offers, p.grants, p.demands, p.total, p.busy, p.protected, p.samples)
						}
					}
					for _, l := range legs {
						if err := l.h.CloseWrite(); err != nil {
							t.Fatal(err)
						}
					}
					for _, l := range legs {
						if _, err := l.h.Read(make([]byte, 1)); err != io.EOF {
							t.Fatal("EOF", err)
						}
					}
					if err := legs[0].h.Finish(); err != nil && !errors.Is(err, io.EOF) {
						t.Fatal("finish", err)
					}
					for _, l := range legs {
						if err := <-l.done; err != nil {
							t.Fatal("relay", err)
						}
						used, herr := l.h.Wait()
						if !errors.Is(herr, io.EOF) || used != 617+l.wire.sent+l.wire.received || used != l.used {
							t.Fatal("joined", herr, used, l.used)
						}
					}
					synctest.Wait()
					for i, l := range legs {
						for level, observed := range l.receipts() {
							projected := l.wire.sent + l.wire.received + uint64((l.wire.recordsIn+l.wire.recordsOut)*(level+1)*38)
							controls := observed.Credit[0] + observed.Credit[1] + observed.Terminal[0] + observed.Terminal[1]
							actual := observed.Data[0] + observed.Data[1] + observed.Other[0] + observed.Other[1]
							if actual != projected || l.totals()[level] != projected+controls {
								t.Fatal("whole path including controls", i, level, l.totals(), observed, projected)
							}
						}
					}
					if siblings {
						for _, l := range legs {
							l.checkNeighbor()
						}
					}
					for _, l := range legs {
						l.capacity.Release()
						assertInitialBudget(t, l.queue, 1015808)
					}
					assertInitialBudget(t, legs[0].shared, 262208)
				})
			})
		}
	}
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
		y.wire.first, y.wire.later, x.wire.grant = make(chan struct{}), make(chan struct{}), make(chan struct{})
		for _, n := range []int{65536, 65504, 65536, 65504} {
			nestedBody(t, x, y, n)
		}
		demand := make(chan error, 1)
		go func() { _, err := x.h.Write([]byte{7}); demand <- err }()
		synctest.Wait()
		close(y.wire.first)
		synctest.Wait()
		if x.wire.in[16] != 1 || x.wire.firstGrant != 393216 {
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
		close(y.wire.later)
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
			if _, err := l.h.Write(make([]byte, 65504)); err != nil {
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
			if _, err := io.ReadFull(l.h, make([]byte, 65504)); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		for _, l := range legs {
			l.wire.gate(nil)
		}
		for _, n := range []int{65536, 65504} {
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
