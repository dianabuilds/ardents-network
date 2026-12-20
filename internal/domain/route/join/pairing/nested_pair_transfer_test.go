//go:build join_limits

package pairing

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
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

// Sustained nested TLS exchange beyond twelve control obligations per kind
// and direction. Both real levels carry exact bytes and report exact parent
// debits, queue return and a preserved sibling.
func TestJoinLimitNestedSustainedDuplex(t *testing.T) {
	for _, siblings := range []bool{false, true} {
		t.Run(fmt.Sprintf("siblings=%t", siblings), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				legs := startNestedPair(t, 32<<20, siblings)
				const size = 4<<20 + 131072
				want := [2][]byte{bytes.Repeat([]byte{0x5a}, size), bytes.Repeat([]byte{0xa5}, size)}
				type outcome struct {
					err  error
					read bool
				}
				done := make(chan outcome, 4)
				for i := range 2 {
					go func() {
						n, err := legs[i].h.Write(want[i])
						if n != len(want[i]) {
							err = errors.Join(err, io.ErrShortWrite)
						}
						done <- outcome{err: err}
					}()
					go func() {
						got := make([]byte, size)
						_, err := io.ReadFull(legs[i].h, got)
						if err == nil && !bytes.Equal(got, want[1-i]) {
							err = errors.New("delivered bytes differ")
						}
						done <- outcome{err: err, read: true}
					}()
				}
				for range 4 {
					if o := <-done; o.err != nil {
						t.Fatal("transfer", o.read, o.err)
					}
				}
				synctest.Wait()
				for i, l := range legs {
					if l.wire.in[ardp.KindJoinOffer] <= 12 || l.wire.out[ardp.KindJoinGrant] <= 12 {
						t.Fatal("more than twelve controls expected", i, l.wire.in[14], l.wire.out[15])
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
