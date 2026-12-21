//go:build join_limits

package prefix

import (
	"context"
	"crypto/tls"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

type joinPreparation struct {
	joined      *framing.Session
	side, stock *framing.JoinReservation
	secured     *tls.Conn
	limited     *framing.LimitedJoin
}

func (t *JoinChannel) limitedJoin() bool { return t != nil && t.limited != nil }

// The isolated profile performs the classified reservation before any
// dependent OPEN. The same original parents then carry the nested role TLS,
// role presentation and the initial limited JOIN exchange on one admitted
// stream.
func (p *Prefix) openJoinChannel(ctx, caller context.Context, duty network.RetainedDuty, end, setup time.Time) (*JoinChannel, error) {
	t := &JoinChannel{prefix: p, ctx: ctx, lifetime: p.ctx, owner: p.interior, end: end}
	if !time.Now().Before(setup) || setup.After(end) {
		return t, context.DeadlineExceeded
	}
	if err := t.reserveJoin(ctx, caller, duty, end); err != nil {
		return t, err
	}
	authority := role.Authority{Current: p.observeOriginal, Duty: duty, Profile: p.config.Leg.Profile}
	member, err := authority.Member()
	if err != nil {
		return t, err
	}
	lane, err := t.side.OpenTarget()
	if err != nil {
		return t, err
	}
	t.parent = lane
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		_ = lane.CloseInterrupted(context.Cause(ctx))
	})
	t.interruption = prefixSetupInterruption{stop: stop, done: done}
	secured, err := roletls.OpenJoinRole(ctx, lane, member.PublicKey, framing.MinDeadline(setup, time.Now().Add(10*time.Second)))
	if err != nil {
		return t, err
	}
	t.secured = secured
	t.conn = transport.Retain(secured)
	if err := lane.BeginRole(); err != nil {
		return t, err
	}
	if err := t.conn.SetDeadline(setup); err != nil {
		return t, err
	}
	hello, err := authority.FreshHello(end, ardp.PurposeDataJoin, false)
	if err != nil {
		return t, err
	}
	t.hello = hello
	if err := presentPrefixRole(ctx, caller, t.conn, authority, hello, p.config.Present, false); err != nil {
		return t, err
	}
	if err := t.side.BindNested(secured); err != nil {
		return t, err
	}
	return t, nil
}

func (t *JoinChannel) reserveJoin(ctx, caller context.Context, duty network.RetainedDuty, end time.Time) error {
	p := t.prefix
	if p.bootstrap || p.entry == nil || p.interior == nil || p.child == nil {
		return framing.ErrJoinCapacity
	}
	if err := errors.Join(ctx.Err(), p.localCurrent()); err != nil {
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
		// The reservation frames the admitted JOIN for its full physical
		// lifetime, so it is bounded by the original Source generation rather
		// than this one-shot setup context.
		h.stock, err = source.interior.ReserveJoinStock(source.ctx, caller, source.entry, source.child)
		if err != nil {
			return err
		}
	}
	target := ardp.Open{RecipientNodeID: duty.NodeID, RecipientDutyGeneration: duty.RecordGeneration, Purpose: uint8(ardp.PurposeDataJoin), Deadline: end}
	h.side, err = p.interior.ReserveJoinTarget(p.ctx, caller, p.entry, p.child, admission.ForwardClass.ByteLimit(), p.source == nil, target)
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

// PrepareLimitedJoin transfers the already presented role channel into the
// isolated initial exchange. The LimitedJoin context belongs to the original
// Prefix lifetime so acquisition stop can still emit a bounded graceful
// terminal instead of cancelling the stream context immediately.
func (t *JoinChannel) PrepareLimitedJoin(request ardp.JoinRequest, check func() error) (*framing.LimitedJoin, error) {
	if t == nil || t.prefix == nil || t.secured == nil || t.conn == nil || t.hello.Purpose != ardp.PurposeDataJoin || t.prefix.config.Present == nil {
		return nil, errors.New("original JOIN limited setup unavailable")
	}
	if err := t.conn.SetDeadline(t.end); err != nil {
		return nil, err
	}
	present := func(ctx context.Context) ([]byte, error) {
		return t.prefix.config.Present(ctx, t.hello)
	}
	limited, err := framing.OpenLimitedJoin(t.lifetime, t.secured, request, t.end, admission.ForwardClass.ByteLimit(), check, t.prefix.queues, present)
	if err != nil {
		return nil, err
	}
	if t.JoinSetupInterruption() {
		_ = limited.Close()
		return nil, t.ctx.Err()
	}
	t.limited = limited
	return limited, nil
}
