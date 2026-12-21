package prefix

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/route/role"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// replenishParent composes holder presentation with one channel exchange.
// Stock owns the durable presentation; the channel retains its original
// usage and commits the increment once, before the acknowledgement debit.
func replenishParent(s *framing.Session, ctx, caller context.Context, hello ardp.Hello, present role.Presentation, holds ...func(context.Context, uint64) (func(bool) error, error)) error {
	if hello.Purpose != ardp.PurposeForwarding {
		return errors.New("route replenishment requires its forwarding parent")
	}
	return exchangeRefill(s, ctx, caller, hello, present, holds...)
}

func exchangeRefill(s *framing.Session, ctx, caller context.Context, hello ardp.Hello, present role.Presentation, holds ...func(context.Context, uint64) (func(bool) error, error)) error {
	return exchangeRefillInner(s, ctx, caller, hello, present, holds...)
}

func exchangeRefillInner(s *framing.Session, ctx, caller context.Context, hello ardp.Hello, present role.Presentation, holds ...func(context.Context, uint64) (func(bool) error, error)) error {
	if s == nil || ctx == nil || caller == nil || present == nil || (hello.Purpose != ardp.PurposeForwarding && hello.Purpose != ardp.PurposeDataJoin) {
		return errors.New("route replenishment composition unavailable")
	}
	return s.ExchangeParent(ctx, caller, hello.Deadline, admission.ForwardClass.ByteLimit(), func(ctx context.Context) (ardp.Frame, error) {
		raw, err := present(ctx, hello)
		defer clear(raw)
		if err != nil {
			// No token or frame may have escaped. Never classify a remote
			// refusal, cancellation, or independent cleanup error as local.
			if len(raw) == 0 && localAllocationOnly(err) && ctx.Err() == nil && caller.Err() == nil {
				return ardp.Frame{}, &framing.RefillShortage{Cause: err}
			}
			return ardp.Frame{}, err
		}
		if len(raw) != 354 {
			return ardp.Frame{}, errors.New("route refill token length invalid")
		}
		return ardp.Frame{Kind: ardp.KindAdmit, Body: append([]byte{2}, raw...)}, nil
	}, holds...)
}

func localAllocationOnly(err error) bool {
	switch e := err.(type) {
	case interface{ Unwrap() []error }:
		causes := e.Unwrap()
		for _, cause := range causes {
			if !localAllocationOnly(cause) {
				return false
			}
		}
		return len(causes) > 0
	case interface{ Unwrap() error }:
		return localAllocationOnly(e.Unwrap())
	default:
		return err == admission.ErrStockUnavailable || err == admission.ErrForwardIssuanceExhausted || err == admission.ErrControlIssuanceExhausted
	}
}
