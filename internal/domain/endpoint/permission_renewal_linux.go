//go:build linux

package endpoint

import (
	"context"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
)

type participantPermission struct {
	plan   PermissionPlan
	name   string
	holder *stock.Owner
	end    time.Time
}

// exchange uses the same anchored handover for startup and a later window.
// Only the original Stock can verify the response and adopt the signed grant.
func (grant *participantPermission) exchange(ctx context.Context, observe func() (admission.AuthorityFacts, time.Time, error), check func() error, report func(context.Context, Progress) error) (requested bool, result error) {
	original, observedAt, err := observe()
	if err != nil {
		return false, errors.Join(ErrUnavailable, err)
	}
	window := observedAt.UTC().Truncate(time.Hour)
	if !grant.end.IsZero() && window.Before(grant.end) {
		return false, nil
	}
	current := func() error {
		if err := errors.Join(ctx.Err(), check()); err != nil {
			return err
		}
		facts, at, err := observe()
		if err != nil || facts != original || at.UTC().Truncate(time.Hour) != window {
			return errors.Join(errors.New("permission request authority changed"), err)
		}
		return nil
	}
	parent, err := openPermissionParent(grant.plan.RequestPath)
	if err != nil {
		return false, errors.Join(ErrUnavailable, err)
	}
	defer func() { result = errors.Join(result, parent.root.Close()) }()
	if err := current(); err != nil {
		return false, errors.Join(ErrUnavailable, err)
	}
	request, digest, err := grant.holder.Request(grant.plan.Maxima)
	if err != nil {
		return false, errors.Join(ErrUnavailable, err)
	}
	decoded, err := admission.DecodePermissionRequest(request)
	if err != nil || decoded.Permission.NotBefore != window {
		return false, errors.Join(ErrUnavailable, errors.New("permission request window changed"), err)
	}
	grant.end = decoded.Permission.NotAfter
	bounded, cancel := context.WithDeadline(ctx, grant.end)
	defer cancel()
	if err := retirePermissionHandoverAnchored(grant.plan.RequestPath, grant.plan.ResponsePath, current, parent); err != nil {
		return true, errors.Join(ErrUnavailable, err)
	}
	if err := publishPermissionRequestAnchored(grant.plan.RequestPath, request, current, parent); err != nil {
		return true, errors.Join(ErrUnavailable, err)
	}
	if err := report(bounded, Progress{Phase: "permission-pending", Role: grant.name, Digest: digest}); err != nil {
		return true, permissionProgressError(ctx, err)
	}
	if err := awaitPermissionResponseAnchored(bounded, grant.plan.ResponsePath, digest, grant.end, grant.holder, current, parent); err != nil {
		return true, err
	}
	if err := report(bounded, Progress{Phase: "permission-accepted", Role: grant.name, Digest: digest}); err != nil {
		return true, permissionProgressError(ctx, err)
	}
	return true, nil
}

func permissionProgressError(ctx context.Context, err error) error {
	if err == ctx.Err() {
		return err
	}
	return errors.Join(ErrUnavailable, err)
}

func (grant *participantPermission) renew(ctx context.Context, observe func() (admission.AuthorityFacts, time.Time, error), check func() error, report func(context.Context, Progress) error) {
	// Observe wall time separately from the monotonic timer so a correction
	// cannot hide a new accepted hour until the old timer's scheduled firing.
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if time.Now().Before(grant.end) {
			continue
		}
		requested, err := grant.exchange(ctx, observe, check, report)
		if requested && err != nil && ctx.Err() == nil {
			// The refused exchange supplies no Stock. Existing work may still
			// finish from its already-admitted reserve under the original bounds.
			_ = report(ctx, Progress{Phase: "permission-renewal"})
		}
	}
}
