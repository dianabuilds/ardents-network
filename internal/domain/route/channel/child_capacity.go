package channel

import (
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

var errSharedChildCapacity = errors.New("route shared child capacity unavailable")

const (
	workChildren    = uint32(256)
	controlChildren = uint32(2)
)

// newChildLocked claims one original lane under both the session and shared
// principal bounds. Controls use ordinary capacity first; only the four named
// purposes may borrow the extra reserve. The claim is fixed until physical
// Finish, even if an ordinary slot becomes available in the meantime.
func (s *Session) newChildLocked(id uint32, body []byte) (*Lane, error) {
	if err := validateChildOpenShape(s.nodeCarrier, body); err != nil {
		return nil, err
	}
	// Unclassified siblings cannot borrow a protected JOIN envelope. An
	// issuing Source reserves its Stock slot so serialized control terminals
	// (Stock copies, descriptor lookup, replacement submission) may still open
	// on the same Interior while its own JOIN holds that envelope.
	if s.joins.reserved() != 0 && (s.joins.stockCount() == 0 || !reservedControlOpen(body)) {
		return nil, errSharedChildCapacity
	}
	reserved := s.live-s.reservedControls >= workChildren
	if reserved && (s.reservedControls >= controlChildren || !reservedControlOpen(body)) {
		return nil, errors.New("route child unavailable")
	}
	if !s.queues.child() {
		return nil, errSharedChildCapacity
	}
	relay, ok := s.reserveRelayLocked(body)
	if !ok {
		s.queues.releaseChild()
		return nil, errSharedChildCapacity
	}
	l := s.newLaneLocked(id)
	l.relay = relay
	s.editionOpenBound(l, body)
	s.prepareForwardingChildLocked(l, body)
	l.reservedControl = reserved
	if reserved {
		s.reservedControls++
	}
	return l, nil
}

// refuseChild sends a terminal for an already consumed incoming ID. Only
// the bounded control reservation owns work here, through the session's
// writer join. The reader never waits for a turn or a physical write.
func (s *Session) refuseChild(id uint32, body []byte) {
	opened, err := decodeChildOpen(body)
	if err != nil {
		return
	}
	end := MinDeadline(MinDeadline(s.end, opened.Deadline), time.Now().Add(time.Second))
	s.mu.Lock()
	// This optional reply can take only the first 17 bytes of an empty
	// control queue. Its charge lasts through preparation and physical
	// output, so no second refusal can contend for the remaining space.
	if s.controlQueued != 0 {
		s.mu.Unlock()
		return
	}
	control := &Lane{s: s, id: id, ctx: s.ctx, cleanupEnd: end}
	f := ardp.Frame{Kind: ardp.KindClose, Lane: id, Body: []byte{1}}
	turn, release, err := s.reserveOutputLocked(control, f, true)
	s.mu.Unlock()
	if err != nil {
		return
	}
	go func() {
		defer release()
		// An unemitted refusal grants nothing. The writer itself retires
		// the session on authority loss or a failed physical write.
		_ = s.writeReserved(turn, f, true, nil, false, nil)
	}()
}

// The framing reader delegates ordinary OPEN semantic checks to its handler.
// An extra control claim additionally requires canonical recipient grammar;
// neither its public purpose nor this capacity claim grants role authority.
func reservedControlOpen(body []byte) bool {
	opened, err := decodeChildOpen(body)
	if err != nil {
		return false
	}
	switch ardp.Purpose(opened.Purpose) {
	case ardp.PurposeAuthorization, ardp.PurposeIssuer, ardp.PurposeReachability, ardp.PurposeIntroduction, ardp.PurposeSubmission:
		return true
	}
	return false
}

// finishChildLocked is shared by original Lane Finish and joined parent Close.
// A peer CLOSE or failed setup cannot return a slot before its owner joins.
func (s *Session) finishChildLocked(l *Lane) {
	if l.finished {
		return
	}
	l.finished = true
	l.sendCreditMetric.Decrease(uint64(l.credit))
	l.receiveCreditMetric.Decrease(uint64(l.receive))
	l.sendCreditMetric = measurement.Gauge{}
	l.receiveCreditMetric = measurement.Gauge{}
	s.live--
	if l.reservedControl {
		s.reservedControls--
	}
	if !s.joins.ownsChild(l) {
		s.queues.releaseChild()
	}
}
