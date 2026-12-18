package channel

import (
	"math"
	"sync"
	"testing"
)

func paidFixture(t *testing.T) *paidSide {
	t.Helper()
	s := newPaidPrefix(increment, increment, 0, 0).open(increment)
	if s == nil {
		t.Fatal("initial admission")
	}
	return s
}

func sendFrame(t *testing.T, s *paidSide, dir int, n uint64) {
	t.Helper()
	f := s.selectFrame(dir, n, s.flow[dir].end)
	if f == nil || !f.post(0) || !f.post(1) || !f.post(2) {
		t.Fatalf("frame %d direction %d", n, dir)
	}
}

func TestPaidHorizonPrices(t *testing.T) {
	if promise(262144) != (prices{262144, 848113, 1434082}) || packed(17) != (prices{17, 55, 93}) || packed(65552) != (prices{65552, 65742, 65932}) {
		t.Fatal("price table")
	}
	// Cover every possible frame size and every residue of the remaining
	// promise. Compare with counting actual pieces instead of a second ceil.
	for n := uint64(17); n <= 65552; n++ {
		want := prices{n, n, n}
		for off := uint64(0); off < n; off += 16256 {
			want[1] += 38
			want[2] += 76
		}
		if packed(n) != want {
			t.Fatalf("packing %d", n)
		}
		for left := uint64(0); left < 17; left++ {
			for i, b := range promise(n + left) {
				if b-promise(left)[i] < want[i] {
					t.Fatalf("uncovered %d+%d level %d", n, left, i)
				}
			}
		}
	}
}

func TestPaidHorizonAdmission(t *testing.T) {
	for i, n := range (prices{606208, 3878418, 5060124}) {
		for delta := -1; delta <= 1; delta++ {
			g := prices{increment, increment, increment}
			g[i] = uint64(int(n) + delta)
			p := newPaidPrefix(g[1], g[2], 0, 0)
			s := p.open(g[0])
			if (s != nil) != (delta >= 0) {
				t.Fatalf("level %d delta %d", i, delta)
			}
			if delta < 0 && (p.memory != 3260464 || p.parents[0].held != 2113536) {
				t.Fatal("failed hold leaked")
			}
		}
	}
	p := newPaidPrefix(increment, increment, 0, 0)
	a, b := p.open(increment), p.open(increment)
	if a == nil || b == nil || p.parents[1].maximum != 8006712 || p.memory != 3915952 {
		t.Fatal("two sides")
	}
	if p.open(increment) != nil || a.stop(false) || p.open(increment) != nil {
		t.Fatal("unproven loan or early release")
	}
	if !a.stop(true) || a.stop(true) || !b.stop(true) || p.memory != 3260464 || p.parents[1].held != 2113536 {
		t.Fatal("unjoined claims")
	}
	if newPaidPrefix(increment, increment, 80<<10, 204896+229504).open(increment) == nil ||
		newPaidPrefix(increment, increment, 0, 204896+401201).open(increment) != nil ||
		newPaidPrefix(increment, increment, lowWater-5060124+1, 0).open(increment) != nil {
		t.Fatal("sibling headroom")
	}
}

func TestPaidHorizonFragmentation(t *testing.T) {
	s := paidFixture(t)
	for _, n := range []uint64{0, 65537, math.MaxUint64} {
		if s.selectFrame(0, n, horizon) != nil {
			t.Fatal(n)
		}
	}
	for range 15420 {
		sendFrame(t, s, 0, 1)
	}
	if s.selectFrame(0, 1, horizon) != nil || s.flow[0].position != 262140 {
		t.Fatal("four bytes left")
	}
	for i, cost := range (prices{262140, 848100, 1434060}) {
		a := s.path[i]
		if increment-a.gross != cost || a.held != a.maximum-cost {
			t.Fatalf("level %d %+v", i, a)
		}
	}
	if !s.stop(true) || s.path[2].gross != increment-1434060 {
		t.Fatal("retirement refunded debit")
	}
}

func TestPaidHorizonCancel(t *testing.T) {
	s := paidFixture(t)
	f := s.selectFrame(0, 65536, horizon)
	if f == nil || s.selectFrame(0, 1, horizon) != nil || !f.cancel(false) || f.post(0) || f.cancel(false) {
		t.Fatal("selection return")
	}
	for _, a := range s.path {
		if a.selected != 0 || a.held != a.maximum || a.gross != increment {
			t.Fatal("unstarted charge")
		}
	}
	f = s.selectFrame(0, 65536, horizon)
	if !f.post(0) || f.post(0) || f.cancel(false) || s.stop(true) || s.selectFrame(1, 1, horizon) != nil {
		t.Fatal("partial write retirement")
	}
	if !f.cancel(true) || !s.stop(true) || s.path[0].gross != increment-65552 || s.path[0].held != paidControlReserve || s.path[1].held != 2113536 {
		t.Fatal("partial debit lost")
	}
}

func TestPaidHorizonSimultaneous(t *testing.T) {
	p := newPaidPrefix(increment, increment, 0, 0)
	var wg sync.WaitGroup
	for range 2 {
		s := p.open(increment)
		for dir := range 2 {
			wg.Go(func() {
				for range 2 {
					f := s.selectFrame(dir, 65536, horizon)
					if f == nil || !f.post(2) || !f.post(1) || !f.post(0) {
						t.Error("concurrent charge")
						return
					}
				}
				if state, _ := s.restore(dir, false); state != extended {
					t.Error("restore")
				}
			})
		}
	}
	wg.Wait()
	for i, price := range []uint64{65742, 65932} {
		a := p.parents[i]
		if a.gross != increment-8*price || a.held != a.maximum || a.selected != 0 {
			t.Fatalf("parent %d %+v", i, a)
		}
	}
}

func TestPaidHorizonLateFunding(t *testing.T) {
	for _, early := range []bool{true, false} {
		s := paidFixture(t)
		sendFrame(t, s, 0, 65536)
		sendFrame(t, s, 0, 65503)
		if state, _ := s.restore(0, false); state != unchanged {
			t.Fatal("early update")
		}
		sendFrame(t, s, 0, 1)
		for _, a := range s.path {
			a.gross = a.maximum - 1
		}
		if state, _ := s.restore(0, false); state != needsFunding {
			t.Fatal("missed preparation")
		}
		for depth := 2; depth >= 0; depth-- {
			r := s.refill(depth)
			if r == nil || s.refill(depth) != nil {
				t.Fatal("duplicate presentation")
			}
			if early && !r.accept() {
				t.Fatal("early ACCEPT")
			}
			state, changed := s.restore(0, false)
			if !early {
				if state != waiting {
					t.Fatal(state)
				}
				if !r.accept() {
					t.Fatal("late ACCEPT")
				}
				if depth == 0 {
					select {
					case <-changed:
					default:
						t.Fatal("lost wakeup")
					}
				}
			}
			if r.accept() {
				t.Fatal("second increment")
			}
			if depth > 0 && s.flow[0].end != horizon {
				t.Fatal("unfunded advance")
			}
		}
		if !early {
			if state, _ := s.restore(0, false); state != extended {
				t.Fatal(state)
			}
		}
		if s.flow[0].end != horizon+131088 || s.flow[1].end != horizon {
			t.Fatal("wrong update")
		}
		for i, cost := range (prices{392, 860, 1404}) {
			a := s.path[i]
			if a.gross != a.maximum-1+increment-cost || a.held != a.maximum-cost {
				t.Fatalf("refill at %d %+v", i, a)
			}
		}
	}
}

func TestPaidHorizonThresholdAndSeal(t *testing.T) {
	s := paidFixture(t)
	a := s.path[2]
	a.gross = lowWater
	if s.refill(2) != nil {
		t.Fatal("purchased at equality")
	}
	f := s.selectFrame(0, 1, horizon)
	r := s.refill(2)
	s.prefix.seal() // The account being refilled is Entry.
	if r == nil || !f.cancel(false) || s.stop(true) || r.accept() || !s.stop(true) || a.gross != lowWater-392 {
		t.Fatal("late result or early release")
	}
}

func TestPaidHorizonShortage(t *testing.T) {
	for _, free := range []uint64{92, 93, 279, 285} {
		s := paidFixture(t)
		for range 3 {
			sendFrame(t, s, 0, 65536)
		}
		sendFrame(t, s, 0, 65472)
		a := s.path[2]
		a.gross = a.held + free
		if !s.refuse(2) || s.refuse(2) {
			t.Fatal("shortage should be retained once")
		}
		if state, _ := s.restore(0, false); state != unchanged || s.refill(2) != nil {
			t.Fatal("idle refusal or retry")
		}
		state, _ := s.restore(0, true)
		if free == 92 {
			if state != exhausted || a.held != a.gross-92 {
				t.Fatal("spent protected work")
			}
			sendFrame(t, s, 1, 1)
			continue
		}
		want := map[uint64]uint64{93: 17, 279: 51, 285: 52}[free]
		if state != extended || s.flow[0].end != horizon+want || a.held != a.gross {
			t.Fatal("partial cover", free)
		}
		if want >= 51 {
			sendFrame(t, s, 0, 35)
			if a.gross-a.held != 152 {
				t.Fatal("wrong slack")
			}
			if state, _ := s.restore(0, true); state != extended || s.flow[0].end != horizon+want+27 || a.gross-a.held != 4 {
				t.Fatal("rounded difference", want)
			}
		}
	}
}

func TestPaidOperationBounds(t *testing.T) {
	var f operationFlight
	if !f.include(16278) || f.include(16279) || !f.include(16278) || !f.include(211) || !f.include(1) || f.include(1) {
		t.Fatal("ciphertext limit")
	}
	f = operationFlight{}
	for range 64 {
		if !f.include(1) {
			t.Fatal("early fragment limit")
		}
	}
	if f.include(1) || f.include(0) {
		t.Fatal("fragment limit")
	}
}

func TestPaidHorizonCompetingShortage(t *testing.T) {
	p := newPaidPrefix(increment, increment, 0, 0)
	sides := [2]*paidSide{p.open(increment), p.open(increment)}
	for _, s := range sides {
		for range 4 {
			sendFrame(t, s, 0, 65520)
		}
	}
	// At this snapshot the remaining Entry slack can back exactly one
	// minimum frame. Neither sibling may count the other's 93 bytes.
	entry := &p.parents[1]
	entry.gross = entry.held + 93
	if !sides[0].refuse(2) {
		t.Fatal("shortage")
	}
	results := make(chan restoration, 2)
	for _, s := range sides {
		go func() {
			state, _ := s.restore(0, true)
			results <- state
		}()
	}
	first, second := <-results, <-results
	if !((first == extended && second == exhausted) || (second == extended && first == exhausted)) || entry.held != entry.gross {
		t.Fatal(first, second)
	}
	for _, s := range sides {
		if !s.stop(true) {
			t.Fatal("release")
		}
	}
	if entry.held != 2113536 || entry.maximum != entry.held || entry.selected != 0 {
		t.Fatal("shared claim leak")
	}
}

func TestPaidHorizonRenewalBoundary(t *testing.T) {
	for _, used := range []uint64{131071, 131072, 131073} {
		s := paidFixture(t)
		sendFrame(t, s, 1, 65520)
		sendFrame(t, s, 1, used-65536-16)
		state, _ := s.restore(1, false)
		if (state == extended) != (used >= 131072) || s.flow[0].end != 262144 {
			t.Fatal(used)
		}
	}
	s := paidFixture(t)
	s.flow[0].position = math.MaxUint64 - 16
	s.flow[0].end = math.MaxUint64
	if state, _ := s.restore(0, true); state != retired {
		t.Fatal("wrapped C+17")
	}
}

func TestPaidHorizonWakeOnSeal(t *testing.T) {
	s := paidFixture(t)
	for range 2 {
		sendFrame(t, s, 0, 65520)
	}
	s.path[0].gross = s.path[0].maximum - 1
	r := s.refill(0)
	if r == nil || s.refuse(0) {
		t.Fatal("pending presentation")
	}
	state, wake := s.restore(0, false)
	if state != waiting || s.stop(false) {
		t.Fatal("missing wait")
	}
	select {
	case <-wake:
	default:
		t.Fatal("seal lost")
	}
	if state, _ := s.restore(0, false); state != retired || r.accept() || !s.stop(true) {
		t.Fatal("retired generation")
	}
}

func TestPaidSharedParentAfterJoin(t *testing.T) {
	for _, refill := range []bool{false, true} {
		p := newPaidPrefix(increment, 17<<20, 0, 0)
		a, b := p.open(increment), p.open(increment)
		if a == nil || b == nil {
			t.Fatal("two admitted sides")
		}
		entry := &p.parents[1]
		// 11,275 complete minimum frames spend 1,048,575 B on Entry.
		for range 11275 {
			sendFrame(t, a, 0, 1)
		}
		if entry.gross != lowWater+1 || entry.held != 8006712-1048575 {
			t.Fatal("before partial", entry)
		}
		f := a.selectFrame(1, 1, horizon)
		if f == nil || !f.post(2) || entry.gross != lowWater-92 {
			t.Fatal("partial Entry input")
		}
		var r *purchase
		if refill {
			r = a.refill(2)
			if r == nil || b.refill(2) != nil {
				t.Fatal("single shared attempt")
			}
		}
		before := entry.held
		if a.stop(false) || a.stop(true) || !f.cancel(true) || entry.held != before {
			t.Fatal("early release")
		}
		wantGross := uint64(lowWater - 92)
		if refill {
			accepted := r.accept()
			wantGross += increment - 392
			if !accepted || r.accept() {
				t.Errorf("live parent ACCEPT=%v gross=%d want %d", accepted, entry.gross, wantGross)
			}
		}
		if !a.stop(true) || a.stop(true) || entry.held != 5060124 || entry.maximum != 5060124 || p.parents[0].held != 3878418 ||
			entry.gross != wantGross || p.memory != 3588208 || a.path[0].held != paidControlReserve {
			t.Fatalf("refill=%v after join %+v", refill, entry)
		}
		sendFrame(t, b, 0, 1)
		if entry.gross != wantGross-93 || entry.held != 5060124-93 || !b.stop(true) || entry.held != 2113536 {
			t.Fatal("survivor", entry)
		}
		t.Logf("refill=%v after first join G=%d held=5060124, second spent 93, final held=%d", refill, wantGross, entry.held)
	}
}
