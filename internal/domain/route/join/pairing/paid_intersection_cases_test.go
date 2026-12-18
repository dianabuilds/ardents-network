package pairing

import (
	"math"
	"testing"
)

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
			d.sendOffer, d.receiveOffer, d.grant, d.delivered = 51, 52, 51, 51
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
				!p.deliver(dir, 78) || p.deliver(dir, 78) || d.demand || d.body() != 11 || !p.frame(dir, 11) {
				t.Fatalf("%s %+v", order, p)
			}
		}
	}
}

func TestFundedCrossingGrant(t *testing.T) {
	for _, left := range []uint64{0, 1, 16, 17, 18, 65551, 65552} {
		p := newFundedPair(32<<20, 32<<20)
		d := &p.flow[0]
		d.delivered, d.grant = 51, 51+left
		if !p.frame(0, 35) || !p.request(0) {
			t.Fatal("block")
		}
		if left > 0 && !p.deliver(0, 51+left) {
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
	d.sendOffer, d.receiveOffer, d.incoming, d.outgoing, d.grant, d.delivered = 51, 52, 55, 67, 51, 51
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
	d.ingress, d.delivered = math.MaxUint64-16, math.MaxUint64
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
		if _, _, g := p.progress(dir); g != 2*fullCover || !p.deliver(dir, g) || !p.frame(dir, 1) {
			t.Fatal("progress")
		}
	}
}

func TestFundedFeedbackExhaustion(t *testing.T) {
	p := newFundedPair(32<<20, 32<<20)
	p.feedback[0] = 8192 - 23
	d := &p.flow[0]
	d.grant, d.delivered = 0, 0
	if _, _, g := p.progress(0); g != 0 || !p.sealed || d.grant != 0 {
		t.Fatal("unfunded grant")
	}
}
