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

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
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

func cycleToken(side, n int) []byte {
	token := bytes.Repeat([]byte{byte(0x80 + side)}, 354)
	binary.BigEndian.PutUint64(token[330:], uint64(n))
	return token
}

type cycleFunding struct {
	side          int
	marks, spends int
	tokens        [][]byte
	remaining     []uint64
	presentHook   func(context.Context, int) ([]byte, error)
	receiveHook   func(context.Context, int, uint64, []byte) (uint64, error)
}

func startCycleFunding(side, limit int, funding *[2]refillLeg) *cycleFunding {
	f := &cycleFunding{side: side}
	funding[side].present = func(ctx context.Context) ([]byte, error) {
		f.marks++
		if f.presentHook != nil {
			return f.presentHook(ctx, f.marks)
		}
		token := cycleToken(side, f.marks)
		f.tokens = append(f.tokens, bytes.Clone(token))
		return token, nil
	}
	funding[side].receive = func(ctx context.Context, remaining uint64, token []byte) (uint64, error) {
		f.spends++
		f.remaining = append(f.remaining, remaining)
		if f.receiveHook != nil {
			return f.receiveHook(ctx, f.spends, remaining, token)
		}
		if !bytes.Equal(token, cycleToken(side, f.spends)) {
			return 0, errors.New("unexpected refill token")
		}
		return remaining + (32 << 20), nil
	}
	return f
}

// driveRefillCycles exchanges exactly perDirection bytes each way, in
// chunks, and after every chunk checks both local views of both accounts.
// Any number of successful refills is allowed; every exchange must keep
// the positive <=32 MiB ADMIT remainder and <=64 MiB resulting balance.
func driveRefillCycles(t *testing.T, p *Pairing, legs [2]*limitLeg, cycles [2]*cycleFunding, limits [2]uint64, perDirection int, first int) {
	t.Helper()
	sent := [2]int{}
	check := func() {
		type view struct {
			ok          bool
			limit, used uint64
			relay       framing.JoinFeedbackSnapshot
		}
		var views [2]view
		p.mu.Lock()
		entry := p.entries[[32]byte{4}]
		if entry != nil {
			for i := range 2 {
				if s := entry.sides[i]; s != nil {
					views[i] = view{ok: true, limit: s.limit, used: s.used}
					if s.transfer != nil && s.limit >= s.used {
						views[i].relay = s.transfer.cover.FeedbackSnapshot(s.limit - s.used)
					}
				}
			}
		}
		p.mu.Unlock()
		for i := range 2 {
			f := cycles[i]
			wantLimit := limits[i] + uint64(f.spends)*(32<<20)
			if len(f.remaining) != f.spends || f.marks < f.spends || f.marks > f.spends+1 {
				t.Fatal("attempt counts", i, f.marks, f.spends)
			}
			for _, r := range f.remaining {
				if r == 0 || r > 32<<20 {
					t.Fatal("ADMIT remainder", i, r)
				}
			}
			if !views[i].ok {
				continue
			}
			if views[i].limit != wantLimit || views[i].used > views[i].limit {
				t.Fatal("limit or usage", i, views[i].limit, wantLimit, views[i].used)
			}
			balance := views[i].limit - views[i].used
			holder := legs[i].stream.FeedbackSnapshot()
			if balance == 0 || balance > 64<<20 || holder.Gross != balance || holder.Sealed {
				t.Fatal("balance", i, balance, holder)
			}
			if holder.Busy > 8<<10 || holder.Protected < 16<<10 ||
				holder.Offers[0] > 12 || holder.Offers[1] > 12 || holder.Grants[0] > 12 || holder.Grants[1] > 12 ||
				holder.Demands[0] > 12 || holder.Demands[1] > 12 {
				t.Fatal("holder feedback bounds", i, holder)
			}
			if relay := views[i].relay; relay.Protected != 0 || relay.Busy != 0 || relay.Offers != [2]uint8{} ||
				relay.Grants != [2]uint8{} || relay.Demands != [2]uint8{} {
				if relay.Busy > 8<<10 || relay.Protected < 16<<10 ||
					relay.Offers[0] > 12 || relay.Offers[1] > 12 || relay.Grants[0] > 12 || relay.Grants[1] > 12 ||
					relay.Demands[0] > 12 || relay.Demands[1] > 12 {
					t.Fatal("relay feedback bounds", i, relay)
				}
			}
			used := uint64(617 + legs[i].holder.cost() + legs[i].relay.cost())
			if views[i].used != used {
				t.Fatal("view usage", i, views[i].used, used)
			}
			if got := uint64(len(legs[i].holder.kinds(2))); got != uint64(f.spends) ||
				uint64(len(legs[i].relay.kinds(5))) != uint64(f.spends) {
				t.Fatal("exchange frames", i, len(legs[i].holder.kinds(2)), len(legs[i].relay.kinds(5)), f.spends)
			}
		}
	}
	for sent[0] < perDirection || sent[1] < perDirection {
		dir := first
		if sent[dir] >= perDirection {
			dir = 1 - dir
		}
		n := min(perDirection-sent[dir], 65520)
		transferBody(t, legs[dir], legs[1-dir], n)
		sent[dir] += n
		check()
		first = 1 - first
	}
	check()
}

func TestJoinLimitRefillCycle(t *testing.T) {
	for _, first := range []int{0, 1} {
		t.Run(fmt.Sprintf("plain/first=%d", first), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limits := [2]uint64{smallSide, smallSide}
				var funding [2]refillLeg
				var cycles [2]*cycleFunding
				for i := range 2 {
					cycles[i] = startCycleFunding(i, int(limits[i]), &funding)
				}
				p, q, legs := openLimitPair(t, limits, funding)
				driveRefillCycles(t, p, legs, cycles, limits, 9<<20, first)
				for i := range 2 {
					if cycles[i].spends < 2 || len(legs[i].holder.kinds(2)) < 2 || len(legs[i].relay.kinds(5)) < 2 {
						t.Fatal("expected at least two sequential refills", i, cycles[i].spends)
					}
					if len(legs[i].holder.kinds(14)) <= 12 || len(legs[i].relay.kinds(15)) <= 12 {
						t.Fatal("expected more than twelve controls with reuse", i,
							len(legs[i].holder.kinds(14)), len(legs[i].relay.kinds(15)), len(legs[i].holder.kinds(16)))
					}
				}
				finishLimits(t, p, q, legs)
			})
		})
	}
}

// Both sides and directions run short at once. Presentation, spend, ACCEPT
// and grant are delayed independently. Cross traffic during an exchange
// keeps its charges, positions and cover; one side's successful exchange
// changes neither the other side's limit nor its balance.
func TestJoinLimitRefillSimultaneous(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limits := [2]uint64{smallSide, smallSide}
		var funding [2]refillLeg
		var cycles [2]*cycleFunding
		var presentGate, spendGate [2]chan struct{}
		for i := range 2 {
			presentGate[i], spendGate[i] = make(chan struct{}), make(chan struct{})
		}
		for i := range 2 {
			i := i
			cycles[i] = startCycleFunding(i, int(limits[i]), &funding)
			cycles[i].presentHook = func(ctx context.Context, n int) ([]byte, error) {
				select {
				case <-presentGate[i]:
					return cycleToken(i, n), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			cycles[i].receiveHook = func(ctx context.Context, n int, remaining uint64, token []byte) (uint64, error) {
				if !bytes.Equal(token, cycleToken(i, n)) {
					return 0, errors.New("unexpected refill token")
				}
				select {
				case <-spendGate[i]:
					return remaining + (32 << 20), nil
				case <-ctx.Done():
					return 0, ctx.Err()
				}
			}
		}
		p, q, legs := openLimitPair(t, limits, funding)
		// pending counts relay-selected frames not yet received by the holder.
		account := func(i int, relayLimit, holderLimit, pending uint64) (uint64, uint64) {
			t.Helper()
			p.mu.Lock()
			side := p.entries[[32]byte{4}].sides[i]
			if side == nil || side.limit != relayLimit || side.used > side.limit ||
				side.used != uint64(617+legs[i].holder.cost()+legs[i].relay.cost()) ||
				side.used < pending {
				p.mu.Unlock()
				t.Fatal("account", i, relayLimit)
			}
			limit, used := side.limit, side.used
			p.mu.Unlock()
			holder := legs[i].stream.FeedbackSnapshot()
			if holder.Gross != holderLimit-(used-pending) {
				t.Fatal("holder view", i, holder, holderLimit-(used-pending))
			}
			return limit, used
		}
		transferBody(t, legs[0], legs[1], 65520)
		if cycles[0].marks != 1 || cycles[1].marks != 1 || cycles[0].spends != 0 || cycles[1].spends != 0 ||
			len(legs[0].holder.kinds(2)) != 0 || len(legs[1].holder.kinds(2)) != 0 ||
			len(legs[0].relay.kinds(5)) != 0 || len(legs[1].relay.kinds(5)) != 0 {
			t.Fatal("simultaneous preparation", cycles[0].marks, cycles[1].marks)
		}
		account(0, limits[0], limits[0], 0)
		account(1, limits[1], limits[1], 0)

		// Only side 0 presents and spends; side 1 stays blocked.
		close(presentGate[0])
		synctest.Wait()
		if cycles[0].marks != 1 || cycles[0].spends != 1 || cycles[1].marks != 1 || cycles[1].spends != 0 ||
			len(legs[0].holder.kinds(2)) != 1 || len(legs[1].holder.kinds(2)) != 0 ||
			len(legs[0].relay.kinds(5)) != 0 || len(legs[1].relay.kinds(5)) != 0 {
			t.Fatal("independent presentation", cycles[0].marks, cycles[0].spends, cycles[1].marks, cycles[1].spends)
		}
		account(0, limits[0], limits[0], 0)
		account(1, limits[1], limits[1], 0)

		// Reverse traffic and its control pass while side 0 is presenting
		// and side 1 is still preparing.
		transferBody(t, legs[1], legs[0], 183)
		account(0, limits[0], limits[0], 0)
		account(1, limits[1], limits[1], 0)

		close(presentGate[1])
		synctest.Wait()
		if cycles[0].spends != 1 || cycles[1].spends != 1 ||
			len(legs[0].holder.kinds(2)) != 1 || len(legs[1].holder.kinds(2)) != 1 ||
			len(legs[0].relay.kinds(5)) != 0 || len(legs[1].relay.kinds(5)) != 0 {
			t.Fatal("both spends pending", cycles[0].spends, cycles[1].spends)
		}
		account(0, limits[0], limits[0], 0)
		account(1, limits[1], limits[1], 0)

		acceptGate := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
		for i := range 2 {
			gateOffers(legs[i].relay, 5, acceptGate[i])
		}
		close(spendGate[0])
		synctest.Wait()
		// Relay side 0 installed its increment and selected ACCEPT, but the
		// physical ACCEPT is held. Holder 0 and all of side 1 are unchanged.
		account(0, limits[0]+(32<<20), limits[0], 21)
		account(1, limits[1], limits[1], 0)
		if cycles[0].spends != 1 || cycles[1].spends != 1 ||
			len(legs[0].relay.kinds(5)) != 1 || len(legs[1].relay.kinds(5)) != 0 {
			t.Fatal("delayed ACCEPT", cycles[0].spends, legs[0].relay.kinds(5))
		}
		// More forward traffic crosses the preparation and exchange.
		transferBody(t, legs[0], legs[1], 65520)
		account(0, limits[0]+(32<<20), limits[0], 21)
		account(1, limits[1], limits[1], 0)

		close(acceptGate[0])
		synctest.Wait()
		account(0, limits[0]+(32<<20), limits[0]+(32<<20), 0)
		beforeLimit, beforeUsed := account(0, limits[0]+(32<<20), limits[0]+(32<<20), 0)
		_ = beforeUsed

		// Side 1 spends now; side 0 must not change at all.
		close(spendGate[1])
		synctest.Wait()
		account(0, beforeLimit, beforeLimit, 0)
		account(1, limits[1]+(32<<20), limits[1], 21)
		limitAfter, usedAfter := account(0, beforeLimit, beforeLimit, 0)
		if limitAfter != beforeLimit || (limitAfter-usedAfter) > 64<<20 {
			t.Fatal("side 1 changed side 0", limitAfter, usedAfter)
		}

		close(acceptGate[1])
		synctest.Wait()
		for i := range 2 {
			account(i, limits[i]+(32<<20), limits[i]+(32<<20), 0)
			if cycles[i].marks != 1 || cycles[i].spends != 1 || len(legs[i].holder.kinds(2)) != 1 || len(legs[i].relay.kinds(5)) != 1 {
				t.Fatal("unexpected extra exchange", i, cycles[i].marks, cycles[i].spends)
			}
		}

		// Delay the next grant in one direction; the blocked writer adds no
		// data until it arrives, then the opposite reader finishes with
		// exact accounts and both directions still carry traffic.
		grantGate := make(chan struct{})
		legs[0].relay.mu.Lock()
		legs[0].relay.hold = func(b []byte) {
			if b[6] == 15 {
				<-grantGate
			}
		}
		legs[0].relay.mu.Unlock()
		limitsBefore := [2]uint64{limits[0] + (32 << 20), limits[1] + (32 << 20)}
		spendsBefore := [2]int{cycles[0].spends, cycles[1].spends}
		want := bytes.Repeat([]byte{0x44}, 400<<10)
		done := make(chan error, 2)
		go func() {
			n, err := legs[0].stream.Write(want)
			if n != len(want) {
				err = errors.Join(err, io.ErrShortWrite)
			}
			done <- err
		}()
		go func() {
			got := make([]byte, len(want))
			_, err := io.ReadFull(legs[1].stream, got)
			if err == nil && !bytes.Equal(got, want) {
				err = errors.New("delivered bytes differ")
			}
			done <- err
		}()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatal("completed before delayed grant", err)
		default:
		}
		if legs[0].stream.FeedbackSnapshot().Sealed || legs[0].stream.FeedbackSnapshot().Gross == 0 {
			t.Fatal("grant before release")
		}
		p.mu.Lock()
		for i := range 2 {
			side := p.entries[[32]byte{4}].sides[i]
			if side.limit != limitsBefore[i] || cycles[i].spends != spendsBefore[i] {
				p.mu.Unlock()
				t.Fatal("delayed grant changed an account", i, side.limit, cycles[i].spends)
			}
		}
		p.mu.Unlock()
		close(grantGate)
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal("resume", err)
			}
		}
		synctest.Wait()
		transferBody(t, legs[1], legs[0], 183)
		account(0, limits[0]+(32<<20), limits[0]+(32<<20), 0)
		account(1, limits[1]+(32<<20), limits[1]+(32<<20), 0)
		finishLimits(t, p, q, legs)
	})
}

func finishNestedLimits(t *testing.T, legs [2]*nestedLeg) {
	t.Helper()
	var b [1]byte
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
	if err := legs[0].h.Finish(); err != nil && !errors.Is(err, io.EOF) {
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
			actual := observed.Data[0] + observed.Data[1] + observed.Other[0] + observed.Other[1]
			if actual != projected || totals[level] != projected+controls {
				t.Fatal("nested debits", level, totals[level], projected, controls, observed)
			}
		}
		side.capacity.Release()
		assertInitialBudget(t, side.queue, 1015808)
	}
	assertInitialBudget(t, legs[0].shared, 262208)
}

func TestJoinLimitRefillSimultaneousNested(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limits := [2]uint64{smallSide, smallSide}
		var funding [2]refillLeg
		var cycles [2]*cycleFunding
		var presentGate, spendGate [2]chan struct{}
		for i := range 2 {
			presentGate[i], spendGate[i] = make(chan struct{}), make(chan struct{})
		}
		for i := range 2 {
			i := i
			cycles[i] = startCycleFunding(i, int(limits[i]), &funding)
			cycles[i].presentHook = func(ctx context.Context, n int) ([]byte, error) {
				select {
				case <-presentGate[i]:
					return cycleToken(i, n), nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			cycles[i].receiveHook = func(ctx context.Context, n int, remaining uint64, token []byte) (uint64, error) {
				if !bytes.Equal(token, cycleToken(i, n)) {
					return 0, errors.New("unexpected refill token")
				}
				select {
				case <-spendGate[i]:
					return remaining + (32 << 20), nil
				case <-ctx.Done():
					return 0, ctx.Err()
				}
			}
		}
		legs := openNestedPair(t, limits, false, funding)
		pair := legs[0].pair
		account := func(i int, relayLimit, holderLimit, pending uint64) {
			t.Helper()
			pair.mu.Lock()
			side := pair.entries[[32]byte{4}].sides[i]
			if side == nil || side.limit != relayLimit || side.used > side.limit {
				pair.mu.Unlock()
				t.Fatal("account", i, relayLimit)
			}
			used := side.used
			pair.mu.Unlock()
			wireTotal := uint64(617 + legs[i].wire.sent + legs[i].wire.received)
			if used != wireTotal+pending {
				t.Fatal("nested usage", i, used, wireTotal, pending)
			}
			holder := legs[i].h.FeedbackSnapshot()
			if holder.Gross != holderLimit-wireTotal {
				t.Fatal("nested holder view", i, holder, holderLimit-wireTotal)
			}
		}
		nestedBody(t, legs[0], legs[1], 65520)
		if cycles[0].marks != 1 || cycles[1].marks != 1 || cycles[0].spends != 0 || cycles[1].spends != 0 ||
			legs[0].wire.in[2] != 0 || legs[1].wire.in[2] != 0 || legs[0].wire.out[5] != 0 || legs[1].wire.out[5] != 0 {
			t.Fatal("nested simultaneous preparation")
		}
		account(0, limits[0], limits[0], 0)
		account(1, limits[1], limits[1], 0)

		close(presentGate[0])
		synctest.Wait()
		if cycles[0].spends != 1 || cycles[1].spends != 0 || legs[0].wire.in[2] != 1 || legs[1].wire.in[2] != 0 ||
			legs[0].wire.out[5] != 0 || legs[1].wire.out[5] != 0 {
			t.Fatal("nested independent presentation")
		}
		account(0, limits[0], limits[0], 0)
		account(1, limits[1], limits[1], 0)

		nestedBody(t, legs[1], legs[0], 183)
		account(0, limits[0], limits[0], 0)
		account(1, limits[1], limits[1], 0)

		close(presentGate[1])
		synctest.Wait()
		if cycles[0].spends != 1 || cycles[1].spends != 1 || legs[0].wire.in[2] != 1 || legs[1].wire.in[2] != 1 ||
			legs[0].wire.out[5] != 0 || legs[1].wire.out[5] != 0 {
			t.Fatal("nested both spends pending")
		}
		account(0, limits[0], limits[0], 0)
		account(1, limits[1], limits[1], 0)

		acceptGate := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
		for i := range 2 {
			i := i
			legs[i].wire.gate(func(b []byte) {
				if b[6] == 5 {
					<-acceptGate[i]
				}
			})
		}
		close(spendGate[0])
		synctest.Wait()
		account(0, limits[0]+(32<<20), limits[0], 21)
		account(1, limits[1], limits[1], 0)
		if cycles[0].spends != 1 || cycles[1].spends != 1 || legs[0].wire.out[5] != 1 || legs[1].wire.out[5] != 0 {
			t.Fatal("nested delayed ACCEPT")
		}
		nestedBody(t, legs[0], legs[1], 65520)
		account(0, limits[0]+(32<<20), limits[0], 21)
		account(1, limits[1], limits[1], 0)

		close(acceptGate[0])
		synctest.Wait()
		account(0, limits[0]+(32<<20), limits[0]+(32<<20), 0)

		close(spendGate[1])
		synctest.Wait()
		account(0, limits[0]+(32<<20), limits[0]+(32<<20), 0)
		account(1, limits[1]+(32<<20), limits[1], 21)
		close(acceptGate[1])
		synctest.Wait()
		for i := range 2 {
			account(i, limits[i]+(32<<20), limits[i]+(32<<20), 0)
			if cycles[i].marks != 1 || cycles[i].spends != 1 || legs[i].wire.in[2] != 1 || legs[i].wire.out[5] != 1 {
				t.Fatal("nested extra exchange", i)
			}
		}

		grantGate := make(chan struct{})
		legs[0].wire.gate(func(b []byte) {
			if b[6] == 15 {
				<-grantGate
			}
		})
		want := bytes.Repeat([]byte{0x66}, 400<<10)
		done := make(chan error, 2)
		go func() {
			n, err := legs[0].h.Write(want)
			if n != len(want) {
				err = errors.Join(err, io.ErrShortWrite)
			}
			done <- err
		}()
		go func() {
			got := make([]byte, len(want))
			_, err := io.ReadFull(legs[1].h, got)
			if err == nil && !bytes.Equal(got, want) {
				err = errors.New("delivered bytes differ")
			}
			done <- err
		}()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatal("nested completed before delayed grant", err)
		default:
		}
		if legs[0].h.FeedbackSnapshot().Sealed || cycles[0].spends != 1 || cycles[1].spends != 1 {
			t.Fatal("nested grant release state")
		}
		close(grantGate)
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal("nested resume", err)
			}
		}
		synctest.Wait()
		for i := range 2 {
			account(i, limits[i]+(32<<20), limits[i]+(32<<20), 0)
		}
		nestedBody(t, legs[1], legs[0], 183)
		finishNestedLimits(t, legs)
	})
}

func TestJoinLimitRefillCycleNested(t *testing.T) {
	for _, first := range []int{0, 1} {
		t.Run(fmt.Sprintf("nested/first=%d", first), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				limits := [2]uint64{smallSide, smallSide}
				var funding [2]refillLeg
				var cycles [2]*cycleFunding
				for i := range 2 {
					cycles[i] = startCycleFunding(i, int(limits[i]), &funding)
				}
				legs := openNestedPair(t, limits, false, funding)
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
					l.wire.onSample(func() {
						peaks[i][0].observe(l.h.FeedbackSnapshot())
						pair.mu.Lock()
						side := entry.sides[l.side]
						var relay framing.JoinFeedbackSnapshot
						if side != nil && side.transfer != nil && side.limit >= side.used {
							relay = side.transfer.cover.FeedbackSnapshot(side.limit - side.used)
						}
						pair.mu.Unlock()
						peaks[i][1].observe(relay)
					})
				}
				check := func() {
					pair.mu.Lock()
					defer pair.mu.Unlock()
					for i := range 2 {
						f := cycles[i]
						wantLimit := limits[i] + uint64(f.spends)*(32<<20)
						if len(f.remaining) != f.spends || f.marks < f.spends || f.marks > f.spends+1 {
							t.Fatal("attempt counts", i, f.marks, f.spends)
						}
						for _, r := range f.remaining {
							if r == 0 || r > 32<<20 {
								t.Fatal("ADMIT remainder", i, r)
							}
						}
						s := entry.sides[i]
						if s == nil || s.limit != wantLimit || s.used > s.limit {
							t.Fatal("limit or usage", i, wantLimit)
						}
						balance := s.limit - s.used
						holder := legs[i].h.FeedbackSnapshot()
						if balance == 0 || balance > 64<<20 || holder.Gross != balance || holder.Sealed {
							t.Fatal("balance", i, balance, holder)
						}
						if uint64(617+legs[i].wire.sent+legs[i].wire.received) != s.used {
							t.Fatal("view usage", i, s.used, legs[i].wire.sent, legs[i].wire.received)
						}
						if uint64(legs[i].wire.in[2]) != uint64(f.spends) || uint64(legs[i].wire.out[5]) != uint64(f.spends) {
							t.Fatal("exchange frames", i, legs[i].wire.in[2], legs[i].wire.out[5], f.spends)
						}
					}
				}
				sent := [2]int{}
				const perDirection = 9 << 20
				for sent[0] < perDirection || sent[1] < perDirection {
					dir := first
					if sent[dir] >= perDirection {
						dir = 1 - dir
					}
					n := min(perDirection-sent[dir], 65520)
					nestedBody(t, legs[dir], legs[1-dir], n)
					sent[dir] += n
					check()
					first = 1 - first
				}
				check()
				for _, l := range legs {
					l.wire.onSample(nil)
				}
				for i := range 2 {
					if cycles[i].spends < 2 {
						t.Fatal("expected at least two sequential nested refills", i, cycles[i].spends)
					}
					if legs[i].wire.in[ardp.KindJoinOffer] <= 12 || legs[i].wire.out[ardp.KindJoinGrant] <= 12 {
						t.Fatal("expected more than twelve nested controls with reuse", i,
							legs[i].wire.in[ardp.KindJoinOffer], legs[i].wire.out[ardp.KindJoinGrant], legs[i].wire.in[ardp.KindJoinDemand])
					}
					for kind := range 2 {
						peaks[i][kind].checkBounds(t, i, kind)
					}
				}
				var b [1]byte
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
				if err := legs[0].h.Finish(); err != nil && !errors.Is(err, io.EOF) {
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
					// Two ADMIT/ACCEPT exchanges crossed both nested levels.
					if w.in[2] < 2 || w.out[5] < 2 {
						t.Fatal("missing repeated exchange", w.in[2], w.out[5])
					}
				}
				synctest.Wait()
				for _, side := range legs {
					w := side.wire
					totals := side.totals()
					for level, observed := range side.receipts() {
						projected := w.sent + w.received + uint64((w.recordsIn+w.recordsOut)*38*(level+1))
						controls := observed.Credit[0] + observed.Credit[1] + observed.Terminal[0] + observed.Terminal[1]
						actual := observed.Data[0] + observed.Data[1] + observed.Other[0] + observed.Other[1]
						if actual != projected || totals[level] != projected+controls {
							t.Fatal("nested debits", level, totals[level], projected, controls, observed)
						}
					}
					side.capacity.Release()
					assertInitialBudget(t, side.queue, 1015808)
				}
				assertInitialBudget(t, legs[0].shared, 262208)
			})
		})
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
