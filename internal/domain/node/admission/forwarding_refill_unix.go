//go:build linux || darwin

package admission

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
)

// RefillChannel retains the additional Hosting reservation on the original
// Route channel before Admission can spend the refill.
func RefillChannel(ctx context.Context, c receiver.Channel, original receiving.Grant, remaining uint64, raw []byte, owner *receiving.Owner, budget *hosting.Budget, held *hosting.Reservation) (receiving.Grant, error) {
	limit := admission.ForwardClass.ByteLimit()
	if (c.Hello.Purpose != ardp.PurposeForwarding && c.Hello.Purpose != ardp.PurposeDataJoin) || remaining == 0 || remaining > limit {
		return receiving.Grant{}, errors.New("original Route refill unavailable")
	}
	var finish func(bool) (func() error, error)
	next, err := owner.Refill(ctx, original, remaining, raw, func() (func() error, error) {
		if err := c.CheckRefillCapacity(); err != nil {
			return nil, err
		}
		if budget == nil && held == nil {
			return nil, nil
		}
		var err error
		finish, err = budget.ReserveRefill(ctx, held, hosting.JointTraffic{Tx: limit, Rx: limit, Total: limit})
		// Keep the pending handle local until Admission has joined and
		// either refused or handed off a grant. Spend itself is irreversible.
		return nil, err
	})
	if finish == nil {
		return next, err
	}
	release, settled := finish(err == nil)
	if release != nil {
		// Request the joined return now. Only physical retirement executes it.
		request, holdErr := c.HoldRefillReservation(release)
		if holdErr != nil {
			// No grant escaped this function on failure.
			return receiving.Grant{}, errors.Join(err, settled, receiver.RefuseReservation(holdErr, release()))
		}
		settled = errors.Join(settled, request())
	}
	if err != nil {
		return receiving.Grant{}, receiver.RefuseReservation(err, settled)
	}
	if settled != nil {
		return receiving.Grant{}, settled
	}
	return next, nil
}
