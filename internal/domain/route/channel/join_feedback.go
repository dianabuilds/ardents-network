//go:build join_limits

package channel

import (
	"math"
	"net"
)

// Keep paid feedback separate from C and the 16 KiB floor. This bounded
// profile never reuses a control slot based on a local Write return.
// A combined offer occupies a slot in both directions.
type joinFeedback struct {
	spent                            joinAmounts
	offers, grants, requests, relays uint8
}

func (r *JoinReservation) chargeFeedback(count *uint8, size uint64) error {
	cost := joinWire(size)
	if r.nested != nil || *count >= 12 || r.feedback.spent[2]+cost[2] > 8<<10 {
		return ErrJoinCapacity
	}
	*count++
	for i, n := range cost {
		r.feedback.spent[i] += n
		r.debit(i, n)
	}
	return nil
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
	if err := r.chargeFeedback(&r.feedback.offers, 32); err != nil {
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
	if err := r.chargeFeedback(&r.feedback.requests, 16); err != nil {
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
	if err := r.chargeFeedback(&r.feedback.relays, 16); err != nil {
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
	if err := r.chargeFeedback(&r.feedback.grants, 24); err != nil {
		return err
	}
	d.allowed = max(d.allowed, end)
	if d.allowed-d.position >= joinMinimum {
		d.demand = false
	}
	return nil
}
