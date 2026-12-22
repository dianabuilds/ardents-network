package pairing

import "errors"

// One synchronous BYTES transfer per direction. Only the reader touches
// busy and failed. The writer borrows the sole frame until outputLimited
// has settled it. A return slot lets it publish failure during a blocked read.
type relayLoan struct {
	frames   chan []byte
	returned chan error
	busy     bool
	failed   error
}

func (s *joinSide) startRelayLoan(peer *joinSide) *relayLoan {
	l := &relayLoan{frames: make(chan []byte), returned: make(chan error, 1)}
	go func() {
		defer close(l.returned)
		for raw := range l.frames {
			err := peer.outputLimited(s, raw)
			if err != nil {
				// Wake finishRelay to interrupt the reader even when it is
				// blocked midway through the next header.
				s.pair.owner.mu.Lock()
				s.pair.sealLocked(err)
				s.pair.owner.mu.Unlock()
			}
			l.returned <- err
		}
	}()
	return l
}

func (l *relayLoan) send(raw []byte) {
	l.frames <- raw
	l.busy = true
}

func (l *relayLoan) drain() error {
	if l.busy {
		l.failed = <-l.returned
		l.busy = false
	}
	return l.failed
}

func (l *relayLoan) join(p *joinPair, result *joinPumpResult) {
	close(l.frames)
	if l.busy && result.err != nil {
		// A broken read can be the only event that interrupts a held write.
		// Seal before waiting. finishRelay owns physical interruption.
		p.owner.mu.Lock()
		p.sealLocked(result.err)
		p.owner.mu.Unlock()
	}
	if l.busy {
		if err := l.drain(); err != nil {
			*result = joinPumpResult{err: errors.Join(result.err, err), write: true}
		}
	}
	<-l.returned // worker exit, before clearing or releasing the frame
}
