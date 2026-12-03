package channel

import (
	"encoding/binary"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func (l *Lane) readCreditDueLocked() bool {
	return !l.closed && !l.handshake && !l.creditSealed && !l.s.stopped &&
		!l.s.finishingRole && l.s.ctx.Err() == nil && (l.forwardingCreditDue || l.pendingCredit >= Window/2)
}

// A lane elects one writer for a burst of consumption. It owns no payload
// buffer and holds only the pending count and one bounded grant. Register it
// with both owners before handing the consumed bytes back to the reader.
func (l *Lane) kickReadCreditLocked(trafficReady func() bool) {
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
	go l.returnReadCredit(trafficReady)
}

func (l *Lane) returnReadCredit(trafficReady func() bool) {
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
		if trafficReady != nil && !l.forwardingCreditDue {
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
		err := s.write(l, frame, false)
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
