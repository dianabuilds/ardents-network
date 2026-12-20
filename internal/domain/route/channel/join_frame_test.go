//go:build join_limits

package channel

import (
	"errors"
	"io"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// Derive charges by counting pieces, independently of the production total.
func settleJoinBody(r *JoinReservation, input bool, body int) error {
	begin := r.SelectSend
	if input {
		begin = r.BeginReceive
	}
	f, err := begin(body)
	if err != nil {
		return err
	}
	full := uint64(body + 16)
	if !input {
		if err = f.Charge(0, full); err != nil {
			return err
		}
	}
	for left := full; left > 0; {
		n := min(left, 16256)
		if input {
			err = errors.Join(f.Charge(2, n+76), f.Charge(1, n+38))
		} else {
			err = errors.Join(f.Charge(1, n+38), f.Charge(2, n+76))
		}
		if err != nil {
			return err
		}
		left -= n
	}
	if input {
		if err = f.Charge(0, full); err != nil {
			return err
		}
	}
	if f.Charge(0, 1) == nil {
		return errors.New("duplicate charge")
	}
	return f.Finish(nil)
}

func finishJoinBody(t *testing.T, r *JoinReservation, input bool, body int) {
	t.Helper()
	requireCover(t, settleJoinBody(r, input, body))
}

func TestJoinLimitDelayedOffer(t *testing.T) {
	// Independent local endpoints. Delay delivery of the already admitted
	// receive offer. Pair selection and transport are separate evidence.
	for _, reverse := range []bool{false, true} {
		a, b := prepareJoinFixture(t), prepareJoinFixture(t)
		x, err := a.interior.ReserveJoin(t.Context(), t.Context(), a.entry, a.child, 32<<20, !reverse)
		requireCover(t, err)
		y, err := b.interior.ReserveJoin(t.Context(), t.Context(), b.entry, b.child, 32<<20, reverse)
		requireCover(t, err)
		initial := [2]uint64{a.entry.used, b.entry.used}
		for i, n := range []int{65536, 65536, 65536, 65472} {
			if i == 3 {
				if _, err := x.SelectSend(65473); err == nil {
					t.Fatal("exceeded grant")
				}
			}
			finishJoinBody(t, x, false, n)
			finishJoinBody(t, y, true, n)
			if i == 0 {
				if u, v, err := x.AdmitOffer(); u != 0 || v != 0 || err != nil {
					t.Fatal("early offer")
				}
			}
			if i == 1 {
				if x.flow[0].position != 131104 || y.flow[1].position != 131104 {
					t.Fatal("threshold")
				}
				if u, v, err := x.AdmitOffer(); u != 393248 || v != 262144 || err != nil {
					t.Fatal("send offer", u, v, err)
				}
				if u, v, err := y.AdmitOffer(); u != 262144 || v != 393248 || err != nil {
					t.Fatal("receive offer", u, v, err)
				}
			}
		}
		if ok, err := x.AdmitDemand(); !ok || err != nil {
			t.Fatal("missing demand")
		}
		if ok, err := x.AdmitDemand(); ok || err != nil {
			t.Fatal("duplicate demand")
		}
		if needed, err := y.AcceptDemand(); needed || err != nil {
			t.Fatal("crossing request")
		}
		if x.flow[0].position != 262144 || y.flow[1].position != 262144 || x.flow[1].position != 0 || y.flow[0].position != 0 {
			t.Fatal("direction")
		}
		if _, err := x.SelectSend(1); err == nil {
			t.Fatal("used undelivered grant")
		}
		if x.ApplyGrant(393249) == nil {
			t.Fatal("grant beyond offer")
		}
		requireCover(t, x.ApplyGrant(393248))
		if x.flow[0].demand || x.flow[0].allowed-x.flow[0].position != 131104 {
			t.Fatal("no progress after grant")
		}
		f, err := x.SelectSend(65536)
		requireCover(t, err)
		requireCover(t, f.Cancel())
		for i, r := range []*JoinReservation{x, y} {
			want := []joinAmounts{{72, 186, 300}, {48, 124, 200}}[i]
			spent := joinAmounts{32<<20 - r.gross, r.interior.used, r.entry.used - initial[i]}
			if r.feedback.spent != want || spent != (joinAmounts{262144 + want[0], 262904 + want[1], 263664 + want[2]}) {
				t.Fatalf("wire %v, feedback %v", spent, r.feedback.spent)
			}
			r.Release()
		}
	}
}

func TestJoinLimitFrameAndRelease(t *testing.T) {
	p := prepareJoinFixture(t)
	r := p.open(t)
	for _, n := range []int{-1, 0, 65537} {
		if _, err := r.BeginReceive(n); err == nil {
			t.Fatal("bad size")
		}
	}
	for _, n := range []int{1, 16240, 16241, 65536, 32500} {
		finishJoinBody(t, r, true, n)
	}
	f, err := r.BeginReceive(8)
	requireCover(t, err)
	if _, err := r.BeginReceive(1); err == nil {
		t.Fatal("duplicate read")
	}
	before := r.flow[1].position
	requireCover(t, f.Charge(2, 3))
	if !errors.Is(f.Finish(io.ErrUnexpectedEOF), io.ErrUnexpectedEOF) || r.flow[1].position != before {
		t.Fatal("partial input")
	}
	if r.released {
		t.Fatal("released before join")
	}
	r.Release()
	p.check(t, 3178496, 0, 0)
}

func TestJoinLimitRestoration(t *testing.T) {
	p := prepareJoinFixture(t)
	r := p.open(t)
	p.entry.limit = p.entry.used + 5060124
	for range 2 {
		finishJoinBody(t, r, false, 65536)
	}
	if _, _, err := r.AdmitOffer(); err != ErrJoinCapacity {
		t.Fatal("restored without funds")
	}
	finishJoinBody(t, r, false, 65536)
	finishJoinBody(t, r, false, 65472)
	if ok, err := r.AdmitDemand(); !ok || err != nil {
		t.Fatal("demand")
	}
	if _, err := r.SelectSend(1); err == nil {
		t.Fatal("used unavailable cover")
	}
	// Exercise the original balance transition at a fixed usage witness.
	// This control supplies no token or physical ACCEPT.
	requireCover(t, p.entry.installBalance(p.entry.used, p.entry.limit-p.entry.used+32<<20))
	if u, v, err := r.AdmitOffer(); u != 524288 || v != 262144 || err != nil {
		t.Fatal("late coverage", u, v, err)
	}
	if _, err := r.SelectSend(1); err == nil {
		t.Fatal("offer substituted for grant")
	}
	requireCover(t, r.ApplyGrant(262160))
	if !r.flow[0].demand {
		t.Fatal("cleared below C+17")
	}
	requireCover(t, r.ApplyGrant(262161))
	finishJoinBody(t, r, false, 1)
	r.Release()
	p.check(t, 3178496, 0, 0)
}

// Twelve simultaneous obligations of one kind and direction fill the fixed
// slots; a thirteenth is refused until ordered evidence retires a slot.
// Exact busy coverage is returned only from the remaining free remainder.
// After seal no late completion or abort returns anything.
func TestJoinLimitFeedbackSlotsAndSeal(t *testing.T) {
	const gross = 4 << 20
	const protected = 1 << 20
	type classCase struct {
		name    string
		kind    uint8
		output  bool
		size    uint64
		witness func(int) []uint64
		release func(*JoinCover, [12]JoinControlToken, uint64)
	}
	cases := []classCase{
		{"offer-in", ardp.KindJoinOffer, false, 32,
			func(i int) []uint64 { return []uint64{uint64(100 + i), uint64(200 + i)} },
			func(c *JoinCover, toks [12]JoinControlToken, gross uint64) {
				for _, tok := range toks {
					i := int(tok.index)
					s, r := uint64(100+i), uint64(200+i)
					c.ReceiveOffer(tok, s, r, s, r, gross)
				}
			}},
		{"offer-out", ardp.KindJoinOffer, true, 32,
			func(i int) []uint64 {
				return []uint64{uint64(10 + i), uint64(20 + i), uint64(100 + i), uint64(200 + i)}
			},
			func(c *JoinCover, toks [12]JoinControlToken, gross uint64) {
				for _, tok := range toks {
					c.Complete(tok, gross)
				}
				c.Position[1] = 1000
				c.ObserveInputBytes(gross)
			}},
		{"grant-in", ardp.KindJoinGrant, false, 24,
			func(i int) []uint64 { return []uint64{uint64(200 + i)} },
			func(c *JoinCover, toks [12]JoinControlToken, gross uint64) {
				for _, tok := range toks {
					i := int(tok.index)
					end := uint64(200 + i)
					c.AcceptGrantInput(tok, end, end, gross)
				}
			}},
		{"grant-out", ardp.KindJoinGrant, true, 24,
			func(i int) []uint64 { return []uint64{uint64(100 + i), uint64(200 + i)} },
			func(c *JoinCover, toks [12]JoinControlToken, gross uint64) {
				for _, tok := range toks {
					c.Complete(tok, gross)
				}
				c.Position[1] = 1000
				c.ObserveInputBytes(gross)
			}},
		{"demand-in", ardp.KindJoinDemand, false, 16,
			func(i int) []uint64 { return []uint64{uint64(100 + i)} },
			func(c *JoinCover, toks [12]JoinControlToken, gross uint64) {
				for _, tok := range toks {
					c.ObserveDemandInput(tok, false, gross)
				}
			}},
		{"demand-out", ardp.KindJoinDemand, true, 16,
			func(i int) []uint64 { return []uint64{uint64(100 + i)} },
			func(c *JoinCover, toks [12]JoinControlToken, gross uint64) {
				for _, tok := range toks {
					c.Complete(tok, gross)
				}
				c.Position[0] = 1000
				c.ObserveOutputBytes(gross)
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cover := JoinCover{End: [2]uint64{joinWindow, joinWindow}, Protected: protected}
			cost := joinWire(tc.size)[2]
			var tokens [12]JoinControlToken
			for i := range tokens {
				tok, err := cover.Control(tc.kind, tc.size, tc.output, tc.witness(i)...)
				requireCover(t, err)
				tokens[i] = tok
			}
			if cover.ledger.busy != 12*cost {
				t.Fatalf("busy %d want %d", cover.ledger.busy, 12*cost)
			}
			if _, err := cover.Control(tc.kind, tc.size, tc.output, tc.witness(100)...); !errors.Is(err, ErrJoinCapacity) {
				t.Fatal("thirteenth simultaneous obligation", err)
			}
			snap := cover.FeedbackSnapshot(gross)
			dir := 0
			if tc.output {
				dir = 1
			}
			switch tc.kind {
			case ardp.KindJoinOffer:
				if snap.Offers[dir] != 12 || snap.Grants != [2]uint8{} || snap.Demands != [2]uint8{} {
					t.Fatal("offer slots", snap)
				}
			case ardp.KindJoinGrant:
				if snap.Grants[dir] != 12 || snap.Offers != [2]uint8{} || snap.Demands != [2]uint8{} {
					t.Fatal("grant slots", snap)
				}
			case ardp.KindJoinDemand:
				if snap.Demands[dir] != 12 || snap.Offers != [2]uint8{} || snap.Grants != [2]uint8{} {
					t.Fatal("demand slots", snap)
				}
			}
			if tc.output && tc.kind != ardp.KindJoinOffer {
				// Local completion alone never retires an output obligation.
				for _, tok := range tokens {
					cover.Complete(tok, gross)
				}
				if cover.ledger.busy != 12*cost {
					t.Fatal("local completion retired coverage")
				}
			}
			tc.release(&cover, tokens, gross)
			if cover.ledger.busy != 0 {
				t.Fatalf("busy after causal release %d", cover.ledger.busy)
			}
			snap = cover.FeedbackSnapshot(gross)
			if snap.Offers[0]|snap.Offers[1]|snap.Grants[0]|snap.Grants[1]|snap.Demands[0]|snap.Demands[1] != 0 {
				t.Fatal("causal release retained a slot")
			}
			// A freed slot is reusable only after the ordered causal release.
			if tok, err := cover.Control(tc.kind, tc.size, tc.output, tc.witness(0)...); err != nil || !tok.valid {
				t.Fatal("slot not reusable", err)
			}
		})
	}

	// All six classes can be full at once: 24 offers, 24 grants and 24
	// demands at Entry price fill 7,200 B of the 8 KiB budget.
	t.Run("simultaneous-all", func(t *testing.T) {
		cover := JoinCover{End: [2]uint64{joinWindow, joinWindow}, Protected: protected}
		var tokens [6][12]JoinControlToken
		for k, tc := range cases {
			for i := range tokens[k] {
				tok, err := cover.Control(tc.kind, tc.size, tc.output, tc.witness(i)...)
				requireCover(t, err)
				tokens[k][i] = tok
			}
		}
		if cover.ledger.busy != 7200 {
			t.Fatalf("simultaneous busy %d want 7200", cover.ledger.busy)
		}
		snap := cover.FeedbackSnapshot(gross)
		if snap.Offers != [2]uint8{12, 12} || snap.Grants != [2]uint8{12, 12} || snap.Demands != [2]uint8{12, 12} {
			t.Fatalf("simultaneous slots %+v", snap)
		}
		for _, tc := range cases {
			if _, err := cover.Control(tc.kind, tc.size, tc.output, tc.witness(100)...); !errors.Is(err, ErrJoinCapacity) {
				t.Fatal("simultaneous thirteenth", tc.name, err)
			}
		}
		want := uint64(7200)
		for _, k := range []int{0, 4, 2, 1, 3, 5} {
			tc := cases[k]
			tc.release(&cover, tokens[k], gross)
			want -= 12 * joinWire(tc.size)[2]
			if cover.ledger.busy != want {
				t.Fatalf("busy after %s = %d want %d", tc.name, cover.ledger.busy, want)
			}
		}
		if cover.ledger.busy != 0 {
			t.Fatal("simultaneous busy retained", cover.ledger.busy)
		}
	})

	// Unstarted abort returns exact busy once; a late copy of the same
	// token cannot affect a successor generation.
	t.Run("abort-generation", func(t *testing.T) {
		cover := JoinCover{End: [2]uint64{joinWindow, joinWindow}, Protected: protected}
		cost := joinWire(32)[2]
		tok, err := cover.Control(ardp.KindJoinOffer, 32, true, 10, 20, 30, 40)
		requireCover(t, err)
		if cover.ledger.busy != cost {
			t.Fatal("charge")
		}
		cover.Abort(tok)
		if cover.ledger.busy != 0 || cover.ledger.offers[1][0].active {
			t.Fatal("abort did not return exact busy")
		}
		cover.Abort(tok)
		cover.Complete(tok, gross)
		if cover.ledger.busy != 0 {
			t.Fatal("duplicate token released twice")
		}
		next, err := cover.Control(ardp.KindJoinOffer, 32, true, 10, 20, 30, 40)
		requireCover(t, err)
		cover.Abort(tok)
		cover.Complete(tok, gross)
		if cover.ledger.busy != cost {
			t.Fatal("late previous token affected successor")
		}
		cover.Complete(next, gross)
		cover.Position[1] = 100
		cover.ObserveInputBytes(gross)
		if cover.ledger.busy != 0 {
			t.Fatal("successor did not retire")
		}
	})

	// Preserve the original sealed-device check: no late abort,
	// completion, causal progress or successor allocation after Seal.
	t.Run("seal", func(t *testing.T) {
		cover := JoinCover{End: [2]uint64{joinWindow, joinWindow}, Protected: protected}
		tokens := [12]JoinControlToken{}
		for i := range tokens {
			tok, err := cover.Control(ardp.KindJoinOffer, 32, true,
				uint64(10+i), uint64(20+i), uint64(30+i), uint64(40+i))
			requireCover(t, err)
			tokens[i] = tok
		}
		if _, err := cover.Control(ardp.KindJoinOffer, 32, true, 100, 101, 102, 103); !errors.Is(err, ErrJoinCapacity) {
			t.Fatal("thirteenth simultaneous obligation", err)
		}
		for _, tok := range tokens {
			cover.Complete(tok, gross)
		}
		if cover.ledger.offers[1][0].active == false {
			t.Fatal("local completion retired an in-flight report")
		}
		cover.Position[1] = 500
		cover.ObserveInputBytes(gross)
		for i := range tokens {
			if cover.ledger.offers[1][i].active {
				t.Fatal("validated advance did not retire dominated offer", i)
			}
		}
		if tok, err := cover.Control(ardp.KindJoinOffer, 32, true, 500, 501, 502, 503); err != nil || !tok.valid {
			t.Fatal("slot not reusable after causal release", err)
		}
		tok, err := cover.Control(ardp.KindJoinDemand, 16, true, 500)
		requireCover(t, err)
		cover.Seal()
		busy := cover.ledger.busy
		cover.Abort(tok)
		cover.Complete(tok, gross)
		cover.Position[0] = 600
		cover.ObserveOutputBytes(gross)
		if cover.ledger.busy != busy || !cover.ledger.demands[1][0].active {
			t.Fatal("sealed device released coverage")
		}
		if _, err := cover.Control(ardp.KindJoinDemand, 16, true, 501); !errors.Is(err, ErrJoinCapacity) {
			t.Fatal("sealed device reused a slot", err)
		}
	})
}

// Free remainder and the protected 16 KiB floor govern slot restoration.
// A refused restoration keeps the obligation and busy coverage intact.
func TestJoinLimitFeedbackFloorAndFreeRemainder(t *testing.T) {
	cover := JoinCover{End: [2]uint64{joinWindow, joinWindow}, Protected: paidControlReserve}
	if _, err := cover.Control(ardp.KindJoinDemand, 16, true, 0); !errors.Is(err, ErrJoinCapacity) {
		t.Fatal("consume protected floor", err)
	}
	if cover.Protected != paidControlReserve || cover.ledger.busy != 0 {
		t.Fatal("protected floor changed")
	}
	cover.Protected += 32
	tok, err := cover.Control(ardp.KindJoinOffer, 32, true, 10, 20, 30, 40)
	requireCover(t, err)
	if cover.Protected != paidControlReserve {
		t.Fatal("floor not preserved after control", cover.Protected)
	}
	const cost = 108
	cover.Complete(tok, 4<<20)
	cover.Position[1] = 100
	held := cover.Remaining(0) + cover.Remaining(1) + cover.Protected
	cover.ObserveInputBytes(held + cost - 1)
	if cover.ledger.busy != cost || !cover.ledger.offers[1][0].active {
		t.Fatal("restored without free remainder")
	}
	cover.ObserveInputBytes(paidControlReserve + cost - 1)
	if cover.ledger.busy != cost || !cover.ledger.offers[1][0].active || cover.Protected != paidControlReserve {
		t.Fatal("floor or obligation lost on short gross")
	}
	cover.ObserveInputBytes(held + cost)
	if cover.ledger.busy != 0 || cover.ledger.offers[1][0].active {
		t.Fatal("did not restore with enough free remainder")
	}
}

// The JoinReservation feedback model follows causal release: an advancing
// grant retires the earlier combined offer and output progress retires a
// grant, without refunding the spent bytes.
func TestJoinLimitFeedbackReuse(t *testing.T) {
	p := prepareJoinFixture(t)
	r := p.open(t)
	for range 2 {
		finishJoinBody(t, r, false, 65536)
	}
	if u, v, err := r.AdmitOffer(); err != nil || u == 0 || v == 0 || r.feedback.offers != 1 || r.feedback.busy != joinWire(32)[2] {
		t.Fatal("offer", u, v, err, r.feedback)
	}
	spent := r.feedback.spent
	requireCover(t, r.ApplyGrant(393248))
	if r.feedback.offers != 0 || r.feedback.busy != joinWire(24)[2] || r.feedback.spent == spent {
		t.Fatal("offer was not causally retired", r.feedback)
	}
	if r.feedback.grants != 1 {
		t.Fatal("grant slot", r.feedback)
	}
	finishJoinBody(t, r, false, 65536)
	if r.feedback.grants != 1 || r.feedback.busy != joinWire(24)[2] {
		t.Fatal("premature grant release", r.feedback)
	}
	finishJoinBody(t, r, false, 65536)
	if r.feedback.grants != 0 || r.feedback.busy != 0 {
		t.Fatal("grant not released by passed end", r.feedback)
	}
	r.Release()
	p.check(t, 3178496, 0, 0)
}

// Demand and relayed-demand obligations follow the same ordered complete
// frame release and keep their exact Entry-priced busy coverage.
func TestJoinLimitFeedbackModelRequests(t *testing.T) {
	for _, output := range []bool{true, false} {
		t.Run(map[bool]string{true: "admit", false: "relay"}[output], func(t *testing.T) {
			p := prepareJoinFixture(t)
			r := p.open(t)
			cost := joinWire(16)[2]
			if output {
				r.flow[0].position, r.flow[0].allowed = 0, 0
				ok, err := r.AdmitDemand()
				if err != nil || !ok || r.feedback.requests != 1 || r.feedback.busy != cost {
					t.Fatal("demand", ok, err, r.feedback)
				}
				r.flow[0].position = 1
				r.feedbackProgress(true)
				if r.feedback.requests != 0 || r.feedback.busy != 0 {
					t.Fatal("demand not retired by completed data", r.feedback)
				}
			} else {
				r.flow[1].position, r.flow[1].allowed = 0, 0
				need, err := r.AcceptDemand()
				if err != nil || !need || r.feedback.relays != 1 || r.feedback.busy != cost {
					t.Fatal("relay demand", need, err, r.feedback)
				}
				r.flow[1].position = 1
				r.feedbackProgress(false)
				if r.feedback.relays != 0 || r.feedback.busy != 0 {
					t.Fatal("relay demand not retired by complete input", r.feedback)
				}
			}
			r.Release()
		})
	}
}

// Model coverage cannot return from money already promised or from below
// the protected floor. The obligation remains active until restoration fits.
func TestJoinLimitFeedbackFreeRemainder(t *testing.T) {
	p := prepareJoinFixture(t)
	r := p.open(t)
	cost := joinWire(32)
	r.feedback.offers = 1
	r.feedback.offerSlots[0] = feedbackOffer{active: true, sendPrev: 0, recvPrev: 10}
	r.feedback.busy = cost[2]
	r.flow[1].position = 100
	held := r.held[0]
	r.gross = held + cost[0] - 1
	r.feedbackProgress(false)
	if r.feedback.busy != cost[2] || !r.feedback.offerSlots[0].active || r.feedback.offers != 1 {
		t.Fatal("restored without free remainder")
	}
	r.held[0] = 0
	r.gross = uint64(paidControlReserve) + cost[0] - 1
	r.feedbackProgress(false)
	if r.feedback.busy != cost[2] || !r.feedback.offerSlots[0].active || r.feedback.offers != 1 {
		t.Fatal("restored below the protected floor")
	}
	r.held[0] = held
	r.gross = held + cost[0]
	r.feedbackProgress(false)
	if r.feedback.busy != 0 || r.feedback.offerSlots[0].active || r.feedback.offers != 0 {
		t.Fatal("did not restore with enough free remainder", r.feedback)
	}
	r.Release()
}
