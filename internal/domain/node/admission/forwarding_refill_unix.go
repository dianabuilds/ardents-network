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
	if (c.Hello.Purpose != ardp.PurposeForwarding && c.Hello.Purpose != ardp.PurposeDataJoin) || remaining == 0 || remaining >= limit {
		return receiving.Grant{}, errors.New("original Route refill unavailable")
	}
	return owner.Refill(ctx, original, remaining, raw, func() (func() error, error) {
		if budget == nil && held == nil {
			return nil, c.CheckRefillCapacity()
		}
		delta := limit - remaining
		additional, err := budget.ReserveAdditionalJoint(ctx, held, hosting.AdditionalReservationRequest{
			Work:                 hosting.JointTraffic{Tx: delta, Rx: delta, Total: delta},
			RequiredOriginalWork: hosting.JointTraffic{Tx: limit, Rx: limit, Total: limit},
		})
		if err != nil {
			return nil, err
		}
		release, err := c.HoldRefillReservation(additional.ReturnThroughOriginal)
		if err != nil {
			return additional.ReleaseJoined, err
		}
		return release, nil
	})
}
