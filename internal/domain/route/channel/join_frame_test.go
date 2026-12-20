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
// After seal no late completion or abort returns anything.
func TestJoinLimitFeedbackSlotsAndSeal(t *testing.T) {
	const gross = 4 << 20
	cover := JoinCover{End: [2]uint64{joinWindow, joinWindow}, Protected: 1 << 20}
	var tokens [12]JoinControlToken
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
	// A sealed device releases nothing on late abort, completion or causal
	// progress, and admits no successor obligation.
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
	if u, v, err := r.AdmitOffer(); err != nil || u == 0 || v == 0 || r.feedback.offers != 1 || r.feedback.busy == 0 {
		t.Fatal("offer", u, v, err, r.feedback)
	}
	spent := r.feedback.spent
	requireCover(t, r.ApplyGrant(393248))
	if r.feedback.offers != 0 || r.feedback.spent == spent {
		t.Fatal("offer was not causally retired", r.feedback)
	}
	if r.feedback.grants != 1 {
		t.Fatal("grant slot", r.feedback)
	}
	finishJoinBody(t, r, false, 65536)
	if r.feedback.grants != 1 {
		t.Fatal("premature grant release", r.feedback)
	}
	finishJoinBody(t, r, false, 65536)
	if r.feedback.grants != 0 {
		t.Fatal("grant not released by passed end", r.feedback)
	}
	r.Release()
	p.check(t, 3178496, 0, 0)
}
