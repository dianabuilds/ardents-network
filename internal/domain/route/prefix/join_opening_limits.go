//go:build join_limits

package prefix

import (
	"context"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

type joinPreparation struct {
	joined      *framing.Session
	side, stock *framing.JoinReservation
}

var errJoinEditionUnavailable = errors.New("isolated JOIN reservation has no serving edition")

// This profile ends at the local reservation. Never send a serving OPEN,
// grant implicit credit or present a token using the isolated budget.
func (p *Prefix) openJoinChannel(ctx, caller context.Context, _ network.RetainedDuty, end, setup time.Time) (*JoinChannel, error) {
	t := &JoinChannel{prefix: p, ctx: ctx, lifetime: p.ctx, owner: p.interior, end: end}
	if !time.Now().Before(setup) || setup.After(end) {
		return t, context.DeadlineExceeded
	}
	if err := t.reserveJoin(ctx, caller); err != nil {
		return t, err
	}
	return t, errJoinEditionUnavailable
}

func (t *JoinChannel) reserveJoin(ctx, caller context.Context) error {
	p := t.prefix
	if p.bootstrap || p.entry == nil || p.interior == nil || p.child == nil {
		return framing.ErrJoinCapacity
	}
	if err := p.localCurrent(); err != nil {
		return err
	}
	var err error
	h := &t.joinPreparation
	if p.source != nil {
		source := p.source
		if source.bootstrap || source == p || source.entry == p.entry || source.interior == p.interior {
			return framing.ErrJoinCapacity
		}
		if err = source.localCurrent(); err != nil {
			return err
		}
		h.stock, err = source.interior.ReserveJoinStock(ctx, caller, source.entry, source.child)
		if err != nil {
			return err
		}
	}
	h.side, err = p.interior.ReserveJoin(ctx, caller, p.entry, p.child, admission.ForwardClass.ByteLimit(), p.source == nil)
	if err != nil {
		h.stock.Release()
		return err
	}
	t.release = func() {
		h.side.ReleaseJoined()
		h.stock.Release()
	}
	if p.source != nil {
		if err = p.source.localCurrent(); err != nil {
			return err
		}
	}
	return errors.Join(ctx.Err(), caller.Err(), p.localCurrent())
}
