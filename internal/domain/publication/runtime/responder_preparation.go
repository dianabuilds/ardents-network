package runtime

import (
	"context"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
)

// Private nonce acceptance precedes any actual physical opening. Replacement
// opens its exact generation later, only after Connection consumes its finite
// proposal; this delivery cannot independently replenish recovery attempts.
func (opening *IntroductionOpening) prepareResponder(ctx context.Context) error {
	if opening == nil || opening.publisher == nil {
		return errors.New("publisher Responder opening absent")
	}
	p := opening.publisher
	if _, err := opening.Binding(ctx); err != nil {
		return err
	}
	if err := p.responderScope.Check(); err != nil {
		return err
	}
	if err := p.responderScope.Commit(func(checkOriginal func() error) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		if !p.acceptingPair(opening.pair, time.Now()) {
			return errors.New("publisher recipient retired before nonce commit")
		}
		select {
		case <-opening.pair.registration.Done():
			return errors.New("publisher original Registration retired before nonce commit")
		default:
		}
		if err := errors.Join(p.ctx.Err(), opening.pair.ctx.Err(), p.lifetime.Context().Err(), checkOriginal(), opening.binding.Check(ctx, p.config.Operation)); err != nil {
			return err
		}
		return opening.reservation.commit(time.Now())
	}); err != nil {
		return err
	}
	if opening.stream != nil {
		return ctx.Err()
	}
	if p.config.PrepareJoin != nil {
		source, err := p.sourceScope.CurrentHandle(ctx)
		if err != nil {
			return err
		}
		defer source.Close()
		preparing, cancel := context.WithCancel(ctx)
		defer cancel()
		var funded chan error
		opening.responder, err = p.responderScope.Acquire(preparing, ctx, func(request context.Context, demand prefix.ParentRefill) error {
			if demand.Entry || demand.Interior {
				return p.config.PrepareJoin(request, source, opening.rendezvous, demand)
			}
			funded = make(chan error, 1)
			go func() {
				err := p.config.PrepareJoin(request, source, opening.rendezvous, demand)
				if err != nil {
					cancel()
				}
				funded <- err
			}()
			return nil
		})
		if err != nil {
			cancel()
		}
		if funded != nil {
			// A canceled original preparation joins before Source release.
			err = errors.Join(err, <-funded)
		}
		return errors.Join(err, ctx.Err())
	}
	var err error
	opening.responder, err = p.responderScope.Acquire(ctx, ctx, nil)
	if err != nil {
		return err
	}
	// The sole caller immediately runs initialDelivery.retain. That owner
	// performs the complete post-acquisition Binding and Rendezvous observations
	// before its local commit and before any successful delivery output. No
	// accepting state escapes this private preparation, so do not duplicate
	// those same observations here with no intervening owned effect.
	return ctx.Err()
}
