package runtime

import (
	"context"
	"errors"
)

// Withdraw synchronously closes acquisition, interrupts a pending flight,
// sends owning WITHDRAW on retained current/predecessor registrations, then
// joins the original cleanup. A canceled caller never releases cleanup early.
func (p *Publisher) Withdraw(ctx context.Context) error {
	if p == nil {
		return nil
	}
	if p.self != p || ctx == nil {
		return errors.New("publisher withdrawal caller absent")
	}
	p.mu.Lock()
	p.withdrawLocked(ctx)
	p.mu.Unlock()
	<-p.watcherDone
	return p.closeErr
}

// stopLocked seals acquisition and interrupts local work. An owning withdrawal
// that sealed acquisition first retains the watcher until its requests join.
func (p *Publisher) stopLocked() {
	if p.closed {
		return
	}
	p.closed = true
	p.interruptLocked()
	close(p.retirement)
}

// withdrawLocked retains the original caller for the watcher's WITHDRAW work.
// Pending setup stops immediately. External authority still bounds both contexts.
func (p *Publisher) withdrawLocked(caller context.Context) {
	if p.closed {
		return
	}
	p.closed = true
	p.withdrawCaller = caller
	if pending := p.pending; pending != nil {
		if pending.registration != nil {
			pending.registration.Stop()
		}
		pending.cancel()
	}
	close(p.retirement)
}

// Only the original watcher sends requests and drains. A predecessor already
// claimed by the scheduler stays with it through join. No ACK can switch pairs
// and no new scheduler retirement can start after the admission seal.
func (p *Publisher) finishWithdrawal() {
	p.mu.Lock()
	caller := p.withdrawCaller
	p.withdrawCaller = nil
	current, prior := p.current, p.predecessor
	if prior != nil && prior.retired {
		prior = nil
	}
	p.mu.Unlock()
	if caller == nil {
		return
	}
	var result error
	for _, pair := range []*registrationPair{current, prior} {
		if pair != nil {
			result = errors.Join(result, pair.registration.Withdraw(caller))
		}
	}
	p.mu.Lock()
	p.failure = errors.Join(p.failure, result)
	p.interruptLocked()
	p.mu.Unlock()
}
