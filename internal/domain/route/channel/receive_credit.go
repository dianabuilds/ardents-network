package channel

import (
	"encoding/binary"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func (l *Lane) readCreditDueLocked() bool {
	if l.closed || l.handshake || l.creditSealed || l.s.stopped ||
		l.s.finishingRole || l.s.ctx.Err() != nil {
		return false
	}
	if l.forwardingCreditDue {
		return true
	}
	// A protected nested JOIN retains its original credit cadence and
	// causal settlement while borrowing the same receive reservation.
	if l.s.forwardingLane != l || l.s.joins.nestedLane(l) {
		return l.pendingCredit >= Window/2
	}
	// An open direction gets a partial grant if a maximum BYTES body
	// can no longer fit. Draining after EOF does not need that escape.
	return l.pendingCredit >= Window || l.pendingCredit != 0 && !l.eof && l.grantedInputLocked() < ardp.MaximumBodySize
}

// A lane elects one writer for a burst of consumption. It owns no payload
// buffer and holds only the pending count and one bounded grant. Register it
// with both owners before handing the consumed bytes back to the reader.
func (l *Lane) kickReadCreditLocked(trafficReady func() bool, fund func() (ReadFunding, error)) {
	if !l.readCreditDueLocked() {
		return
	}
	if l.creditDone != nil {
		l.creditKick = true
		return
	}
	l.creditDone = make(chan struct{})
	l.s.writes.Add(1)
	l.writes.Add(1)
	go l.returnReadCredit(trafficReady, fund)
}

func (l *Lane) returnReadCredit(trafficReady func() bool, fund func() (ReadFunding, error)) {
	s := l.s
	defer s.writes.Done()
	defer l.writes.Done()
	s.mu.Lock()
	defer func() {
		close(l.creditDone)
		l.creditDone = nil
		s.mu.Unlock()
	}()
	for l.readCreditDueLocked() {
		l.creditKick = false
		if trafficReady != nil && fund == nil && !l.forwardingCreditDue {
			s.mu.Unlock()
			// This may observe multiple original framing accounts. The
			// empty read or the paid writer still owns preparing funding.
			ready := trafficReady()
			s.mu.Lock()
			if !l.readCreditDueLocked() {
				return
			}
			if !ready {
				if l.creditKick {
					continue
				}
				l.creditDeferred = true
				l.signalLocked()
				return
			}
			l.creditDeferred = false
		}
		var frame ardp.Frame
		if l.forwardingCreditDue {
			l.forwardingCreditDue = false
			frame = ardp.ForwardingCredit(l.id)
		} else {
			credit := min(l.pendingCredit, Window)
			l.pendingCredit -= credit
			l.queuedCredit += credit
			frame = ardp.Frame{
				Kind: ardp.KindCredit, Lane: l.id, Body: binary.BigEndian.AppendUint32(nil, credit),
			}
		}
		s.mu.Unlock()
		var err error
		if fund != nil && frame.Kind == ardp.KindCredit {
			err = l.writeFundedCredit(frame, fund)
		} else {
			err = s.write(l, frame, false)
		}
		s.mu.Lock()
		if err != nil {
			// A seal can discard an unemitted grant. Peer and parent
			// retirement already retain their original result. Every other
			// refusal or write failure remains observable after the read.
			if _, retired := err.(*frameRetirement); !retired {
				l.creditErr = err
				l.stopLocked(err)
			}
			return
		}
	}
}

// A blocked grant owns its earned count but no writer turn. Each retry
// reobserves currentness and claims the exact remaining nested wire budget.
func (l *Lane) writeFundedCredit(frame ardp.Frame, fund func() (ReadFunding, error)) error {
	var waiter *laneWaiter
	var timer laneTimer
	var funding ReadFunding
	defer func() {
		timer.stop()
		if waiter != nil {
			l.s.mu.Lock()
			l.forgetLocked(waiter)
			l.s.mu.Unlock()
		}
	}()
	for {
		err := l.s.writeFrame(l, frame, false, nil, true, funding)
		blocked, ok := err.(*paidFrameBlocked)
		if !ok {
			return err
		}
		funding, err = fund()
		if err == ErrTrafficRefillSealed {
			return &frameRetirement{lane: l, kind: frame.Kind}
		}
		if err != nil {
			return err
		}
		done, err := fundingState(funding, !blocked.held)
		if err != nil {
			return err
		}
		if done == nil && !blocked.held {
			select {
			case <-blocked.changed:
				continue
			default:
				return errors.New("route byte allowance exhausted")
			}
		}
		l.s.mu.Lock()
		if l.closed || l.creditSealed || l.s.stopped || l.s.finishingRole || l.s.ctx.Err() != nil {
			l.s.mu.Unlock()
			return &frameRetirement{lane: l, kind: frame.Kind}
		}
		if waiter == nil {
			waiter = l.notifyLocked()
		}
		end := l.end
		l.s.mu.Unlock()
		if err := waitLaneProgress(waiter.ch, done, blocked.changed, end, &timer); err != nil {
			return err
		}
	}
}
