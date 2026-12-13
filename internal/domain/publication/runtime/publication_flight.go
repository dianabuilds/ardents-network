package runtime

import (
	"context"
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/connection"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/introduction"
)

var errFlight = errors.New("publisher flight unavailable")
var errPredecessor = errors.New("publisher predecessor still retained")

func (p *Publisher) publish(ctx context.Context, replace bool) (string, error) {
	if p == nil || ctx == nil {
		return "", errors.New("publisher absent")
	}
	if err := p.check(ctx); err != nil {
		return "", err
	}
	p.mu.Lock()
	if p.closed || p.flight {
		p.mu.Unlock()
		return "", errFlight
	}
	if p.current != nil && !replace && p.pending == nil {
		p.mu.Unlock()
		return p.Link(ctx)
	}
	if replace && p.current == nil {
		p.mu.Unlock()
		return "", errors.New("publisher current pair absent")
	}
	if p.predecessor != nil {
		p.mu.Unlock()
		return "", errPredecessor
	}
	pair := p.pending
	if pair != nil && pair.retired {
		p.mu.Unlock()
		return "", errors.New("publisher pending registration retired")
	}
	if pair == nil {
		if p.revision == ^uint64(0) {
			p.mu.Unlock()
			return "", errors.New("publisher revision exhausted")
		}
		p.revision++
		child, cancel := context.WithCancel(p.ctx)
		pair = &registrationPair{ctx: child, cancel: cancel, callerCallback: make(chan struct{})}
		pair.stopCaller = context.AfterFunc(ctx, func() { defer close(pair.callerCallback); cancel() })
		p.pending = pair
	}
	p.flight = true
	p.flights.Add(1)
	revision, current := p.revision, p.current
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.flight = false
		p.mu.Unlock()
		p.flights.Done()
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}()
	if pair.registration == nil {
		if retiredBeforeReceipt, err := p.preparePair(pair, revision, current == nil); err != nil {
			err = p.refusePreparation(pair, current, retiredBeforeReceipt, err)
			if callerErr := ctx.Err(); retiredBeforeReceipt && callerErr != nil {
				err = errors.Join(err, callerErr)
			}
			return "", err
		}
	}
	if err := pair.check(p, ctx); err != nil {
		return "", err
	}
	end := time.Now().Add(30 * time.Second).UTC().Truncate(time.Second)
	if p.config.Deadline.Before(end) {
		end = p.config.Deadline
	}
	if pair.receipt.Facts().Expiry.Before(end) {
		end = pair.receipt.Facts().Expiry
	}
	exchange, cancel := context.WithCancel(pair.ctx)
	callerJoined := make(chan struct{})
	stopCaller := context.AfterFunc(ctx, func() { defer close(callerJoined); cancel() })
	defer func() {
		cancel()
		if !stopCaller() {
			<-callerJoined
		}
	}()
	if bound, ok := ctx.Deadline(); ok && bound.Before(end) {
		end = bound.UTC().Truncate(time.Second)
	}
	source, err := p.sourceScope.Acquire(exchange)
	if err != nil {
		return "", err
	}
	defer source.Close()
	if err := source.PublishDescriptor(exchange, end, pair.descriptor, p.config.Exclusions); err != nil {
		return "", err
	}
	// A successful setup returns a retained Publication, not a child of the
	// Administration request. Join setup cancellation before the final fresh
	// checks and commit; caller loss that already won still refuses below.
	pair.joinCaller()
	// Prefix success is the actual synced Store ACK after physical exchange
	// join. Reobserve all original local/registration/Descriptor facts before
	// the accepting transition; no network call holds the lifecycle mutex.
	if err := pair.check(p, ctx); err != nil {
		return "", err
	}
	var live []*connection.Stream
	stopOnError := false
	err = source.Commit(func(checkSource func() error) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.closed || p.pending != pair {
			return errors.New("publisher late acknowledgement")
		}
		if err := errors.Join(checkSource(), p.checkLocal(ctx), pair.ctx.Err()); err != nil {
			return err
		}
		return pair.registration.CommitReceipt(pair.receipt, func() error {
			now := time.Now()
			if p.current != nil {
				prior := p.current
				cutoff := prior.cutoff
				if bound := now.Add(60 * time.Second); bound.Before(cutoff) {
					cutoff = bound
				}
				// Seal the private accepting boundary synchronously with the first
				// switch. Timer scheduling/physical join may be late; neither can
				// extend this recipient's authority or change its signed expiry.
				if err := prior.recipient.LimitAcceptance(cutoff); err != nil {
					stopOnError = true
					return err
				}
				prior.cutoff = cutoff
				p.predecessor = prior
			}
			live = p.switchPairLocked(pair, now, pair.receipt.Facts().Expiry)
			return nil
		})
	})
	if err != nil {
		if stopOnError {
			p.stopFlight()
		}
		return "", err
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
	if len(live) > 0 && p.config.Responder.PresentTransfer != nil {
		if err := pair.check(p, ctx); err != nil {
			return "", err
		}
		for _, stream := range live {
			// A stopped transfer cannot revoke a successfully registered pair.
			stream.OfferRegistration(pair.recipient)
		}
	}
	return p.Link(ctx)
}

// The Publisher mutex and the candidate receipt seal are held. Capture
// the exact pre-switch users here. Later admissions see this same pair in
// retainStream instead. No Connection calls run under either barrier.
func (p *Publisher) switchPairLocked(pair *registrationPair, now, expiry time.Time) []*connection.Stream {
	pair.firstACK, pair.cutoff = now, expiry
	p.current, p.pending = pair, nil
	live := make([]*connection.Stream, 0, len(p.connections))
	for _, s := range p.connections {
		live = append(live, s)
	}
	return live
}

// Only the first Receipt can establish that the candidate retired at this
// boundary. An observation failure may race with a later registration stop.
func (p *Publisher) preparePair(pair *registrationPair, revision uint64, initial bool) (retiredBeforeReceipt bool, err error) {
	end := p.config.registrationEnd(pair.ctx, p.credential.Delegation().NotAfter)
	registration, err := introduction.Register(pair.ctx, p.config.Introduction, introduction.RegistrationConfig{Duty: p.config.Duty, Revision: revision, Deadline: end})
	if err != nil {
		return false, err
	}
	// Retirement can interrupt a flight while REGISTER is completing. Publish
	// the returned physical owner under the same barrier used by Stop; a late
	// owner is sealed and remains ours to join, never an accepting replacement.
	p.mu.Lock()
	pair.registration = registration
	if p.closed {
		registration.Stop()
	}
	p.mu.Unlock()
	pair.receipt, err = registration.Receipt()
	if err != nil {
		return err == introduction.ErrRegistrationRetired, err
	}
	if initial {
		if _, err = p.config.Binding.Publication(pair.ctx, registration); err != nil {
			return false, err
		}
	}
	pair.recipient, err = p.config.Binding.NewRecipient(pair.ctx, registration)
	if err != nil {
		return false, err
	}
	pair.descriptor, err = pair.recipient.Descriptor(pair.ctx)
	if err == nil {
		p.mu.Lock()
		if !p.closed {
			p.flights.Add(1)
			go p.receiveIntroductions(pair)
		}
		p.mu.Unlock()
	}
	return false, err
}

func (p *Publisher) refusePreparation(pair, current *registrationPair, retiredBeforeReceipt bool, cause error) error {
	p.mu.Lock()
	if !retiredBeforeReceipt || p.pending != pair || p.current != current || !p.acceptingPair(current, time.Now()) || p.ctx.Err() != nil {
		p.stopFlightLocked()
		p.mu.Unlock()
		return cause
	}
	// Keep this spent revision in pending even after its physical join.
	pair.retired = true
	cutoff := current.cutoff
	p.mu.Unlock()

	_, err := p.closeRegistration(pair)
	if err == nil {
		// The acknowledged pair outlives the refresh caller and its candidate.
		err = current.check(p, p.ctx)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		err = p.ctx.Err()
	}
	if err == nil && (p.pending != pair || p.current != current || !p.acceptingPair(current, time.Now()) || current.cutoff != cutoff) {
		err = errors.New("publisher accepting pair changed during registration cleanup")
	}
	if err != nil {
		p.stopFlightLocked()
		return errors.Join(cause, err)
	}
	return cause
}

// registrationEnd bounds one REGISTER, including a replacement. A fresh
// interval cannot move the enclosing operation or the original Route.
func (config *Config) registrationEnd(ctx context.Context, credentialEnd time.Time) time.Time {
	end := time.Now().Add(600 * time.Second).UTC().Truncate(time.Second)
	for _, bound := range []time.Time{config.Deadline, credentialEnd, config.Duty.RecordValidUntil, config.Duty.Epoch.ValidUntil} {
		if bound.Before(end) {
			end = bound.UTC().Truncate(time.Second)
		}
	}
	if bound, ok := ctx.Deadline(); ok && bound.Before(end) {
		end = bound.UTC().Truncate(time.Second)
	}
	return end
}
