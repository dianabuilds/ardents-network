//go:build join_limits

package pairing

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/synctest"
)

// The local stream starts with exactly M after RESULT, not a smaller right.
// Only one already admitted balance is low. Neither test owner can issue
// grant frames, alter stream state or return a real Admission Grant.
const smallSide = 21129 + 606208

type localPurchase struct {
	mark, spend   chan struct{}
	marks, spends int
	remaining     uint64
}

func localFunding(index int) ([2]uint64, [2]refillLeg, *localPurchase) {
	f := &localPurchase{mark: make(chan struct{}), spend: make(chan struct{})}
	limits := [2]uint64{32 << 20, 32 << 20}
	limits[index] = smallSide
	var funding [2]refillLeg
	funding[index].present = func(ctx context.Context) ([]byte, error) {
		f.marks++
		select {
		case <-f.mark:
			return bytes.Repeat([]byte{0xa6}, 354), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	funding[index].receive = func(ctx context.Context, remaining uint64, token []byte) (uint64, error) {
		f.spends++
		f.remaining = remaining
		if !bytes.Equal(token, bytes.Repeat([]byte{0xa6}, 354)) {
			return 0, errors.New("different local presentation")
		}
		select {
		case <-f.spend:
			return remaining + (32 << 20), nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	return limits, funding, f
}

func TestJoinLimitRefillAccept(t *testing.T) {
	for sender := range 2 {
		for low := range 2 {
			t.Run(fmt.Sprintf("sender%d/low%d", sender, low), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					limits, funding, f := localFunding(low)
					p, q, legs := openLimitPair(t, limits, funding)
					x, y := legs[sender], legs[1-sender]
					l := legs[low]
					sides := p.entries[[32]byte{4}].sides
					s := sides[low]
					if f.marks != 0 || !s.barrier || !sides[1-low].barrier {
						t.Fatal("idle purchase or missing results")
					}
					transferBody(t, x, y, 65520)
					if f.marks != 1 || len(l.holder.kinds(2)) != 0 {
						t.Fatal("presentation boundary")
					}
					close(f.mark)
					synctest.Wait()
					admit := append([]byte("ARDP\x00\x03\x02\x00\x00\x00\x00\x00\x00\x00\x01\x63\x02"), bytes.Repeat([]byte{0xa6}, 354)...)
					if got := l.holder.kinds(2); len(got) != 1 || !bytes.Equal(got[0], admit) || f.spends != 1 ||
						f.remaining != smallSide-21129-65536-371 || s.limit != smallSide || s.used != smallSide-f.remaining {
						t.Fatal("ADMIT or old balance", f.spends, f.remaining, s.used)
					}
					// Both pumps still own their original holds. Cross the
					// pending admission with reverse traffic and more payload.
					transferBody(t, y, x, 183)
					for range 3 {
						transferBody(t, x, y, 65520)
					}
					done := make(chan error, 1)
					go func() { _, err := x.stream.Write([]byte{87}); done <- err }()
					relayed := 0
					if low != sender {
						relayed = 1
					}
					wait := func() {
						t.Helper()
						synctest.Wait()
						if len(done) != 0 || len(x.holder.kinds(6)) != 4 || len(y.holder.kinds(6)) != 1 ||
							len(x.holder.kinds(16)) != 1 || len(y.relay.kinds(16)) != relayed {
							t.Fatal("unexpected progress or repeated demand")
						}
					}
					wait()
					direction := 0
					if low == sender {
						direction = 1
					}
					if s.transfer.cover.Remaining(direction) != 0 || len(l.holder.kinds(14)) != 0 ||
						len(x.relay.kinds(15)) != 0 || s.limit != smallSide || s.used != 617+l.holder.cost()+l.relay.cost() {
						t.Fatal("deficit", s.transfer.cover, s.used)
					}
					before := s.used
					accept, grant := make(chan struct{}), make(chan struct{})
					l.relay.mu.Lock()
					l.relay.hold = func(b []byte) {
						if b[6] == 5 {
							<-accept
						}
						if b[6] == 15 {
							<-grant
						}
					}
					l.relay.mu.Unlock()
					if low != sender {
						gateOffers(x.relay, 15, grant)
					}
					close(f.spend)
					wait()
					wantAccept := []byte("ARDP\x00\x03\x05\x00\x00\x00\x00\x00\x00\x00\x00\x05\x00\x00\x01\x00\x00")
					if got := l.relay.kinds(5); len(got) != 1 || !bytes.Equal(got[0], wantAccept) ||
						s.limit != smallSide+(32<<20) || s.used != before+21 || s.transfer.cover.End[direction] != 524288 ||
						len(l.holder.kinds(14)) != 0 || len(x.relay.kinds(15)) != 0 {
						t.Fatal("ACCEPT must be the last missing event", s.limit, s.used, s.transfer.cover)
					}
					close(accept)
					wait()
					offers, grants := l.holder.kinds(14), x.relay.kinds(15)
					if len(offers) != 1 || binary.BigEndian.Uint64(offers[0][16+8*(1-direction):]) != 524288 ||
						len(grants) != 1 || binary.BigEndian.Uint64(grants[0][16:]) != 524288 {
						t.Fatal("new offer and intersection", len(offers), len(grants))
					}
					close(grant)
					var b [1]byte
					if _, err := io.ReadFull(y.stream, b[:]); err != nil || b[0] != 87 {
						t.Fatal("resume", err)
					}
					if err := <-done; err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
					if f.marks != 1 || f.spends != 1 || len(x.holder.kinds(16)) != 1 || len(x.relay.kinds(15)) != 1 ||
						sides[1-low].limit != 32<<20 || len(legs[1-low].holder.kinds(2)) != 0 ||
						sides[sender].transfer.cover.Position[1] != 262161 {
						t.Fatal("purchase, grant or position")
					}
					finishLimits(t, p, q, legs)
				})
			})
		}
	}
}

func TestJoinLimitRefillNested(t *testing.T) {
	for sender := range 2 {
		for low := range 2 {
			t.Run(fmt.Sprintf("sender%d/low%d", sender, low), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					limits, funding, f := localFunding(low)
					legs := openNestedPair(t, limits, false, funding)
					x, y, l := legs[sender], legs[1-sender], legs[low]
					nestedBody(t, x, y, 65520)
					close(f.mark)
					synctest.Wait()
					if f.remaining != smallSide-21129-65536-371 {
						t.Fatal("ADMIT", f.remaining)
					}
					nestedBody(t, y, x, 183)
					for range 3 {
						nestedBody(t, x, y, 65520)
					}
					done := make(chan error, 1)
					go func() { _, err := x.h.Write([]byte{99}); done <- err }()
					synctest.Wait()
					accept, grant := make(chan struct{}), make(chan struct{})
					l.wire.gate(func(b []byte) {
						if b[6] == 5 {
							<-accept
						}
					})
					x.wire.grant = grant
					close(f.spend)
					synctest.Wait()
					if len(done) != 0 || x.wire.in[6] != 4 || x.wire.in[16] != 1 || y.wire.in[6] != 1 ||
						l.wire.in[2] != 1 || l.wire.out[5] != 1 || l.wire.in[14] != 0 || x.wire.out[15] != 0 {
						t.Fatal("not held on ACCEPT", l.wire.in, l.wire.out)
					}
					close(accept)
					synctest.Wait()
					if len(done) != 0 || l.wire.in[14] != 1 || x.wire.firstGrant != 524288 || x.wire.in[6] != 4 {
						t.Fatal("grant", x.wire.firstGrant)
					}
					close(grant)
					var b [1]byte
					if _, err := io.ReadFull(y.h, b[:]); err != nil || b[0] != 99 {
						t.Fatal("delivery", err)
					}
					if err := <-done; err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
					if f.marks != 1 || f.spends != 1 || x.wire.in[16] != 1 || x.wire.out[15] != 1 {
						t.Fatal("repeated exchange")
					}
					for _, side := range legs {
						if err := side.h.CloseWrite(); err != nil {
							t.Fatal(err)
						}
					}
					for _, side := range legs {
						if _, err := side.h.Read(b[:]); err != io.EOF {
							t.Fatal(err)
						}
					}
					synctest.Wait()
					if err := x.h.Finish(); err != nil && !errors.Is(err, io.EOF) {
						t.Fatal(err)
					}
					for _, side := range legs {
						if err := <-side.done; err != nil {
							t.Fatal(err)
						}
						used, err := side.h.Wait()
						w := side.wire
						if !errors.Is(err, io.EOF) || used != side.used || used != 617+w.sent+w.received {
							t.Fatal("joined", err, used, side.used)
						}
					}
					synctest.Wait()
					for _, side := range legs {
						w := side.wire
						totals := side.totals()
						for level, observed := range side.receipts() {
							projected := w.sent + w.received + uint64((w.recordsIn+w.recordsOut)*38*(level+1))
							controls := observed.Credit[0] + observed.Credit[1] + observed.Terminal[0] + observed.Terminal[1]
							if totals[level] != projected+controls {
								t.Fatal("nested debits", level, totals[level], projected, controls)
							}
						}
					}
				})
			})
		}
	}
}
