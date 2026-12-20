//go:build join_limits

package channel

import (
	"math"
	"net"
)

// Keep paid feedback separate from C and the 16 KiB floor. Obligations are
// reused only after ordered-stream causal evidence or a proven unstarted
// refusal; a local Write return alone proves nothing. A combined offer is
// charged to both directions for the single 8 KiB budget.
const joinModelFeedbackSlots = 12

type feedbackPusher func() bool

func (p feedbackPusher) push() bool { return p() }

type feedbackOffer struct {
	active             bool
	sendPrev, recvPrev uint64
}

type feedbackGrant struct {
	active        bool
	previous, end uint64
}

type feedbackDemand struct {
	active   bool
	position uint64
}

type joinFeedback struct {
	spent                            joinAmounts
	offers, grants, requests, relays uint8
	busy                             uint64
	grantSeen                        uint64
	offerSlots                       [joinModelFeedbackSlots]feedbackOffer
	grantSlots                       [joinModelFeedbackSlots]feedbackGrant
	requestSlots                     [joinModelFeedbackSlots]feedbackDemand
	relaySlots                       [joinModelFeedbackSlots]feedbackDemand
}

func (r *JoinReservation) chargeFeedback(count *uint8, slots interface {
	push() bool
}, size uint64) error {
	cost := joinWire(size)
	if r.nested != nil || r.closed || r.retiring || r.released || *count >= joinModelFeedbackSlots ||
		r.feedback.busy+cost[2] > 8<<10 || !slots.push() {
		return ErrJoinCapacity
	}
	*count++
	r.feedback.busy += cost[2]
	for i, n := range cost {
		r.feedback.spent[i] += n
		r.debit(i, n)
	}
	return nil
}

func (r *JoinReservation) retireFeedback(size uint64) bool {
	cost := joinWire(size)
	if !(r.gross >= uint64(paidControlReserve)+cost[0]) ||
		r.gross < r.held[0] || r.gross-r.held[0] < cost[0] {
		return false
	}
	for i, p := range r.parents() {
		if p.availableLocked() < cost[i+1] {
			return false
		}
	}
	if r.feedback.busy >= cost[2] {
		r.feedback.busy -= cost[2]
	}
	return true
}

func (r *JoinReservation) sealedFeedback() bool {
	return r.closed || r.retiring || r.released
}

// feedbackProgress retires obligations only from complete ordered frames
// or validated grants. It never refunds debited bytes; coverage returns
// only from the remaining free remainder.
func (r *JoinReservation) feedbackProgress(output bool) {
	if r.sealedFeedback() {
		return
	}
	f := &r.feedback
	for i := range f.offerSlots {
		s := &f.offerSlots[i]
		if !s.active {
			continue
		}
		if (f.grantSeen > s.sendPrev || r.flow[1].position > s.recvPrev) && r.retireFeedback(32) {
			s.active = false
			f.offers--
		}
	}
	for i := range f.grantSlots {
		s := &f.grantSlots[i]
		if s.active && r.flow[0].position > s.previous && r.retireFeedback(24) {
			s.active = false
			f.grants--
		}
	}
	if output {
		for i := range f.requestSlots {
			s := &f.requestSlots[i]
			if s.active && r.flow[0].position > s.position && r.retireFeedback(16) {
				s.active = false
				f.requests--
			}
		}
	} else {
		for i := range f.relaySlots {
			s := &f.relaySlots[i]
			if s.active && r.flow[1].position > s.position && r.retireFeedback(16) {
				s.active = false
				f.relays--
			}
		}
	}
}

// AdmitOffer is the physical admission of one combined kind 14. Recheck
// both full restoration and all rounded deltas under the original locks.
// If funding is short the old end remains usable. No purchase is inferred.
func (r *JoinReservation) AdmitOffer() (send, receive uint64, err error) {
	if r == nil || r.self != r || !r.side {
		return 0, 0, net.ErrClosed
	}
	r.lock()
	defer r.unlock()
	if err := r.current(); err != nil {
		return 0, 0, err
	}
	var delta joinAmounts
	var next [2]uint64
	for i, d := range r.flow {
		next[i] = d.offer
		left := d.offer - d.position
		if d.active != nil || left > joinRefresh {
			continue
		}
		if d.position > math.MaxUint64-joinWindow {
			return 0, 0, errJoinFrame
		}
		next[i] = d.position + joinWindow
		old := joinPromise(left)
		for j, n := range joinPromise(joinWindow) {
			delta[j] += n - old[j]
		}
	}
	if delta[0] == 0 {
		return 0, 0, nil
	}
	if !r.fits(0) {
		return 0, 0, ErrJoinCapacity
	}
	slots := &r.feedback.offerSlots
	pushOffer := func() bool {
		for i := range slots {
			if !slots[i].active {
				slots[i] = feedbackOffer{active: true, sendPrev: r.flow[0].offer, recvPrev: r.flow[1].offer}
				return true
			}
		}
		return false
	}
	if err := r.chargeFeedback(&r.feedback.offers, feedbackPusher(pushOffer), 32); err != nil {
		return 0, 0, err
	}
	for i, n := range delta {
		r.held[i] += n
		if i != 0 {
			r.parents()[i-1].joins.live += n
		}
	}
	r.flow[0].offer = next[0]
	r.flow[1].offer = next[1]
	r.flow[1].allowed = next[1]
	return next[0], next[1], nil
}

// AdmitDemand admits one ordered empty kind 16 for pending ciphertext.
// Only another complete frame can start another round at a new position.
func (r *JoinReservation) AdmitDemand() (bool, error) {
	if r == nil || r.self != r || !r.side {
		return false, net.ErrClosed
	}
	r.lock()
	defer r.unlock()
	if err := r.current(); err != nil {
		return false, err
	}
	d := &r.flow[0]
	if d.active != nil || d.demand || d.allowed-d.position >= joinMinimum {
		return false, nil
	}
	if d.position > math.MaxUint64-joinMinimum {
		return false, errJoinFrame
	}
	pushDemand := func() bool {
		for i := range r.feedback.requestSlots {
			if !r.feedback.requestSlots[i].active {
				r.feedback.requestSlots[i] = feedbackDemand{active: true, position: d.position}
				return true
			}
		}
		return false
	}
	if err := r.chargeFeedback(&r.feedback.requests, feedbackPusher(pushDemand), 16); err != nil {
		return false, err
	}
	d.demand = true
	return true, nil
}

// AcceptDemand consumes the regenerated request on the receiving leg.
// Even a crossing request already covered by an offer pays its full cost.
func (r *JoinReservation) AcceptDemand() (bool, error) {
	if r == nil || r.self != r || !r.side {
		return false, net.ErrClosed
	}
	r.lock()
	defer r.unlock()
	if err := r.current(); err != nil {
		return false, err
	}
	d := &r.flow[1]
	if d.active != nil || d.demand || d.position > math.MaxUint64-joinMinimum {
		return false, errJoinFrame
	}
	pushRelay := func() bool {
		for i := range r.feedback.relaySlots {
			if !r.feedback.relaySlots[i].active {
				r.feedback.relaySlots[i] = feedbackDemand{active: true, position: d.position}
				return true
			}
		}
		return false
	}
	if err := r.chargeFeedback(&r.feedback.relays, feedbackPusher(pushRelay), 16); err != nil {
		return false, err
	}
	d.demand = true
	return d.allowed-d.position < joinMinimum, nil
}

// ApplyGrant consumes an authenticated kind 15 on this exact generation.
// An offer, a local write return or a partial crossing grant cannot wake
// blocked ciphertext. Even dominated valid controls consume paid bytes.
func (r *JoinReservation) ApplyGrant(end uint64) error {
	if r == nil || r.self != r || !r.side {
		return net.ErrClosed
	}
	r.lock()
	defer r.unlock()
	if err := r.current(); err != nil {
		return err
	}
	d := &r.flow[0]
	if end < joinWindow || end > d.offer {
		return errJoinFrame
	}
	old := d.allowed
	pushGrant := func() bool {
		for i := range r.feedback.grantSlots {
			if !r.feedback.grantSlots[i].active {
				r.feedback.grantSlots[i] = feedbackGrant{active: true, previous: old, end: end}
				return true
			}
		}
		return false
	}
	if err := r.chargeFeedback(&r.feedback.grants, feedbackPusher(pushGrant), 24); err != nil {
		return err
	}
	r.feedback.grantSeen = max(r.feedback.grantSeen, old, end)
	if end > old {
		d.allowed = end
		for i := range r.feedback.grantSlots {
			s := &r.feedback.grantSlots[i]
			if s.active && s.end < end && r.retireFeedback(24) {
				s.active = false
				r.feedback.grants--
			}
		}
	} else {
		for i := range r.feedback.grantSlots {
			s := &r.feedback.grantSlots[i]
			if s.active && s.end == end && s.previous == old && r.retireFeedback(24) {
				s.active = false
				r.feedback.grants--
				break
			}
		}
	}
	if d.allowed-d.position >= joinMinimum {
		d.demand = false
	}
	r.feedbackProgress(false)
	return nil
}
