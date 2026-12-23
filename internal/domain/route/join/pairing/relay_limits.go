package pairing

import (
	"encoding/binary"
	"errors"
	"math"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

const minimumJoinFrame = ardp.HeaderSize + 1

var errLimitedInput = errors.New("invalid JOIN transfer")

// All fields belong to the pair lock. grant and the request flags refer
// to the direction entering this side. A validated frame alone starts
// another round. Feedback never borrows either pump's scratch frame.
type limitRelay struct {
	cover                          framing.JoinCover
	sendOffer, receiveOffer, grant uint64
	outputToken                    framing.JoinControlToken
	requested, relayed             bool
	accepting                      bool
	refillTokens                   [refillTokenHistory][32]byte
	refillNext, refillCount        uint8
	wake                           chan struct{}
}

func (p *joinPair) relayLimits(sides [2]*joinSide) {
	for _, s := range sides {
		if err := s.deadline(s.hello.Deadline, false); err != nil {
			p.stop(err)
			return
		}
	}
	p.owner.mu.Lock()
	if p.sealed {
		p.owner.mu.Unlock()
		return
	}
	for _, s := range sides {
		d := s.transfer
		d.cover = framing.JoinCover{End: s.ends, Protected: s.protected}
		s.ends, s.protected = [2]uint64{}, 0
		d.sendOffer, d.receiveOffer, d.grant = ardp.InitialJoinEnd, ardp.InitialJoinEnd, ardp.InitialJoinEnd
	}
	p.owner.mu.Unlock()
	completed := make(chan joinPumpResult, 2)
	for i, s := range sides {
		peer := sides[1-i]
		// Join all independent control writers before the terminal tail.
		p.refills.Go(func() { s.limitFeedback(peer) })
		go func() { completed <- s.pumpLimits(peer) }()
	}
	p.finishRelay(sides, completed, (*joinSide).closeLimited)
	// The terminal path already interrupted both readers and joined all
	// writers, including CLOSE. There is no remaining I/O to deadline on
	// a raw pipe whose holder may already have closed. Join both closes.
	p.interruptOnce.Do(func() {
		var closes sync.WaitGroup
		for _, s := range sides {
			closes.Go(func() { s.closeOnce.Do(func() { s.closeErr = s.conn.Close() }) })
		}
		closes.Wait()
	})
}

// Called under the pair lock after either side changes. Only wake a
// control writer that can actually take a turn.
func (s *joinSide) signalLimits(peer *joinSide) {
	if kind, _ := s.feedbackDue(peer); kind == 0 {
		return
	}
	select {
	case s.transfer.wake <- struct{}{}:
	default:
	}
}

// A read can complete while an offer, a grant or physical retirement is
// running. Revalidate the exact side and position under the owner lock.
func (s *joinSide) limitRemaining() uint64 {
	s.pair.owner.mu.Lock()
	defer s.pair.owner.mu.Unlock()
	if s.pair.sealed || s.eof {
		return 0
	}
	return s.transfer.grant - s.transfer.cover.Position[1]
}

// Observe outside the pair lock. On refusal close admission before
// returning to a pump or writer. Dispatch of its result may be delayed
// while another writer is between its two observations and admission.
func (s *joinSide) checkLimited() error {
	return s.sealLimitedFailure(s.current())
}

func (s *joinSide) sealLimitedFailure(err error) error {
	if err != nil {
		p := s.pair
		p.owner.mu.Lock()
		p.sealLocked(err)
		p.owner.mu.Unlock()
	}
	return err
}

func (s *joinSide) pumpLimits(peer *joinSide) joinPumpResult {
	buf := make([]byte, ardp.HeaderSize+ardp.MaximumJoinBytes)
	defer clear(buf)
	p := s.pair
	for {
		raw, err := ardp.ReadLimitedJoin(s.conn, buf, false, s.limitRemaining, s.canRefill)
		if err != nil {
			return joinPumpResult{err: &joinReadFailure{cause: err}}
		}
		if err = s.checkLimited(); err != nil {
			return joinPumpResult{err: err}
		}
		p.owner.mu.Lock()
		if p.sealed {
			p.owner.mu.Unlock()
			return joinPumpResult{}
		}
		err = s.takeLimited(peer, raw)
		if err == nil {
			s.signalLimits(peer)
			peer.signalLimits(s)
		}
		p.owner.mu.Unlock()
		if errors.Is(err, framing.ErrJoinCapacity) {
			return joinPumpResult{terminal: true, status: 2}
		}
		if err != nil {
			return joinPumpResult{err: err}
		}
		switch raw[6] {
		case ardp.KindClose:
			return joinPumpResult{terminal: true, status: raw[ardp.HeaderSize]}
		case ardp.KindBytes, ardp.KindEOF:
			// No next header (in particular no demand) before this write
			// returns. The other pump and both control writers remain live.
			if err = peer.outputLimited(s, raw); err != nil {
				return joinPumpResult{err: err, write: true}
			}
		}
	}
}

func (s *joinSide) takeLimited(peer *joinSide, raw []byte) error {
	d := s.transfer
	c := &d.cover
	n := uint64(len(raw))
	if err := s.currentCaller(); err != nil {
		return err
	}
	if n > s.limit-s.used {
		return errInitialCover
	}
	if raw[6] == ardp.KindBytes {
		if s.eof || n > d.grant-c.Position[1] || n > c.Remaining(1) {
			return errLimitedInput
		}
		s.used += n
		c.Position[1] += n
		d.requested, d.relayed = false, false
		if err := c.Restore(1, s.limit-s.used, false); err != nil {
			return err
		}
		// Passing the previous granted end and consuming another complete
		// frame witness their causal retirement. The peer's relayed demand
		// round belongs to this same direction and ends here too.
		c.ObserveInputBytes(s.limit - s.used)
		peer.transfer.cover.RetireDemandOutBefore(c.Position[1], peer.limit-peer.used)
		return nil
	}
	var tok framing.JoinControlToken
	var err error
	switch raw[6] {
	case ardp.KindJoinOffer:
		tok, err = c.Control(raw[6], n, false, binary.BigEndian.Uint64(raw[16:]), binary.BigEndian.Uint64(raw[24:]))
	case ardp.KindJoinDemand:
		tok, err = c.Control(raw[6], n, false, c.Position[1])
	default:
		_, err = c.Control(raw[6], n, false)
	}
	if err != nil {
		return err
	}
	s.used += n
	switch raw[6] {
	case ardp.KindAdmit:
		defer clear(raw[ardp.HeaderSize:])
		return s.beginLimitedRefill(peer, raw[ardp.HeaderSize+1:])
	case ardp.KindJoinOffer:
		send, receive := binary.BigEndian.Uint64(raw[16:]), binary.BigEndian.Uint64(raw[24:])
		if !validEnd(send, c.Position[1]) || !validEnd(receive, c.Position[0]) ||
			send < d.sendOffer && receive > d.receiveOffer || send > d.sendOffer && receive < d.receiveOffer {
			return errLimitedInput
		}
		oldSend, oldRecv := d.sendOffer, d.receiveOffer
		d.sendOffer, d.receiveOffer = max(send, d.sendOffer), max(receive, d.receiveOffer)
		c.ReceiveOffer(tok, send, receive, oldSend, oldRecv, s.limit-s.used)
		return errors.Join(s.restoreDemand(peer), peer.restoreDemand(s))
	case ardp.KindJoinDemand:
		if s.eof || c.Position[1] > math.MaxUint64-minimumJoinFrame {
			return errLimitedInput
		}
		if d.requested || d.grant-c.Position[1] >= minimumJoinFrame {
			c.ObserveDemandInput(tok, false, s.limit-s.used)
			return nil
		}
		d.requested = true
		c.ObserveDemandInput(tok, true, s.limit-s.used)
		return s.restoreDemand(peer)
	case ardp.KindEOF:
		if s.eof {
			return errLimitedInput
		}
		s.eof = true
	}
	return nil
}

func validEnd(end, pos uint64) bool {
	return end >= ardp.InitialJoinEnd && (end <= pos || end-pos <= ardp.InitialJoinEnd)
}

func (s *joinSide) limitFeedback(peer *joinSide) {
	p := s.pair
	for {
		select {
		case <-p.stopped:
			return
		case <-s.transfer.wake:
			p.owner.mu.Lock()
			kind, _ := s.feedbackDue(peer)
			p.owner.mu.Unlock()
			if kind == 0 {
				continue
			}
			if err := s.outputLimited(peer, nil); err != nil {
				p.stop(err)
				return
			}
		}
	}
}

// Check under the pair lock before taking a turn, then recompute at
// actual selection instead of queueing a stale absolute end.
func (s *joinSide) feedbackDue(peer *joinSide) (uint8, uint64) {
	if s.pair.sealed {
		return 0, 0
	}
	d, opposite := s.transfer, peer.transfer
	if d.accepting {
		return ardp.KindAccept, 0
	}
	if opposite.requested && !opposite.relayed && !peer.eof &&
		opposite.cover.Position[1] == d.cover.Position[0] && d.receiveOffer-d.cover.Position[0] < minimumJoinFrame {
		return ardp.KindJoinDemand, 0
	}
	end := min(d.sendOffer, opposite.receiveOffer, d.cover.End[1], opposite.cover.End[0])
	if !s.eof && end > d.grant && end-d.cover.Position[1] >= minimumJoinFrame {
		return ardp.KindJoinGrant, end
	}
	return 0, 0
}

// One writer per leg. A nil frame asks for a ready local control.
// Exposure precedes the call so a report crossing its return can already
// rely on this frame. Only proven non-admission restores its debit.
func (s *joinSide) outputLimited(peer *joinSide, raw []byte) error {
	s.outputMu.Lock()
	defer s.outputMu.Unlock()
	// A pump racing the feedback worker must not put another large
	// write ahead of ready feedback. Allow one control, then the body.
	// Each turn rechecks both authorities and the latest intersection.
	if raw != nil && raw[6] == ardp.KindBytes {
		p := s.pair
		p.owner.mu.Lock()
		kind, _ := s.feedbackDue(peer)
		p.owner.mu.Unlock()
		if kind != 0 {
			if err := s.outputTurn(peer, nil); err != nil {
				return err
			}
		}
	}
	return s.outputTurn(peer, raw)
}

// Check both original callers before observing their common receiving duty.
// Output admission checks both callers again under the pair lock.
func (s *joinSide) checkLimitedOutput(peer *joinSide) error {
	if !s.sharedAuthority || !peer.sharedAuthority {
		if err := s.checkLimited(); err != nil {
			return err
		}
		return peer.checkLimited()
	}
	if err := s.currentCaller(); err != nil {
		return s.sealLimitedFailure(err)
	}
	if err := peer.currentCaller(); err != nil {
		return s.sealLimitedFailure(err)
	}
	return s.sealLimitedFailure(s.pair.owner.authority.CheckJoinPair(s.hello, peer.hello))
}

func (s *joinSide) outputTurn(peer *joinSide, raw []byte) error {
	if err := s.checkLimitedOutput(peer); err != nil {
		return err
	}
	p := s.pair
	p.owner.mu.Lock()
	if p.sealed {
		p.owner.mu.Unlock()
		return nil
	}
	if err := errors.Join(s.currentCaller(), peer.currentCaller()); err != nil {
		p.owner.mu.Unlock()
		return err
	}
	if raw == nil {
		kind, end := s.feedbackDue(peer)
		switch kind {
		case ardp.KindAccept:
			f, err := ardp.AcceptFrame(0, framing.Window)
			if err == nil {
				raw, err = ardp.EncodeFrame(f)
			}
			if err != nil {
				p.owner.mu.Unlock()
				return err
			}
			s.transfer.accepting = false
		case ardp.KindJoinDemand:
			raw = ardp.JoinFeedback(kind)
		case ardp.KindJoinGrant:
			raw = ardp.JoinFeedback(kind, end)
		default:
			p.owner.mu.Unlock()
			return nil
		}
	}
	c := &s.transfer.cover
	n, kind := uint64(len(raw)), raw[6]
	var tok framing.JoinControlToken
	if kind == ardp.KindBytes {
		if n > c.Remaining(0) || n > s.transfer.receiveOffer-c.Position[0] {
			p.owner.mu.Unlock()
			return errInitialCover
		}
		// The sender position includes this admitted frame. Reserve the
		// next horizon before concurrent ingress can spend the balance.
		c.Position[0] += n
		if err := c.Restore(0, s.limit-s.used-n, false); err != nil {
			c.Position[0] -= n
			p.owner.mu.Unlock()
			return err
		}
	} else {
		switch kind {
		case ardp.KindJoinGrant:
			end := binary.BigEndian.Uint64(raw[16:])
			var err error
			tok, err = c.Control(kind, n, true, s.transfer.grant, end)
			if err != nil {
				p.owner.mu.Unlock()
				return err
			}
			s.transfer.grant = end
		case ardp.KindJoinDemand:
			var err error
			tok, err = c.Control(kind, n, true, c.Position[0])
			if err != nil {
				p.owner.mu.Unlock()
				return err
			}
			peer.transfer.relayed = true
		default:
			var err error
			if _, err = c.Control(kind, n, true); err != nil {
				p.owner.mu.Unlock()
				return err
			}
		}
	}
	s.transfer.outputToken = tok
	s.used += n
	s.activeKind = kind
	p.owner.mu.Unlock()
	out := framing.WriteRelayedJoinFrame(s.conn, raw)
	p.owner.mu.Lock()
	s.activeKind = 0
	if kind == ardp.KindAccept {
		// The serialized response has returned from physical output; only
		// now can this side admit another lane-zero refill.
		s.cancelRefill = nil
	}
	tok = s.transfer.outputToken
	s.transfer.outputToken = framing.JoinControlToken{}
	if out.Unstarted() {
		s.used -= n
		if kind == ardp.KindBytes {
			c.Position[0] -= n
		} else {
			c.Protected += n
			c.Abort(tok)
		}
	} else if out.Err() == nil && !p.sealed {
		// Physical completion alone exposes this obligation to ordered
		// causal retirement; a late return after seal releases nothing.
		c.Complete(tok, s.limit-s.used)
	}
	s.physicalErr = errors.Join(s.physicalErr, out.PhysicalFailure())
	err := out.Err()
	if err == nil && !p.sealed {
		s.signalLimits(peer)
		peer.signalLimits(s)
	}
	if err != nil {
		p.sealLocked(err)
	}
	p.owner.mu.Unlock()
	if err != nil {
		return err
	}
	return s.checkLimited()
}

// The pumps and feedback writers have joined. Only this terminal debit
// may still convert the protected partition on the sealed pair.
func (s *joinSide) closeLimited(status byte) error {
	if err := s.current(); err != nil {
		return err
	}
	p := s.pair
	const size = ardp.HeaderSize + 1
	p.owner.mu.Lock()
	if err := s.currentCaller(); err != nil {
		p.owner.mu.Unlock()
		return err
	}
	_, err := s.transfer.cover.Control(ardp.KindClose, size, true)
	if err == nil {
		s.used += size
	}
	p.owner.mu.Unlock()
	if err != nil {
		return err
	}
	out := framing.WriteFrame(s.conn, ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{status}})
	if out.Unstarted() {
		s.used -= size
		s.transfer.cover.Protected += size
	}
	s.physicalErr = errors.Join(s.physicalErr, out.PhysicalFailure())
	return out.Err()
}
