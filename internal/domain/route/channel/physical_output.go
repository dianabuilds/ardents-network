package channel

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// One exact selected frame owns its deadline across lower I/O and interruption.
// Session.mu guards its desired fields; deadlineMu serializes physical effects.
type outputDeadline struct {
	lane    *Lane
	end     time.Time
	cutoff  time.Time
	control bool
}

// Caller holds Session.mu. Active output remains retained by the writer turn;
// Close joins writers before waiting for these original deadline users.
func (l *Lane) retainOutputDeadlineLocked() *outputDeadline {
	deadline := l.s.activeDeadline
	l.s.deadlines.Add(1)
	l.deadlines.Add(1)
	return deadline
}

func (s *Session) applyOutputDeadline(deadline *outputDeadline) (performed bool, result error) {
	if deadline == nil {
		return false, nil
	}
	defer s.deadlines.Done()
	defer deadline.lane.deadlines.Done()
	s.deadlineMu.Lock()
	defer s.deadlineMu.Unlock()
	for {
		s.mu.Lock()
		if s.stopped || s.ctx.Err() != nil || s.activeDeadline != deadline {
			s.mu.Unlock()
			return performed, result
		}
		end, control := deadline.end, deadline.control
		s.mu.Unlock()
		err := boundPhysicalControl(s.conn, end, control)
		performed = true
		s.mu.Lock()
		deadline.lane.retainDeadlineFailureLocked(err)
		changed := s.activeDeadline == deadline && (deadline.end != end || deadline.control != control)
		s.mu.Unlock()
		if err != nil || !changed {
			return performed, err
		}
		// A winning interruption can change the bound during physical I/O.
		// Apply it before relinquishing this exact frame's deadline turn.
	}
}

// FrameOutput separates an operation failure from its owned physical
// failure. Its private provenance cannot be fabricated by relay composition.
type FrameOutput struct {
	failure, physical error
	unstarted         bool
}

// Unstarted is positive evidence for the entire failed frame. Neither a
// bare closed error nor retirement after a prefix proves this.
func (o FrameOutput) Unstarted() bool { return o.unstarted }

func (o FrameOutput) Err() error             { return o.failure }
func (o FrameOutput) PhysicalFailure() error { return o.physical }

// SetFrameDeadline changes the original framing connection's deadline and
// retains its work result separately from an owned physical failure. A nested
// lane retains any actual lower failure itself; its local refusal cannot mint
// another physical effect at this borrowing boundary. writeOnly selects the
// net.Conn write deadline instead of changing both directions.
func SetFrameDeadline(conn net.Conn, end time.Time, writeOnly bool) FrameOutput {
	var err error
	if writeOnly {
		err = conn.SetWriteDeadline(end)
	} else {
		err = conn.SetDeadline(end)
	}
	return frameDeadlineResult(conn, err)
}

// BoundControlOutput carries an earlier cleanup bound through the exact lower
// framing lane of an already selected control. An ordinary payload deadline
// cannot interrupt that control, but its owning retirement must still bound
// the real physical writer. A retired lower owner needs no new deadline effect.
func BoundControlOutput(conn net.Conn, end time.Time) FrameOutput {
	return frameDeadlineResult(conn, boundPhysicalControl(conn, end, true))
}

func frameDeadlineResult(conn net.Conn, err error) FrameOutput {
	result := FrameOutput{failure: err}
	if err != nil && lowerFramingLane(conn) == nil {
		result.physical = err
	}
	return result
}

// WriteRelayedJoinFrame emits the exact canonical frame retained by the JOIN
// relay. The relay has checked the frame and owns its buffer through output.
// The lower transport retains the same physical failure provenance as for a
// locally generated frame.
func WriteRelayedJoinFrame(conn net.Conn, raw []byte) FrameOutput {
	if len(raw) < ardp.HeaderSize {
		return FrameOutput{failure: errors.New("route JOIN relay frame unavailable")}
	}
	return writeExternalFrameBytes(conn, raw[6], raw)
}

// WriteFrame writes one frame owned by the caller, retaining lower failures.
func WriteFrame(conn net.Conn, frame ardp.Frame) FrameOutput {
	raw, err := ardp.EncodeFrame(frame)
	if err != nil {
		return FrameOutput{failure: err}
	}
	return writeExternalFrameBytes(conn, frame.Kind, raw)
}

func writeExternalFrameBytes(conn net.Conn, kind uint8, raw []byte) FrameOutput {
	out := writePhysicalOutput(conn, kind, raw, nil, kind == ardp.KindCredit)
	result := FrameOutput{failure: out.err, unstarted: out.err != nil && !out.physical}
	if out.failure != nil {
		result.physical = out.failure
		if !out.nested {
			result.physical = &physicalWriteFailure{kind: kind, cause: out.failure}
		}
	}
	return result
}

// WriteJoinRequest emits the one holder setup request on its unpublished TLS
// lane. Before physical admission cancellation denies output. After admission
// the exact selected frame joins within its original cleanup bound so local
// cancellation cannot abort a shared TLS record and retire live siblings.
func WriteJoinRequest(conn net.Conn, request ardp.JoinRequest) error {
	lane := lowerFramingLane(conn)
	if lane == nil {
		return errors.New("route JOIN request requires its original framing lane")
	}
	body, err := ardp.EncodeJoinRequest(request)
	if err != nil {
		return err
	}
	defer clear(body)
	raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindOperation, Lane: 1, Body: body})
	if err != nil {
		return err
	}
	defer clear(raw)
	lane.s.mu.Lock()
	lane.joinRequestOutput = true
	lane.s.mu.Unlock()
	defer func() {
		lane.s.mu.Lock()
		lane.joinRequestOutput = false
		lane.s.mu.Unlock()
	}()
	return writePhysicalOutput(conn, ardp.KindOperation, raw, nil, false).err
}

// physicalOutput belongs to one complete encoded write, including a deadline
// refusal before Write. Nested framing alone knows whether it emitted bytes;
// its private witnesses never leave this physical mechanism.
type physicalOutput struct {
	err, failure                error
	attempted, physical, nested bool
}

func boundPhysicalControl(conn net.Conn, end time.Time, control bool) error {
	if control {
		if lower := lowerFramingLane(conn); lower != nil {
			return lower.boundControlOutput(end)
		}
	}
	return conn.SetWriteDeadline(end)
}

// writePhysicalOutput is shared by the session writer and the dedicated JOIN
// relay. The caller owns serialization, accounting, deadlines and subsequent
// join. The active writer remains retained until whole-write provenance is known.
func writePhysicalOutput(conn net.Conn, kind uint8, raw []byte, initial error, control bool) physicalOutput {
	lower := lowerFramingLane(conn)
	if control && lower != nil {
		// TLS carries this already selected CREDIT as lower BYTES. Preserve
		// its original bounded retirement through each framing layer without
		// inspecting ciphertext or granting another frame/credit effect. The
		// sole owning writer holds this borrow only through its whole output.
		lower.s.mu.Lock()
		lower.controlOutput++
		lower.s.mu.Unlock()
		defer func() {
			lower.s.mu.Lock()
			lower.controlOutput--
			lower.s.mu.Unlock()
		}()
	}
	before := lower.retirementWitness()
	out := physicalOutput{err: initial, nested: lower != nil}
	emitted := false
	if out.err == nil {
		for len(raw) > 0 {
			out.attempted = true
			n, err := conn.Write(raw)
			emitted = emitted || n > 0
			if err != nil {
				out.err = err
				break
			}
			if n <= 0 || n > len(raw) {
				out.err = io.ErrShortWrite
				break
			}
			raw = raw[n:]
		}
	}
	after := lower.retirementWitness()
	out.physical = out.attempted && ((lower == nil && (emitted || !transport.IsUnstartedWrite(out.err))) || (lower != nil && after.payload != before.payload))
	if out.err != nil {
		if lower == nil && out.physical {
			out.failure = out.err
		} else if lower != nil {
			// Successful lower bytes followed by lane retirement leave this
			// upper frame incomplete, but cannot invent a native cleanup
			// failure. Retain the lower owner's actual physical failure,
			// independently of its successful output count and work refusal.
			out.failure = after.failure
		}
	}
	if out.err == io.EOF && lower != nil && cleanUnemittedRetirement(kind, before, after) {
		out.err = nil
	}
	return out
}

// write distinguishes queued work from a started physical frame. Expired
// queued work consumes neither physical output nor credit. A failed started
// frame invalidates the shared framing boundary even when Write returns zero.
func (s *Session) write(l *Lane, f ardp.Frame, terminal bool) error {
	return s.writeFrame(l, f, terminal, nil, false, nil)
}

func (s *Session) writeFrame(l *Lane, f ardp.Frame, terminal bool, raw []byte, funded bool, funding ReadFunding) error {
	valid := ardp.ValidFrame
	joined := s.joinReceiveLane == l
	if joined {
		valid = ardp.ValidJoinFrame
	}
	if raw != nil {
		if err := ardp.EncodeBytesInPlace(raw, f.Lane, joined); err != nil {
			return err
		}
	} else if !valid(f) {
		return errors.New("closed lane frame is invalid")
	}
	s.mu.Lock()
	turn, release, err := s.reserveOutputLocked(l, f, terminal)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	defer release()
	return s.writeReserved(turn, f, terminal, raw, funded, funding)
}

func (s *Session) writeReserved(turn *frameTurn, f ardp.Frame, terminal bool, raw []byte, funded bool, funding ReadFunding) error {
	l := turn.lane
	data := f.Kind == ardp.KindBytes
	joined := s.joinReceiveLane == l
	encodeOnWrite := raw == nil && joined && data
	var err error
	if raw == nil && !encodeOnWrite {
		encode := ardp.EncodeFrame
		if joined {
			encode = ardp.EncodeJoinFrame
		}
		raw, err = encode(f)
		if err != nil {
			return err
		}
	}
	size := len(raw)
	if encodeOnWrite {
		size = ardp.HeaderSize + len(f.Body)
	}
	var lowerPaid *paidFrameBudget
	if funded {
		lowerPaid, err = s.paidOutputPath.frame(s.conn, size)
		if err != nil {
			return err
		}
	}
retry:
	if err := s.admitOutput(turn, f, terminal); err != nil {
		return err
	}
	s.mu.Lock()
	if err := s.checkOutputLocked(l, f, terminal); err != nil {
		s.mu.Unlock()
		return err
	}
	end := l.frameDeadline(f, terminal)
	if f.Kind == ardp.KindAdmit && f.Lane == 0 && l.caller != nil {
		// Currentness observation can finish after the original operation is
		// canceled, before its cancellation callback closes the control lane.
		// Refuse synchronously before capacity, debit or physical output.
		if err := l.caller.Err(); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	cost := uint64(size)
	charge := s.sessionChargeLocked(l, f.Kind, cost)
	available := s.availableLocked()
	var paid *paidFrameBudget
	if data {
		paid = l.paidOutput
	}
	if paid != nil {
		available = paid.left
		lowerPaid = paid.next
	}
	nested := s.joins.ownsOutput(l, f.Kind)
	if l != nil && l.siblingOutput != 0 {
		// An ordinary sibling terminal's enclosing Entry record is charged as
		// ordinary traffic, never converted into the JOIN reservation.
		nested = false
	}
	if nested && paid == nil {
		// Only a protected CREDIT (including its enclosing record)
		// can use this path. Convert its exact hold below.
		available = charge
	}
	var reserve uint64
	if funded {
		// An empty read can start another attempt while the writer is
		// preparing or queued. Do not enter the acquisition under s.mu.
		if data && l.joinFunding != nil && (funding == nil || funding.Done() != l.joinFunding) {
			s.mu.Unlock()
			return errFundingChanged
		}
		pending, err := fundingState(funding, false)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		reserve = paidControlReserve
		if f.Kind == ardp.KindCredit {
			// A CREDIT can reopen the entire negotiated receive window.
			// Check room for returning traffic without spending it early.
			reserve += uint64(l.receiveWindow)
		}
		if charge+reserve > available {
			blocked := s.paidFrameBlockedLocked()
			s.mu.Unlock()
			return blocked
		}
		if data && pending != nil && s.joinReceiveLane == l {
			// CREDIT counts payload. The peer may send one BYTES header
			// per byte before ACCEPT. Do not claim this on the parents.
			grant := l.grantedInputLocked()
			if charge+reserve+uint64(grant)*(1+ardp.HeaderSize) > available {
				blocked := s.paidFrameBlockedLocked()
				blocked.grant = grant
				s.mu.Unlock()
				return blocked
			}
		}
	}
	if charge > available {
		s.mu.Unlock()
		return errors.New("route byte allowance exhausted")
	}
	if f.Kind == ardp.KindAdmit && f.Lane == 0 && cost == available {
		s.mu.Unlock()
		return errors.New("route refill requires positive original reserve")
	}
	payload := uint32(len(f.Body))
	handshake := data && l.handshake
	if data {
		if handshake && payload > 4096-l.handshakeOutput-l.handshakeBytes {
			s.mu.Unlock()
			return errors.New("route pending TLS output allowance exhausted")
		}
		if payload > l.credit {
			s.mu.Unlock()
			return errors.New("route credit changed")
		}
	}
	childCharge := l.trafficLimit != 0 && !(terminal && f.Kind == ardp.KindClose)
	if childCharge && cost > l.trafficLimit-l.trafficUsed {
		cause := errors.New("route child byte allowance exhausted")
		l.stopLocked(cause)
		s.mu.Unlock()
		return &frameCapacityRefusal{cause: cause}
	}
	if funded && lowerPaid != nil {
		if f.Kind == ardp.KindCredit {
			// The shared forwarding path may also have a full window
			// in flight. Its control traffic must still make progress.
			reserve += uint64(ardp.ForwardingWindow)
		}
		if err := lowerPaid.hold(reserve); err != nil {
			s.mu.Unlock()
			return err
		}
		defer lowerPaid.release()
	}
	// Linearize voluntary shutdown with selection before charging the ADMIT.
	// An original cancellation or deadline still interrupts its actual output.
	if f.Kind == ardp.KindAdmit && l.refill != nil && l.refill.traffic != nil {
		if err := l.refill.traffic.selectExchange(l.refill); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	var until time.Time
	var refusal error
	if s.chargeOutput != nil {
		until, refusal = s.chargeOutput(cost)
	}
	if refusal == nil && l.chargeOutput != nil {
		until, refusal = l.chargeOutput(cost, terminal && f.Kind == ardp.KindClose)
	}
	if refusal != nil {
		// Only an uncharged Bootstrap payload can yield. No earlier debit,
		// paid path hold, control output or selected terminal can be replayed.
		if !until.IsZero() && data && !terminal && !funded &&
			(s.chargeOutput == nil) != (l.chargeOutput == nil) && until.Before(end) {
			if err := s.yieldBootstrapLocked(turn, f, until); err != nil {
				return err
			}
			goto retry
		}
		l.stopLocked(refusal)
		s.mu.Unlock()
		return &frameCapacityRefusal{cause: refusal}
	}
	if data && l != nil {
		if err := l.operationAdmitLocked(false, len(f.Body)); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	if nested {
		if err := s.joins.currentSetup(l, f.Kind); err != nil {
			s.mu.Unlock()
			return err
		}
		var credit uint64
		if f.Kind == ardp.KindCredit && len(f.Body) == 4 {
			credit = uint64(binary.BigEndian.Uint32(f.Body))
		}
		if _, err := s.joins.convertNested(l, f.Lane, f.Kind, charge, false, credit); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	if childCharge {
		l.trafficUsed += cost
	}
	if handshake {
		l.handshakeOutput += payload
	}
	carrierSetup := s.nodeCarrier && !l.roleAccounted
	if data || nested {
		// Keep the charge unavailable to inbound traffic and refill while
		// the deadline is installed. It is not yet part of a usage witness.
		if paid != nil {
			paid.left -= charge
			s.paidOutputHeld -= charge
		}
		s.selectedOutputCharge = charge
	} else {
		s.debitLocked(l, charge)
	}
	if f.Kind == ardp.KindAdmit && f.Lane == 0 && l.refill != nil {
		l.refill.charged = true
	}
	s.active = l
	s.activeKind = f.Kind
	// An already selected directional EOF is a terminal, not payload. Like
	// selected CREDIT it must join its actual writer under bounded cleanup;
	// expiring it inside TLS can poison a healthy multiplexed parent.
	joinRequest := data && l.joinRequestOutput
	creditGrant := f.Kind == ardp.KindCredit || f.Kind == ardp.KindForwardingCredit
	control := s.joins.setupLane(l) || creditGrant || f.Kind == ardp.KindEOF || l.controlOutput != 0 || joinRequest || s.joins.parentControlOutput(l, f) || nested && f.Kind == ardp.KindClose
	s.activeControl = control
	s.activeEnd = end
	s.activeDeadline = &outputDeadline{lane: l, end: end, cutoff: end}
	deadline := l.retainOutputDeadlineLocked()
	s.mu.Unlock()
	performed, err := s.applyOutputDeadline(deadline)
	output := physicalOutput{err: err}
	refused, expiredBytes := false, false
	s.mu.Lock()
	if performed && err == nil {
		// The deadline effect can block outside state while this exact lane
		// seals. Refuse before entering TLS/Carrier Write: even an unemitted
		// TLS failure can make that shared writer permanently unusable.
		// Already selected control retains only its original cleanup bound.
		setupErr := s.joins.currentSetup(l, f.Kind)
		requestCanceled := joinRequest && l.caller != nil && l.caller.Err() != nil
		if s.activeDeadline != deadline || s.stopped || s.finishingRole || s.ctx.Err() != nil || requestCanceled || setupErr != nil ||
			(terminal && l.peerClosed) || (!terminal && l.closed && (!control || f.Kind == ardp.KindEOF || joinRequest)) {
			output.err = &frameRetirement{lane: l, kind: f.Kind}
			refused = true
		} else if !time.Now().Before(deadline.end) {
			output.err = &frameExpiry{end: deadline.end}
			refused = true
			expiredBytes = data && !l.closed
		} else if f.Kind == ardp.KindOpen {
			// Cleanup may emit CLOSE only once this original OPEN is
			// admitted to Write, never merely because its deadline started.
			l.openEmitted = true
		} else if creditGrant {
			credit := binary.BigEndian.Uint32(f.Body)
			if f.Kind == ardp.KindForwardingCredit {
				credit -= Window
			}
			if credit > l.queuedCredit {
				output.err = errors.New("route unearned receive credit")
				refused = true
			} else {
				// The peer may use the grant before Write returns. Admit it at
				// physical output, never while consumption or queued output waits.
				l.queuedCredit -= credit
			}
		}
	} else if !performed && err == nil {
		output.err = &frameRetirement{lane: l, kind: f.Kind}
		refused = true
	}
	if data || nested {
		unstarted := nested && (refused || err != nil || !performed)
		if unstarted && paid == nil {
			s.joins.undoNestedControl(l, f.Kind, charge)
		}
		if expiredBytes || unstarted {
			// Only this local refusal proves that the live lane's frame
			// never entered Write. Return its internal reservations alone.
			if childCharge {
				l.trafficUsed -= cost
			}
			if handshake {
				l.handshakeOutput -= payload
			}
			if paid != nil {
				paid.left += charge
				s.paidOutputHeld += charge
			}
		} else {
			// A CREDIT received while installing the deadline can only use
			// the space left by earlier writes. This frame now uses its own
			// credit before the peer can receive it and return more.
			if data {
				l.credit -= payload
				l.sendCreditMetric.Decrease(uint64(payload))
			}
			// Admission may already have discharged the lane's setup costs.
			if !carrierSetup || !l.roleAccounted {
				s.debitLocked(l, charge)
			}
		}
		s.selectedOutputCharge = 0
		if charge != 0 {
			s.signalPaidOutputLocked()
		}
	}
	s.mu.Unlock()
	if performed && !refused {
		if encodeOnWrite && err == nil {
			raw = s.queues.takeJoinOutput(s, size)
			if raw == nil {
				raw = make([]byte, size)
			}
			// The negotiated BYTES frame passed this shape check before queueing.
			err = ardp.EncodeBytesInPlace(raw, f.Lane, true)
			copy(raw[ardp.HeaderSize:], f.Body)
		}
		if lowerPaid != nil {
			lowerPaid.lane.s.mu.Lock()
			lowerPaid.lane.paidOutput = lowerPaid
			lowerPaid.lane.s.mu.Unlock()
		}
		var siblingLower *Lane
		if lower := lowerFramingLane(s.conn); lower != nil && s.joins.siblingOutput(l, f.Kind) {
			siblingLower = lower
			siblingLower.s.mu.Lock()
			siblingLower.siblingOutput++
			siblingLower.s.mu.Unlock()
		}
		output = writePhysicalOutput(s.conn, f.Kind, raw, err, control)
		if siblingLower != nil {
			siblingLower.s.mu.Lock()
			siblingLower.siblingOutput--
			siblingLower.s.mu.Unlock()
		}
		if encodeOnWrite {
			clear(raw)
		}
		if lowerPaid != nil {
			lowerPaid.lane.s.mu.Lock()
			lowerPaid.lane.paidOutput = nil
			lowerPaid.lane.s.mu.Unlock()
		}
	}
	err = output.err
	s.mu.Lock()
	if encodeOnWrite && err == nil {
		s.completedJoinOutput = raw
	}
	// The selected writer stays active until native provenance and failure are
	// published together. An adapter refusal cannot mint a lower-lane attempt;
	// nested TLS still retains every preceding physical record from this write.
	if output.physical {
		l.physicalAttempts++
		if !creditGrant {
			l.payloadAttempts++
		}
	}
	if err != nil {
		if output.failure != nil {
			l.physicalWriteFailed = true
			physical := output.failure
			if !output.nested {
				physical = &physicalWriteFailure{owner: s.physicalOwner(), kind: f.Kind, cause: physical}
				err = physical
			} else {
				err = errors.Join(err, physical)
			}
			l.physicalErr = errors.Join(l.physicalErr, physical)
			s.writeErr = errors.Join(s.writeErr, physical)
		}
	}
	s.joins.finishSetupOutput(l, err == nil)
	s.active = nil
	s.activeDeadline = nil
	s.activeControl = false
	s.mu.Unlock()
	if err != nil && !refused {
		// A lower refusal/local closure with no new lower output remains this
		// channel's failed terminal result, not a fabricated physical failure
		// of its receiving owner. Actual lower failures stay with that owner.
		s.Retire(err)
	}
	return err
}
