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
	var reserved *hosting.Reservation
	rollback := func() error {
		if reserved == nil {
			return nil
		}
		return reserved.ReleaseJoined()
	}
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
			if err != nil {
				return nil, forwardReservationError(err)
			}
			// No physical work can use an unaccepted time generation. Admission
			// returns this independent handle immediately on a failed spend.
			reserved = successor
			return rollback, nil
		}
		delta := limit - remaining
		additional, err := budget.ReserveAdditionalJoint(ctx, held, hosting.AdditionalReservationRequest{
			WorkUntil: priorEnd, Work: hosting.JointTraffic{Tx: delta, Rx: delta, Total: delta},
			RequiredOriginalWork: hosting.JointTraffic{Tx: limit, Rx: limit, Total: limit},
		})
		if err != nil {
			return nil, forwardReservationError(err)
		}
		reserved = additional
		return rollback, nil
	})
	if err != nil {
		return receiving.Grant{}, nil, err
	}
	if reserved != nil {
		if err := c.HoldRefillReservation(reserved.ReleaseJoined, successor != nil); err != nil {
			return receiving.Grant{}, nil, errors.Join(err, grant.Release())
		}
		// The channel owns return from now on, including cancellation
		// between durable spend and receipt publication.
		reserved = nil
	}
	return grant, successor, nil
}

// Only the exact pre-commit refusal leaves the previous coverage usable.
// Hosting joins handoff failures with the return result, even on a clean return.
func forwardReservationError(err error) error {
	if err == hosting.ErrCapacity {
		return receiver.ErrSuccessorCapacity
	}
	return err
}
