package runtime

import (
	"context"
	"errors"
	"time"
)

// The scheduler uses real wall time and original REGISTER creation, never ACK
// time. No accelerated clock is part of product scheduling. It performs each
// automatic Refresh through the supplied operation.
func (p *Publisher) schedule(refresh func(context.Context) (string, error)) {
	defer close(p.schedulerDone)
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		current, prior, pending, flight := p.current, p.predecessor, p.pending, p.flight
		var next time.Time
		var currentDone, pendingDone <-chan struct{}
		if current != nil {
			currentDone = current.done()
		}
		if prior != nil {
			next = prior.cutoff
		} else if pending != nil && pending.retired {
			next = current.cutoff
		} else if !flight && pending != nil {
			next = pending.receipt.Facts().Expiry
			pendingDone = pending.done()
		} else if current != nil {
			next = current.receipt.Facts().Created.Add(300 * time.Second)
		}
		if flight && prior == nil {
			next = time.Time{}
		}
		p.mu.Unlock()
		var timer *time.Timer
		var tick <-chan time.Time
		if !next.IsZero() {
			timer = time.NewTimer(time.Until(next))
			tick = timer.C
		}
		select {
		case <-p.retirement:
			if timer != nil {
				timer.Stop()
			}
			return
		case <-p.wake:
			if timer != nil {
				timer.Stop()
			}
			continue
		case <-currentDone:
			if timer != nil {
				timer.Stop()
			}
			p.mu.Lock()
			if !p.closed && p.current == current {
				p.stopLocked()
			}
			p.mu.Unlock()
			continue
		case <-pendingDone:
			if timer != nil {
				timer.Stop()
			}
		case <-tick:
		}
		if prior != nil {
			p.retirePredecessor(prior)
			continue
		}
		if pending != nil {
			p.mu.Lock()
			if p.closed || p.current != current || p.pending != pending || p.flight {
				p.mu.Unlock()
				continue
			}
			if current == nil || pending.retired {
				// Initial publication failed, or the retained current pair expired.
				p.stopLocked()
				p.mu.Unlock()
				return
			}
			pending.retired = true
			p.mu.Unlock()
			// The spent revision stays pending to prevent another REGISTER.
			// Its original close and physical results remain with Publisher.drain.
			_, physical := p.closeRegistration(pending)
			if physical != nil {
				p.stop()
				return
			}
			if err := current.check(p, p.ctx); err != nil {
				p.mu.Lock()
				if !p.closed {
					p.failure = errors.Join(p.failure, err)
					p.stopLocked()
				}
				p.mu.Unlock()
				return
			}
			continue
		}
		if _, err := refresh(p.ctx); err != nil {
			if errors.Is(err, errFlight) || errors.Is(err, errPredecessor) {
				continue
			}
			// A failed exact refresh retains its pending proof and cleanup;
			// background wakeups never invent a fresh slot or widen retries.
			p.mu.Lock()
			// The Refresh may have stopped this Publisher itself before
			// returning. No explicit caller receives its result, so it stays
			// with the terminal outcome.
			if !p.closed || p.flightStopped {
				p.failure = errors.Join(p.failure, err)
			}
			stopped, retained := p.closed, p.pending != nil
			p.mu.Unlock()
			if stopped {
				return
			}
			if !retained {
				p.stop()
				return
			}
		}
	}
}

// Keep the predecessor slot occupied until its physical join. Withdrawal can
// claim both registrations first, or join this scheduler through schedulerDone.
func (p *Publisher) retirePredecessor(prior *registrationPair) {
	p.mu.Lock()
	if p.closed || p.predecessor != prior {
		p.mu.Unlock()
		return
	}
	prior.retired = true
	p.mu.Unlock()
	work, physical := p.closeRegistration(prior)
	p.mu.Lock()
	p.predecessor = nil
	p.failure = errors.Join(p.failure, work)
	p.cleanupErr = errors.Join(p.cleanupErr, physical)
	if work != nil || physical != nil {
		p.stopLocked()
	}
	p.mu.Unlock()
}
