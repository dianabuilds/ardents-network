package prefix

import (
	"context"
	"errors"
	"net"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

type prefixRefill struct{ cancel context.CancelFunc }

// Replenish requests fresh admission on the retained Entry and Interior parents.
// It preserves each original HELLO and does not create or retry a channel.
func (p *Prefix) Replenish(ctx context.Context) error {
	if p == nil || ctx == nil {
		return errors.New("route refill prefix absent")
	}
	return p.refillParents(ctx, 0)
}

// ParentRefill identifies the retained recipients that need fresh rights.
// It grants no authority to select a different leg or to present a token.
type ParentRefill struct {
	Entry, Interior bool
}

func (p *Prefix) parentsBelow(threshold uint64) ParentRefill {
	if threshold == 0 {
		// A prior request can commit Entry and then fail on Interior.
		limit := admission.ForwardClass.ByteLimit()
		return ParentRefill{Entry: !p.entry.CarriesAbove(limit), Interior: !p.interior.CarriesAbove(limit)}
	}
	return ParentRefill{
		Entry:    !p.entry.HasRemaining(threshold),
		Interior: !p.interior.HasRemaining(threshold),
	}
}

func (p *Prefix) refillParents(ctx context.Context, threshold uint64) error {
	release, err := p.beginFunding(ctx)
	if err != nil {
		return err
	}
	defer release()
	return p.replenish(ctx, threshold)
}

func (p *Prefix) beginFunding(ctx context.Context) (func(), error) {
	p.lifetimeMu.Lock()
	if p.fundingTurn == nil {
		p.fundingTurn = make(chan struct{}, 1)
	}
	turn := p.fundingTurn
	p.lifetimeMu.Unlock()
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.closing:
		return nil, net.ErrClosed
	}
}

// A nonzero threshold limits live-transfer funding to parents that have
// reached that allowance threshold. An explicit refill skips already funded parents.
func (p *Prefix) replenish(ctx context.Context, threshold uint64) error {
	derived, cancel := context.WithCancel(ctx)
	op := framing.WithRequest(ctx, derived)
	if p.config.HoldRefill == nil {
		cancel()
		return errors.New("route refill local Hosting absent")
	}
	defer cancel()
	refill := &prefixRefill{cancel: cancel}
	p.lifetimeMu.Lock()
	select {
	case <-p.closing:
		p.lifetimeMu.Unlock()
		return net.ErrClosed
	default:
	}
	if p.entry == nil || p.interior == nil || len(p.refills) != 0 {
		p.lifetimeMu.Unlock()
		return errors.New("route refill prefix unpublished")
	}
	if p.refills == nil {
		p.refills = make(map[*prefixRefill]struct{})
	}
	p.refills[refill] = struct{}{}
	p.openings.Add(1)
	p.lifetimeMu.Unlock()
	defer func() {
		p.lifetimeMu.Lock()
		delete(p.refills, refill)
		p.lifetimeMu.Unlock()
		p.openings.Done()
	}()
	check := func() error {
		if err := op.Err(); err != nil {
			return err
		}
		return errors.Join(p.originalCurrent(nil), op.Err())
	}
	if err := check(); err != nil {
		return err
	}
	hold := func(ctx context.Context, additional uint64) (func(bool) error, error) {
		resolve, err := p.config.HoldRefill(ctx, additional)
		if resolve == nil {
			return nil, err
		}
		return func(charged bool) error {
			release, err := resolve(charged)
			if release != nil {
				p.lifetimeMu.Lock()
				p.refillReturns = append(p.refillReturns, release)
				p.lifetimeMu.Unlock()
			}
			return err
		}, err
	}
	present := p.config.Present
	if refill := p.config.PresentParentRefill; refill != nil {
		present = func(ctx context.Context, hello ardp.Hello) ([]byte, error) {
			return refill(ctx, hello, p)
		}
	}
	demand := p.parentsBelow(threshold)
	if threshold == 0 && !demand.Entry && !demand.Interior {
		return errors.New("route parents already carry a successor")
	}
	if demand.Entry {
		if err := replenishParent(p.entry, op, ctx, p.entryHello, present, hold); err != nil {
			return err
		}
	}
	if err := check(); err != nil {
		return err
	}
	if (threshold == 0 && demand.Interior) || (threshold != 0 && !p.interior.HasRemaining(threshold)) {
		if err := replenishParent(p.interior, op, ctx, p.interiorHello, present); err != nil {
			return err
		}
	}
	return check()
}
