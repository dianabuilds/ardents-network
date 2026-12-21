//go:build !join_limits

package prefix

import (
	"context"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

type joinPreparation struct {
	joined *framing.Session // Set before publishing the exact authenticated JOIN.
}

func (*JoinChannel) limitedJoin() bool { return false }

// Even a failed opening returns its exact partial setup for joined retirement.
// Its caller retains that physical result before completing the acquisition's
// opening, so concurrent Close cannot lose a late setup failure.
func (p *Prefix) openJoinChannel(ctx, caller context.Context, duty network.RetainedDuty, end, setup time.Time) (*JoinChannel, error) {
	t := &JoinChannel{prefix: p, ctx: ctx, lifetime: p.ctx, owner: p.interior, end: end}
	var err error
	t.release, err = p.interior.HoldControl()
	if err != nil {
		return t, err
	}
	authority := role.Authority{Current: p.observeOriginal, Duty: duty, Profile: p.config.Leg.Profile}
	member, err := authority.Member()
	if err != nil {
		return t, err
	}
	t.parent, t.interruption, err = p.openRoleLane(ctx, caller, duty, ardp.PurposeDataJoin, end)
	if err != nil {
		return t, err
	}
	t.conn, t.hello, err = p.presentRoleLane(ctx, caller, t.parent, authority, member, ardp.PurposeDataJoin, end, setup, false)
	return t, err
}
