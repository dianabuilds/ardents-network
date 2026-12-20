package pairing

import (
	"math"
	"testing"
)

func writeGrant(t *testing.T, p *fundedPair, dir int, end uint64) {
	t.Helper()
	if p.selectGrant(dir) != end || !p.admitGrant(dir) || !p.finishGrant(dir) {
		t.Fatal("grant write", end)
	}
}

// Pair-side oracle for the holder's delayed offer trace. There is no
// cross-package test connection or assumption that an output was applied.
func TestFundedDelayedHolderOffer(t *testing.T) {
	for x := range 2 {
		y := 1 - x
		p := newFundedPair(32<<20, 32<<20)
		d := &p.flow[x]
		for i, n := range []uint64{65536, 65536, 65536, 65472} {
			if !p.frame(x, n) || !p.forward(x) {
				t.Fatal("frame", i)
			}
			if i == 1 && (d.ingress != 131104 || !p.cover(x, 393248, 393248) || !p.offer(x, 393248, 262144)) {
				t.Fatal("early sender offer")
			}
			if _, _, end := p.progress(x); end != 0 {
				t.Fatal("premature grant")
			}
		}
		if d.ingress != 262144 || !p.request(x) || p.request(x) {
			t.Fatal("request count")
		}
		p.progress(x)
		if !d.relayed || !p.offer(y, 262144, 393248) {
			t.Fatal("late receiver offer")
		}
		if _, _, end := p.progress(x); end != 393248 {
			t.Fatal("grant", end)
		}
		writeGrant(t, p, x, 393248)
		p.progress(x)
		if p.selectGrant(x) != 0 || p.frame(x, 1) || !p.deliver(x, 393248) || p.frame(x, 1) {
			t.Fatal("duplicate grant or use before application")
		}
		if !p.applyGrant(x) || d.demand || d.body() != 65536 || p.flow[y].ingress != 0 ||
			p.feedback[x] != 72 || p.feedback[y] != 48 {
			t.Fatal("application or feedback", p.feedback)
		}
	}
}

func TestFundedPairSymmetry(t *testing.T) {
	if newFundedPair(606207, 606208) != nil || newFundedPair(606208, 606207) != nil {
		t.Fatal("funded only one side")
	}
	p := newFundedPair(606208, 606208)
	for dir := range 2 {
		if !p.frame(dir, 65536) || p.frame(dir, 1) {
			t.Fatal("pump staging")
		}
	}
	for i := range 2 {
		if p.gross[i] != 606208-65552 || p.held(i) != p.gross[i] ||
			p.cover(i, fullCover+1, fullCover) || p.flow[i].incoming != fullCover {
			t.Fatal("uncovered egress")
		}
	}
	for i := range 2 {
		if !p.forward(i) || p.forward(i) || p.held(i) != p.gross[i] {
			t.Fatal("egress charged twice")
		}
	}
	if p.gross != [2]uint64{475104, 475104} {
		t.Fatal(p.gross)
	}
}

func TestFundedDemand51And52(t *testing.T) {
	for dir := range 2 {
		for _, order := range []string{"RXY", "RYX", "XRY", "YRX", "XYR", "YXR"} {
			p := newFundedPair(32<<20, 32<<20)
			d := &p.flow[dir]
			// A partial restoration after exhaustion at C0. The holders have
			// 279 and 285 Entry bytes respectively. Local JOIN has ample cover.
			d.sendOffer, d.receiveOffer, d.grant, d.applied = 51, 52, 51, 51
			if !p.frame(dir, 35) || !p.forward(dir) {
				t.Fatal("initial 51")
			}
			grants := 0
			for _, event := range order {
				switch event {
				case 'R':
					if !p.request(dir) || p.request(dir) {
						t.Fatal("duplicate", order)
					}
				case 'X':
					if !p.offer(dir, 78, fullCover) {
						t.Fatal("send offer")
					}
				case 'Y':
					if !p.offer(1-dir, fullCover, 79) {
						t.Fatal("receive offer")
					}
				}
				_, _, end := p.progress(dir)
				if end != 0 {
					grants++
					writeGrant(t, p, dir, end)
					if end != 78 || d.minimum() != 78 {
						t.Fatal("sub-frame grant", order, end)
					}
				}
				if d.requested && (!d.demand || p.frame(dir, 1)) {
					t.Fatal("lost demand", order)
				}
				if _, _, again := p.progress(dir); again != 0 {
					t.Fatal("repeated grant")
				}
			}
			wantRelay := order == "RXY" || order == "RYX" || order == "XRY"
			wantCharge := uint64(32)
			if wantRelay {
				wantCharge += 16
			}
			if grants != 1 || d.relayed != wantRelay || p.feedback[dir] != 72 || p.feedback[1-dir] != wantCharge ||
				!p.deliver(dir, 78) || !p.applyGrant(dir) || p.deliver(dir, 78) || d.demand || d.body() != 11 || !p.frame(dir, 11) {
				t.Fatalf("%s %+v", order, p)
			}
		}
	}
}

func TestFundedCrossingGrant(t *testing.T) {
	for _, left := range []uint64{0, 1, 16, 17, 18, 65551, 65552} {
		p := newFundedPair(32<<20, 32<<20)
		d := &p.flow[0]
		d.applied, d.grant = 51, 51
		if left > 0 {
			d.sendOffer = 51 + left
			if _, _, g := p.progress(0); g != 51+left {
				t.Fatal("grant before crossing")
			}
			writeGrant(t, p, 0, 51+left)
		}
		if !p.frame(0, 35) || !p.request(0) {
			t.Fatal("block")
		}
		if left > 0 && (!p.deliver(0, 51+left) || !p.applyGrant(0)) {
			t.Fatal("delivery")
		}
		if d.demand != (left < 17) || d.body() != max(left, 16)-16 || p.request(0) {
			t.Fatal("residual", left)
		}
	}
}

func TestFundedBothDeficientAndDelayedForward(t *testing.T) {
	p := newFundedPair(32<<20, 32<<20)
	d := &p.flow[1]
	d.sendOffer, d.receiveOffer, d.incoming, d.outgoing, d.grant, d.applied = 51, 52, 55, 67, 51, 51
	if !p.frame(1, 35) || !p.request(1) {
		t.Fatal("initial demand")
	}
	if a, b, g := p.progress(1); !a || !b || g != 0 || d.relayed {
		t.Fatal("both accounts must wake before relay")
	}
	if !p.forward(1) {
		t.Fatal("forward")
	}
	p.progress(1)
	if !d.relayed || !p.offer(0, fullCover, 79) || !p.offer(1, 78, fullCover) || !p.cover(1, 78, 67) {
		t.Fatal("offers")
	}
	if a, b, g := p.progress(1); a || !b || g != 0 || !d.demand {
		t.Fatal("16 left")
	}
	if !p.cover(1, 78, 79) {
		t.Fatal("final funding")
	}
	if _, _, g := p.progress(1); g != 78 || !d.demand {
		t.Fatal("answer")
	}
	writeGrant(t, p, 1, 78)
	p.sealed = true
	if p.deliver(1, 78) || p.frame(1, 1) || p.request(1) {
		t.Fatal("late grant")
	}
}

func TestFundedInvalidReports(t *testing.T) {
	p := newFundedPair(32<<20, 32<<20)
	if !p.frame(0, 1) || !p.offer(0, fullCover, fullCover) || !p.offer(0, fullCover-1, fullCover) {
		t.Fatal("dominated")
	}
	old := p.flow
	if p.offer(0, fullCover+1, fullCover-1) || p.flow != old || !p.sealed {
		t.Fatal("crossed")
	}
	p = newFundedPair(32<<20, 32<<20)
	if p.offer(1, fullCover+1, fullCover) {
		t.Fatal("excess")
	}
	p = newFundedPair(32<<20, 32<<20)
	d := &p.flow[0]
	d.ingress, d.applied = math.MaxUint64-16, math.MaxUint64
	if p.request(0) || !p.sealed {
		t.Fatal("overflow")
	}
}

func TestFundedSimultaneousDemand(t *testing.T) {
	p := newFundedPair(32<<20, 32<<20)
	for dir := range 2 {
		for range 4 {
			if !p.frame(dir, 65520) || !p.forward(dir) {
				t.Fatal("drain")
			}
		}
		if !p.request(dir) {
			t.Fatal("demand")
		}
		if x, y, g := p.progress(dir); !x || !y || g != 0 {
			t.Fatal("stall")
		}
	}
	for side := range 2 {
		if !p.offer(side, 2*fullCover, 2*fullCover) || !p.cover(side, 2*fullCover, 2*fullCover) {
			t.Fatal("cover")
		}
	}
	for dir := range 2 {
		_, _, g := p.progress(dir)
		writeGrant(t, p, dir, g)
		if g != 2*fullCover || !p.deliver(dir, g) || !p.applyGrant(dir) || !p.frame(dir, 1) {
			t.Fatal("progress")
		}
	}
}

func TestFundedFeedbackExhaustion(t *testing.T) {
	p := newFundedPair(32<<20, 32<<20)
	p.feedback[0] = 8192 - 23
	d := &p.flow[0]
	d.grant, d.applied = 0, 0
	if _, _, g := p.progress(0); g != 0 || !p.sealed || d.grant != 0 {
		t.Fatal("unfunded grant")
	}
}

// Consume half of H under the last applied limit. Neither offer needs a
// new grant to reach these exact two ordinary renewal boundaries.
func nextHalf(t *testing.T, p *fundedPair, end uint64) {
	t.Helper()
	for range 2 {
		if !p.frame(0, 65520) || !p.forward(0) {
			t.Fatal("insufficient cover")
		}
	}
	if !p.offer(0, end, 262144) || !p.offer(1, 262144, end) || !p.cover(0, end, end) {
		t.Fatal("funding")
	}
	if _, _, g := p.progress(0); g != end {
		t.Fatal("pending grant", g)
	}
}

func TestFundedOrderedGrantsInFlight(t *testing.T) {
	p := newFundedPair(32<<20, 32<<20)
	d := &p.flow[0]
	for _, end := range []uint64{393216, 524288} {
		nextHalf(t, p, end)
		old, paid := d.grant, p.gross[0]
		if p.deliver(0, end) || p.selectGrant(0) != end || p.deliver(0, end) || d.grant != old || p.gross[0] != paid {
			t.Fatal("premature exposure")
		}
		if !p.admitGrant(0) || p.admitGrant(0) || !p.finishGrant(0) || p.finishGrant(0) || p.gross[0] != paid-24 {
			t.Fatal("physical debit")
		}
	}
	if d.outstanding != 2 || !p.request(0) || p.deliver(0, 524288) || d.body() != 0 {
		t.Fatal("blocked at 262144")
	}
	if _, _, g := p.progress(0); g != 0 || d.pending != 0 {
		t.Fatal("duplicate response")
	}
	if !p.deliver(0, 393216) || !d.demand || d.body() != 0 || p.deliver(0, 524288) {
		t.Fatal("arrival must await application")
	}
	if !p.applyGrant(0) || p.applyGrant(0) || d.demand || d.applied != 393216 || d.outstanding != 2 {
		t.Fatal("first grant", d)
	}
	if !p.deliver(0, 524288) || !p.applyGrant(0) || p.deliver(0, 524288) || d.applied != 524288 || d.outstanding != 2 {
		t.Fatal("second grant")
	}
	// Crossing the original end proves the first grant only. Even exact
	// equality with the first grant cannot prove use of the second one.
	if !p.frame(0, 65520) || !p.forward(0) || d.outstanding != 1 || d.sent[0].end != 524288 {
		t.Fatal("first witness")
	}
	if !p.frame(0, 65520) || !p.forward(0) || d.outstanding != 1 || d.ingress != 393216 {
		t.Fatal("equality")
	}
	if !p.frame(0, 1) || !p.forward(0) || d.outstanding != 0 || p.gross[0] != 32<<20-393233-2*32-2*24-16 {
		t.Fatal("second witness or refund")
	}
	if !p.offer(0, 655377, 262144) || !p.offer(1, 262144, 655377) || !p.cover(0, 655377, 655377) {
		t.Fatal("next funding")
	}
	if _, _, end := p.progress(0); end != 655377 {
		t.Fatal("next pending")
	}
	writeGrant(t, p, 0, 655377)
	if !p.deliver(0, 655377) || !p.applyGrant(0) || d.applied != 655377 {
		t.Fatal("next increase")
	}
}

func TestFundedCoalesceBeforeAdmission(t *testing.T) {
	p := newFundedPair(32<<20, 32<<20)
	nextHalf(t, p, 393216)
	nextHalf(t, p, 524288)
	writeGrant(t, p, 0, 524288)
	if p.deliver(0, 393216) || !p.deliver(0, 524288) || !p.applyGrant(0) || p.feedback[0] != 2*32+24 {
		t.Fatal("unselected output was sent")
	}
}

func TestFundedWriterAndPendingGrant(t *testing.T) {
	p := newFundedPair(32<<20, 32<<20)
	d := &p.flow[0]
	nextHalf(t, p, 393216)
	if p.selectGrant(0) != 393216 {
		t.Fatal("first selection")
	}
	nextHalf(t, p, 524288)
	if d.reserved() != 2 || p.selectGrant(0) != 0 || !p.admitGrant(0) || d.outstanding != 1 || d.reserved() != 1 {
		t.Fatal("pending displaced selected")
	}
	if !p.deliver(0, 393216) || !p.applyGrant(0) || !p.finishGrant(0) || d.outstanding != 1 {
		t.Fatal("early causal release")
	}
	writeGrant(t, p, 0, 524288)
	if !p.deliver(0, 524288) || !p.applyGrant(0) || d.outstanding != 2 || d.reserved() != 0 {
		t.Fatal("second pending")
	}
}

// Twelve simultaneous grant obligations fill the fixed model slots. A
// thirteenth is refused; causal progress passing the previous end releases
// one slot before another obligation is admitted.
func TestFundedGrantSlotLimit(t *testing.T) {
	p := newFundedPair(32<<20, 32<<20)
	d := &p.flow[0]
	d.ingress = 1
	d.sendOffer, d.receiveOffer, d.incoming, d.outgoing = 2*fullCover, 2*fullCover, 2*fullCover, 2*fullCover
	for i := range grantSlots {
		d.sent[i] = grantExposure{previous: uint64(i + 1), end: uint64(i + 2)}
	}
	d.outstanding = grantSlots
	d.grant, d.applied = 0, 0
	if _, _, g := p.progress(0); g != 0 || !p.sealed {
		t.Fatal("thirteenth simultaneous grant accepted")
	}
	p.sealed = false
	d.ingress = 2
	p.observeUse(0)
	if d.outstanding != grantSlots-1 {
		t.Fatal("causal progress did not release one slot", d.outstanding)
	}
	if _, _, g := p.progress(0); g == 0 {
		t.Fatal("released slot not reusable")
	}
}
