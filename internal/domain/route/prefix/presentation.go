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
// witness and commits the replacement once, before the acknowledgement debit.
func replenishParent(s *framing.Session, ctx, caller context.Context, hello ardp.Hello, binding [32]byte, present role.Presentation, holds ...func(context.Context, uint64) error) error {
	if hello.Purpose != ardp.PurposeForwarding {
		return errors.New("route replenishment requires its forwarding parent")
	}
	return exchangeRefill(s, ctx, caller, hello, binding, present, holds...)
}

func exchangeRefill(s *framing.Session, ctx, caller context.Context, hello ardp.Hello, binding [32]byte, present role.Presentation, holds ...func(context.Context, uint64) error) error {
	if s == nil || ctx == nil || caller == nil || present == nil || (hello.Purpose != ardp.PurposeForwarding && hello.Purpose != ardp.PurposeDataJoin) {
		return errors.New("route replenishment composition unavailable")
	}
	return s.ExchangeParent(ctx, caller, hello.Deadline, admission.ForwardClass.ByteLimit(), func(ctx context.Context) (ardp.Frame, error) {
		raw, err := present(ctx, hello)
		defer clear(raw)
		if err != nil {
			return ardp.Frame{}, err
		}
		if len(raw) != 354 {
			return ardp.Frame{}, errors.New("route refill token length invalid")
		}
		if binding != [32]byte{} {
			return s.ForwardFrame(binding, hello.Deadline, raw)
		}
		return ardp.Frame{Kind: ardp.KindAdmit, Body: append([]byte{2}, raw...)}, nil
	}, holds...)
}
