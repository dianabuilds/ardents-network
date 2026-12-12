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

// RenewChannel funds the effects of one authenticated request against the
// current physical generation. The Route caller retains both grants until
// their respective physical work joins. Only a successful time successor
// supplies an independent Hosting handle for subsequent requests.
func RenewChannel(ctx context.Context, c receiver.Channel, original receiving.Grant, remaining uint64, raw []byte, request receiving.ForwardRenewal, owner *receiving.Owner, budget *hosting.Budget, held *hosting.Reservation) (receiving.Grant, *hosting.Reservation, error) {
	limit := admission.ForwardClass.ByteLimit()
	if (c.Hello.Purpose != ardp.PurposeForwarding && c.Hello.Purpose != ardp.PurposeDataJoin) || remaining == 0 || remaining > limit || (budget == nil) != (held == nil) {
		return receiving.Grant{}, nil, errors.New("original Route renewal unavailable")
	}
	priorEnd := original.Allowance().Deadline()
	var successor *hosting.Reservation
	var returnSuccessor func() error
	grant, err := owner.Renew(ctx, original, remaining, raw, request, func() (func() error, error) {
		if err := c.CheckRefillCapacity(); err != nil {
			return nil, err
		}
		if budget == nil {
			// The original unmetered channel still proves its local capacity.
			// A configured budget with a missing handle was rejected above.
			return nil, nil
		}
		if request.Until.After(priorEnd) {
			var err error
			successor, err = budget.ReserveSuccessor(ctx, held, priorEnd, request.Until)
			if err == hosting.ErrCapacity {
				// Only a definite refusal before the reservation transaction
				// can leave this original role running. Retain mixed I/O errors.
				return nil, receiver.ErrSuccessorCapacity
			}
			if err != nil {
				return nil, err
			}
			// No physical work can use an unaccepted time generation. Admission
			// returns this independent handle immediately on a failed spend.
			returnSuccessor = successor.ReleaseJoined
			return func() error { return returnSuccessor() }, nil
		}
		delta := limit - remaining
		additional, err := budget.ReserveAdditionalJoint(ctx, held, hosting.AdditionalReservationRequest{
			WorkUntil: priorEnd, Work: hosting.JointTraffic{Tx: delta, Rx: delta, Total: delta},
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
	if err != nil {
		return receiving.Grant{}, nil, err
	}
	if successor != nil {
		// Until publication the callback returns the independent reservation
		// directly. Once transferred, byte additions must join and return
		// through this generation before it releases its own termination.
		release, holdErr := c.HoldRefillReservation(successor.ReleaseJoined)
		if holdErr != nil {
			return receiving.Grant{}, nil, errors.Join(holdErr, grant.Release())
		}
		returnSuccessor = release
	}
	return grant, successor, nil
}
