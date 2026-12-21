//go:build !join_limits && (linux || darwin)

package runtime

import (
	"context"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
)

type joinRefillTable struct{}

func (f *joinInvocation) admitJoin(ctx context.Context, class admission.Class, c receiver.Channel, raw []byte) (receiving.Grant, error) {
	return f.acceptWithReservation(ctx, class, raw, c, f.config.Work, f.config.Termination)
}

func (l *nodeLifetime) refillJoinProfile(context.Context, receiver.Channel, receiving.Grant, uint64, []byte) (receiving.Grant, bool, error) {
	return receiving.Grant{}, false, nil
}
