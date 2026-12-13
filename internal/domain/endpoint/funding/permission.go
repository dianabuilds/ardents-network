package funding

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/route/bootstrap"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// PermissionExchange opens only the exact authorization duty of the selected leg.
type PermissionExchange func(context.Context, role.PermissionProof) ([]byte, error)
type PermissionProvider func(context.Context, admission.AuthorityFacts, [32]byte, [3]uint32, bool, PermissionExchange) (admission.Permission, error)

type permissionRoute interface {
	Permission(context.Context, time.Time, role.PermissionProof) ([]byte, error)
}

func (flow *Flow) obtain(ctx context.Context, p *stock.Preparation, maxima [3]uint32, cold bool, paid permissionRoute) error {
	if flow.plan.Permission == nil {
		return errors.New("enrolled Permission provider unavailable")
	}
	return p.ObtainPermission(ctx, maxima, cold, func(ctx context.Context, facts admission.AuthorityFacts, key [32]byte) (admission.Permission, error) {
		exchange := func(ctx context.Context, proof role.PermissionProof) (raw []byte, result error) {
			end := minRouteDeadline(flow.plan.Deadline, flow.leg.NotAfter, time.Now().Add(bootstrap.Lifetime).UTC().Truncate(time.Second))
			if bound, ok := ctx.Deadline(); ok {
				end = minRouteDeadline(end, bound.UTC().Truncate(time.Second))
			}
			if paid != nil {
				return paid.Permission(ctx, end, proof)
			}
			reservation, err := flow.plan.ReserveTraffic(ctx, flow.budget, end)
			if err != nil {
				return nil, err
			}
			release := sync.OnceValue(reservation.ReleaseJoined)
			opened, err := prefix.OpenBootstrap(ctx, prefix.BootstrapConfig{Leg: flow.leg, Current: flow.authority.Current, Deadline: end, Release: release})
			if err != nil {
				cleanup := prefix.OpeningRetirement(err)
				if cleanup == nil {
					cleanup = release()
				}
				flow.retain(cleanup)
				return nil, errors.Join(err, cleanup)
			}
			raw, err = opened.Permission(ctx, end, proof)
			err = errors.Join(err, opened.Close())
			cleanup, joined := opened.CleanupResult()
			if !joined {
				cleanup = errors.Join(cleanup, errors.New("authorization Bootstrap did not join"))
			}
			flow.retain(cleanup)
			if err = errors.Join(err, cleanup); err != nil {
				clear(raw)
				return nil, err
			}
			return raw, nil
		}
		return flow.plan.Permission(ctx, facts, key, maxima, cold, exchange)
	})
}
