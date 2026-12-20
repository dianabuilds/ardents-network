//go:build join_limits

package channel

import (
	"math"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

const (
	// ADR-0143 allows 12 simultaneous obligations per kind and direction
	// and 8 KiB of Entry-priced control coverage on each side.
	joinFeedbackSlots = 12
	joinFeedbackLimit = 8 << 10
)

// joinControlClass separates received and emitted controls. The offered
// ends travel together, while grants and demands each belong to one
// direction of the ordered stream.
type joinControlClass uint8

const (
	joinOfferIn joinControlClass = iota
	joinOfferOut
	joinGrantIn
	joinGrantOut
	joinDemandIn
	joinDemandOut
	joinControlClasses
)

func joinControlClassOf(kind uint8, output bool) (joinControlClass, bool) {
	switch kind {
	case ardp.KindJoinOffer:
		if output {
			return joinOfferOut, true
		}
		return joinOfferIn, true
	case ardp.KindJoinGrant:
		if output {
			return joinGrantOut, true
		}
		return joinGrantIn, true
	case ardp.KindJoinDemand:
		if output {
			return joinDemandOut, true
		}
		return joinDemandIn, true
	}
	return 0, false
}

// JoinControlToken identifies one charged control obligation. A late or
// copied token cannot settle or abort a successor slot.
type JoinControlToken struct {
	class      joinControlClass
	index      uint8
	generation uint32
	valid      bool
}

type joinOfferObligation struct {
	active, inFlight   bool
	generation         uint32
	sendPrev, recvPrev uint64
	send, recv         uint64
	size               uint64
}

type joinGrantObligation struct {
	active, inFlight bool
	generation       uint32
	prev, end        uint64
	size             uint64
}

type joinDemandObligation struct {
	active, inFlight bool
	generation       uint32
	position         uint64
	size             uint64
}

// joinLedger is fixed size: at most 12 obligations of each kind and
// direction. Obligations are retired only by causal evidence from the
// ordered stream or by a proven unstarted refusal; a local Write return
// alone never releases one.
type joinLedger struct {
	offers    [2][joinFeedbackSlots]joinOfferObligation  // 0 input, 1 output
	grants    [2][joinFeedbackSlots]joinGrantObligation  // 0 input, 1 output
	demands   [2][joinFeedbackSlots]joinDemandObligation // 0 input, 1 output
	busy      uint64                                     // Entry-priced unreturned control coverage
	grantSeen uint64                                     // highest validated grant end received
	sealed    bool
}

func (l *joinLedger) offer(class joinControlClass) *[joinFeedbackSlots]joinOfferObligation {
	if class == joinOfferOut {
		return &l.offers[1]
	}
	return &l.offers[0]
}

func (l *joinLedger) grant(class joinControlClass) *[joinFeedbackSlots]joinGrantObligation {
	if class == joinGrantOut {
		return &l.grants[1]
	}
	return &l.grants[0]
}

func (l *joinLedger) demand(class joinControlClass) *[joinFeedbackSlots]joinDemandObligation {
	if class == joinDemandOut {
		return &l.demands[1]
	}
	return &l.demands[0]
}

// JoinCover is one dedicated account after both initial ends are reserved.
// The holder and each Rendezvous leg own separate copies under their own
// serialization. The two positions are local send and receive respectively.
// The local pipe profile has no Stock provider or lower paid transports.
type JoinCover struct {
	Position, End [2]uint64
	Protected     uint64
	ledger        joinLedger
	nested        *JoinReservation
}

// JoinFeedbackSnapshot is a read-only bounded-account observation for the
// isolated profile's verification. It holds no authority or resource.
type JoinFeedbackSnapshot struct {
	Offers, Grants, Demands [2]uint8
	Busy, Protected         uint64
	Held, Gross             uint64
	Sealed                  bool
}

// FeedbackSnapshot returns the current cover state under its owner lock.
func (a *JoinCover) FeedbackSnapshot(gross uint64) JoinFeedbackSnapshot {
	var s JoinFeedbackSnapshot
	if a == nil {
		return s
	}
	s.Busy, s.Protected, s.Gross, s.Sealed = a.ledger.busy, a.Protected, gross, a.ledger.sealed
	s.Held = a.Remaining(0) + a.Remaining(1) + a.Protected
	for dir := range 2 {
		for i := range a.ledger.offers[dir] {
			if a.ledger.offers[dir][i].active {
				s.Offers[dir]++
			}
		}
		for i := range a.ledger.grants[dir] {
			if a.ledger.grants[dir][i].active {
				s.Grants[dir]++
			}
		}
		for i := range a.ledger.demands[dir] {
			if a.ledger.demands[dir][i].active {
				s.Demands[dir]++
			}
		}
	}
	return s
}

// Remaining is the unconsumed promise for one direction.
func (a *JoinCover) Remaining(i int) uint64 { return a.End[i] - a.Position[i] }

// Restore keeps covered work usable below the full admission bound. Only
// pass blocked after definitive shortage at a real blocked frontier.
func (a *JoinCover) Restore(i int, gross uint64, blocked bool) error {
	left := a.Remaining(i)
	if left > joinRefresh {
		return nil
	}
	held := a.Remaining(0) + a.Remaining(1) + a.Protected
	if held > gross || a.Position[i] > math.MaxUint64-joinWindow {
		return ErrJoinCapacity
	}
	increase := uint64(joinWindow) - left
	if gross < 2*joinWindow+joinControl+paidControlReserve {
		if !blocked || left >= joinMinimum {
			return nil
		}
		// A full extension requires full admission, even on shortage.
		increase = min(increase-1, gross-held)
		if left+increase < joinMinimum {
			return ErrJoinCapacity
		}
	}
	if increase > gross-held {
		return ErrJoinCapacity
	}
	a.End[i] += increase
	return nil
}

// Seal prevents any later causal release. Charges already admitted and
// obligations already in flight remain retained through joined return.
func (a *JoinCover) Seal() {
	if a != nil {
		a.ledger.sealed = true
	}
}

// Control converts prepaid control to a debit outside both positions. For
// kinds 14-16 it reserves one of the twelve class slots and its Entry-priced
// coverage. The witness values supply the ordered report needed for causal
// retirement:
//
//	offer input:  send, receive
//	offer output: previous send, previous receive, send, receive
//	grant input:  end
//	grant output: previous end, end
//	demand:       blocked position
//
// An output obligation stays in flight until Complete or Abort. Never
// recycle a slot merely because a local write completed.
func (a *JoinCover) Control(kind uint8, size uint64, output bool, witness ...uint64) (JoinControlToken, error) {
	if a.Protected < paidControlReserve+size {
		return JoinControlToken{}, ErrJoinCapacity
	}
	class, controlled := joinControlClassOf(kind, output)
	if !controlled {
		a.Protected -= size
		return JoinControlToken{}, nil
	}
	if a.ledger.sealed {
		return JoinControlToken{}, ErrJoinCapacity
	}
	cost := joinWire(size)[2]
	if a.ledger.busy+cost > joinFeedbackLimit {
		return JoinControlToken{}, ErrJoinCapacity
	}
	switch class {
	case joinOfferIn, joinOfferOut:
		needed := 2
		if class == joinOfferOut {
			needed = 4
		}
		if len(witness) < needed {
			return JoinControlToken{}, errJoinFrame
		}
		slots := a.ledger.offer(class)
		for i := range slots {
			rec := &slots[i]
			if rec.active {
				continue
			}
			rec.active = true
			rec.inFlight = class == joinOfferOut
			rec.generation++
			rec.size = size
			if class == joinOfferIn {
				rec.send, rec.recv = witness[0], witness[1]
			} else {
				rec.sendPrev, rec.recvPrev = witness[0], witness[1]
				rec.send, rec.recv = witness[2], witness[3]
			}
			a.ledger.busy += cost
			a.Protected -= size
			return JoinControlToken{class: class, index: uint8(i), generation: rec.generation, valid: true}, nil
		}
	case joinGrantIn, joinGrantOut:
		if class == joinGrantIn {
			if len(witness) < 1 {
				return JoinControlToken{}, errJoinFrame
			}
		} else if len(witness) < 2 {
			return JoinControlToken{}, errJoinFrame
		}
		slots := a.ledger.grant(class)
		for i := range slots {
			rec := &slots[i]
			if rec.active {
				continue
			}
			rec.active = true
			rec.inFlight = class == joinGrantOut
			rec.generation++
			rec.size = size
			if class == joinGrantIn {
				rec.end = witness[0]
			} else {
				rec.prev, rec.end = witness[0], witness[1]
			}
			a.ledger.busy += cost
			a.Protected -= size
			return JoinControlToken{class: class, index: uint8(i), generation: rec.generation, valid: true}, nil
		}
	case joinDemandIn, joinDemandOut:
		if len(witness) < 1 {
			return JoinControlToken{}, errJoinFrame
		}
		slots := a.ledger.demand(class)
		for i := range slots {
			rec := &slots[i]
			if rec.active {
				continue
			}
			rec.active = true
			rec.inFlight = class == joinDemandOut
			rec.generation++
			rec.size = size
			rec.position = witness[0]
			a.ledger.busy += cost
			a.Protected -= size
			return JoinControlToken{class: class, index: uint8(i), generation: rec.generation, valid: true}, nil
		}
	}
	return JoinControlToken{}, ErrJoinCapacity
}

// Complete records physical completion of one admitted output frame. Only
// after this point can the ordered stream witness retire its obligation.
func (a *JoinCover) Complete(tok JoinControlToken, gross uint64) {
	if a == nil || !tok.valid || a.ledger.sealed || !a.live(tok) {
		return
	}
	switch tok.class {
	case joinOfferOut:
		rec := &a.ledger.offers[1][tok.index]
		if !rec.inFlight {
			return
		}
		rec.inFlight = false
	case joinGrantOut:
		rec := &a.ledger.grants[1][tok.index]
		if !rec.inFlight {
			return
		}
		rec.inFlight = false
	case joinDemandOut:
		rec := &a.ledger.demands[1][tok.index]
		if !rec.inFlight {
			return
		}
		rec.inFlight = false
	default:
		return
	}
	a.settle(gross)
}

// Abort removes a proven unstarted output selection. The caller restores
// its Protected coverage and used debit; no wire obligation existed.
func (a *JoinCover) Abort(tok JoinControlToken) {
	if a == nil || !tok.valid || a.ledger.sealed {
		return
	}
	switch tok.class {
	case joinOfferOut:
		a.abortOfferIn(&a.ledger.offers[1][tok.index], tok)
	case joinGrantOut:
		a.abortGrantOut(&a.ledger.grants[1][tok.index], tok)
	case joinDemandOut:
		a.abortDemandOut(&a.ledger.demands[1][tok.index], tok)
	}
}

func (a *JoinCover) live(tok JoinControlToken) bool {
	switch tok.class {
	case joinOfferIn, joinOfferOut:
		rec := &a.ledger.offer(tok.class)[tok.index]
		return rec.active && rec.generation == tok.generation
	case joinGrantIn, joinGrantOut:
		rec := &a.ledger.grant(tok.class)[tok.index]
		return rec.active && rec.generation == tok.generation
	default:
		rec := &a.ledger.demand(tok.class)[tok.index]
		return rec.active && rec.generation == tok.generation
	}
}

func (a *JoinCover) abortOfferIn(rec *joinOfferObligation, tok JoinControlToken) {
	if !rec.active || rec.generation != tok.generation || !rec.inFlight {
		return
	}
	a.releaseBusy(rec.size)
	rec.inFlight = false
	rec.active = false
}

func (a *JoinCover) abortGrantOut(rec *joinGrantObligation, tok JoinControlToken) {
	if !rec.active || rec.generation != tok.generation || !rec.inFlight {
		return
	}
	a.releaseBusy(rec.size)
	rec.inFlight = false
	rec.active = false
}

func (a *JoinCover) abortDemandOut(rec *joinDemandObligation, tok JoinControlToken) {
	if !rec.active || rec.generation != tok.generation || !rec.inFlight {
		return
	}
	a.releaseBusy(rec.size)
	rec.inFlight = false
	rec.active = false
}

func (a *JoinCover) releaseBusy(size uint64) {
	cost := joinWire(size)[2]
	if a.ledger.busy >= cost {
		a.ledger.busy -= cost
	} else {
		a.ledger.busy = 0
	}
}

// restoreCoverage returns the slot's budget coverage only from the
// remaining free account remainder. Already debited bytes and Protected
// stay untouched; the protected 16 KiB floor remains included in held.
// A refusal keeps the obligation active for a later causal retry.
func (a *JoinCover) restoreCoverage(size, gross uint64) bool {
	if a.ledger.sealed {
		return false
	}
	cost := joinWire(size)[2]
	held := a.Remaining(0) + a.Remaining(1) + a.Protected
	if gross < held || gross-held < cost {
		return false
	}
	a.releaseBusy(size)
	return true
}

func (a *JoinCover) retireOfferIn(i int, gross uint64) {
	rec := &a.ledger.offers[0][i]
	if a.ledger.sealed || !rec.active || rec.inFlight {
		return
	}
	size := rec.size
	if !a.restoreCoverage(size, gross) {
		return
	}
	rec.active = false
	if a.nested != nil {
		a.nested.releaseNestedControl(size, true)
	}
}

func (a *JoinCover) retireOfferOut(i int, gross uint64) {
	rec := &a.ledger.offers[1][i]
	if a.ledger.sealed || !rec.active || rec.inFlight {
		return
	}
	size := rec.size
	if !a.restoreCoverage(size, gross) {
		return
	}
	rec.active = false
	if a.nested != nil {
		a.nested.releaseNestedControl(size, false)
	}
}

func (a *JoinCover) retireGrantIn(i int, gross uint64) {
	rec := &a.ledger.grants[0][i]
	if a.ledger.sealed || !rec.active || rec.inFlight {
		return
	}
	size := rec.size
	if !a.restoreCoverage(size, gross) {
		return
	}
	rec.active = false
	if a.nested != nil {
		a.nested.releaseNestedControl(size, true)
	}
}

func (a *JoinCover) retireGrantOut(i int, gross uint64) {
	rec := &a.ledger.grants[1][i]
	if a.ledger.sealed || !rec.active || rec.inFlight {
		return
	}
	size := rec.size
	if !a.restoreCoverage(size, gross) {
		return
	}
	rec.active = false
	if a.nested != nil {
		a.nested.releaseNestedControl(size, false)
	}
}

func (a *JoinCover) retireDemandIn(i int, gross uint64) {
	rec := &a.ledger.demands[0][i]
	if a.ledger.sealed || !rec.active || rec.inFlight {
		return
	}
	size := rec.size
	if !a.restoreCoverage(size, gross) {
		return
	}
	rec.active = false
	if a.nested != nil {
		a.nested.releaseNestedControl(size, true)
	}
}

func (a *JoinCover) retireDemandOut(i int, gross uint64) {
	rec := &a.ledger.demands[1][i]
	if a.ledger.sealed || !rec.active || rec.inFlight {
		return
	}
	size := rec.size
	if !a.restoreCoverage(size, gross) {
		return
	}
	rec.active = false
	if a.nested != nil {
		a.nested.releaseNestedControl(size, false)
	}
}

// settle applies ordered-stream witnesses already observed at this leg.
// Passing the previous grant end on validated input witnesses a usable
// increase; passing the previous offered end witnesses an offered advance.
func (a *JoinCover) settle(gross uint64) {
	if a.ledger.sealed {
		return
	}
	pos := a.Position[1]
	for i := range a.ledger.grants[1] {
		rec := &a.ledger.grants[1][i]
		if rec.active && !rec.inFlight && rec.prev < pos {
			a.retireGrantOut(i, gross)
		}
	}
	for i := range a.ledger.offers[1] {
		rec := &a.ledger.offers[1][i]
		if rec.active && !rec.inFlight && (a.ledger.grantSeen > rec.sendPrev || pos > rec.recvPrev) {
			a.retireOfferOut(i, gross)
		}
	}
}

// AcceptGrantInput applies one validated ordered kind 15 at the holder.
// A strictly larger grant passes earlier grant ends; its offer witness may
// also confirm earlier emitted offers. A repeated or dominated grant has no
// effect beyond its paid bytes and retires only its own slot.
func (a *JoinCover) AcceptGrantInput(tok JoinControlToken, old, end, gross uint64) {
	if a == nil || !tok.valid || tok.class != joinGrantIn || a.ledger.sealed || !a.live(tok) {
		return
	}
	rec := &a.ledger.grants[0][tok.index]
	if rec.end != end {
		return
	}
	if max(old, end) > a.ledger.grantSeen {
		a.ledger.grantSeen = max(old, end)
	}
	if end > old {
		for i := range a.ledger.grants[0] {
			if uint8(i) == tok.index {
				continue
			}
			other := &a.ledger.grants[0][i]
			if other.active && !other.inFlight && other.end < end {
				a.retireGrantIn(i, gross)
			}
		}
		a.settle(gross)
		return
	}
	a.retireGrantIn(int(tok.index), gross)
}

// ReceiveOffer applies one validated ordered kind 14 at Rendezvous. A
// strictly advancing offer subsumes every earlier offer it dominates; an
// exact repeat or dominated report changes nothing and frees only its own
// slot.
func (a *JoinCover) ReceiveOffer(tok JoinControlToken, send, receive, oldSend, oldRecv, gross uint64) {
	if a == nil || !tok.valid || tok.class != joinOfferIn || a.ledger.sealed || !a.live(tok) {
		return
	}
	newSend, newRecv := max(oldSend, send), max(oldRecv, receive)
	if newSend == oldSend && newRecv == oldRecv {
		a.retireOfferIn(int(tok.index), gross)
		return
	}
	for i := range a.ledger.offers[0] {
		if uint8(i) == tok.index {
			continue
		}
		rec := &a.ledger.offers[0][i]
		if rec.active && !rec.inFlight && rec.send <= newSend && rec.recv <= newRecv {
			a.retireOfferIn(i, gross)
		}
	}
}

// ObserveDemandInput records whether an ordered kind 16 started a new
// blocked round. A duplicate or already covered demand retires only its own
// slot; a new round stays until another complete frame is consumed.
func (a *JoinCover) ObserveDemandInput(tok JoinControlToken, newRound bool, gross uint64) {
	if a == nil || !tok.valid || tok.class != joinDemandIn || a.ledger.sealed || !a.live(tok) {
		return
	}
	if !newRound {
		a.retireDemandIn(int(tok.index), gross)
	}
}

// ObserveInputBytes applies one validated complete ingress BYTES frame.
// Passing previous grant or offered receive ends retires those obligations,
// and consumption of another complete frame ends the current demand round.
func (a *JoinCover) ObserveInputBytes(gross uint64) {
	if a == nil || a.ledger.sealed {
		return
	}
	pos := a.Position[1]
	for i := range a.ledger.demands[0] {
		rec := &a.ledger.demands[0][i]
		if rec.active && !rec.inFlight && rec.position < pos {
			a.retireDemandIn(i, gross)
		}
	}
	for i := range a.ledger.offers[1] {
		rec := &a.ledger.offers[1][i]
		if rec.active && !rec.inFlight && rec.recvPrev < pos {
			a.retireOfferOut(i, gross)
		}
	}
	a.settle(gross)
}

// ObserveOutputBytes applies one complete locally emitted BYTES frame.
// It ends the holder's own demand round at the advanced send position.
func (a *JoinCover) ObserveOutputBytes(gross uint64) {
	if a == nil || a.ledger.sealed {
		return
	}
	pos := a.Position[0]
	for i := range a.ledger.demands[1] {
		rec := &a.ledger.demands[1][i]
		if rec.active && !rec.inFlight && rec.position < pos {
			a.retireDemandOut(i, gross)
		}
	}
}

// RetireDemandOutBefore ends one relayed demand round when the opposite
// ordered sender consumed another complete frame past the blocked position.
func (a *JoinCover) RetireDemandOutBefore(position, gross uint64) {
	if a == nil || a.ledger.sealed {
		return
	}
	for i := range a.ledger.demands[1] {
		rec := &a.ledger.demands[1][i]
		if rec.active && !rec.inFlight && rec.position < position {
			a.retireDemandOut(i, gross)
		}
	}
}
