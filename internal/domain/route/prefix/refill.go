package prefix

import (
	"context"
	"errors"
	"net"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// RefillHold belongs to one Entry request. Crossed traffic can increase
// this same hold before emission. Only final retirement seals the original.
type RefillHold interface {
	ExtendJoint(context.Context, uint64) error
	ReleaseJoined() error
	ReturnThroughOriginal() error
}

type prefixRefill struct{ cancel context.CancelFunc }

// Replenish requests fresh admission on the retained Entry and Interior parents.
// It preserves each original HELLO and does not create or retry a channel.
func (p *Prefix) Replenish(ctx context.Context) error {
	if p == nil || ctx == nil {
		return errors.New("route refill prefix absent")
	}
	release, err := p.beginFunding(ctx)
	if err != nil {
		return err
	}
	defer release()
	return p.replenish(ctx, 0)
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
// reached that allowance threshold. An explicit refill renews both parents.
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
	present := p.config.Present
	presentRefill := p.config.PresentParentRefill
	if threshold != 0 && p.config.PresentTransfer != nil {
		presentRefill = p.config.PresentTransfer
	}
	if presentRefill != nil {
		present = func(ctx context.Context, hello ardp.Hello) ([]byte, error) {
			return presentRefill(ctx, hello, p)
		}
	}
	if threshold == 0 || !p.entry.HasRemaining(threshold) {
		if err := p.replenishEntry(op, ctx, present); err != nil {
			return err
		}
	}
	if err := check(); err != nil {
		return err
	}
	if threshold == 0 || !p.interior.HasRemaining(threshold) {
		if err := replenishParent(p.interior, op, ctx, p.interiorHello, p.interiorBinding, present); err != nil {
			return err
		}
	}
	return check()
}

func (p *Prefix) replenishEntry(op, ctx context.Context, present func(context.Context, ardp.Hello) ([]byte, error)) error {
	// The funding turn is exclusive. Close joins this opening before
	// touching either position. Never acquire a third live addition.
	if p.pendingRefill != nil {
		return errors.New("previous Entry refill did not complete")
	}
	hold := func(ctx context.Context, additional uint64) error {
		if p.pendingRefill != nil {
			return p.pendingRefill.ExtendJoint(ctx, additional)
		}
		var err error
		p.pendingRefill, err = p.config.HoldRefill(ctx, additional)
		return err
	}
	if err := replenishParent(p.entry, op, ctx, p.entryHello, p.entryBinding, present, hold); err != nil {
		// A definite refusal joined the request without replacing the
		// active grant. Return only its unused addition. On ambiguity or
		// failed return, keep ownership through final physical retirement.
		if framing.ConfirmedForwardRefusal(ctx, err) && p.pendingRefill != nil {
			if releaseErr := p.pendingRefill.ReleaseJoined(); releaseErr != nil {
				return errors.Join(err, releaseErr)
			}
			p.pendingRefill = nil
		}
		return err
	}
	// The serialized request finished writing and the sole reader
	// consumed its reply. No earlier physical turn can still use the
	// previous addition. The original keeps its termination share.
	if p.activeRefill != nil {
		if err := p.activeRefill.ReleaseJoined(); err != nil {
			return err
		}
	}
	p.activeRefill, p.pendingRefill = p.pendingRefill, nil
	return nil
}
