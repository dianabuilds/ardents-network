//go:build !join_limits && (linux || darwin)

package runtime

import (
	"context"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
)

// joinRefillState carries profile-only lifetime refill state. Serving A keeps
// no per-channel JOIN refill table, so this value stays empty.
type joinRefillState struct{}

// refill reports that serving A has no isolated JOIN refill table.
func (joinRefillState) refill(context.Context, receiver.Channel, receiving.Grant, uint64, []byte) (receiving.Grant, bool, error) {
	return receiving.Grant{}, false, nil
}

func (f *joinInvocation) admitJoin(ctx context.Context, class admission.Class, c receiver.Channel, raw []byte) (receiving.Grant, error) {
	return f.acceptWithReservation(ctx, class, raw, c, f.config.Work, f.config.Termination)
}

func (l *nodeLifetime) refillJoinProfile(ctx context.Context, c receiver.Channel, grant receiving.Grant, remaining uint64, raw []byte) (receiving.Grant, bool, error) {
	return l.joinRefillState.refill(ctx, c, grant, remaining, raw)
}
