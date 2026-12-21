//go:build join_limits && (linux || darwin)

package session

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

const joinTokenBytes = 354

// joinPresenter classifies only a definitive local shortage before any token
// is returned. The isolated JOIN uses that empty RefillShortage to halt
// further preparation while already covered traffic remains usable.
func joinPresenter(authority funding.Authority, holder *stock.Owner) role.Presentation {
	return func(caller context.Context, hello ardp.Hello) ([]byte, error) {
		if caller == nil || (hello.Purpose != ardp.PurposeForwarding && hello.Purpose != ardp.PurposeDataJoin) || hello.NetworkID == [32]byte{} ||
			hello.StateGeneration == [32]byte{} || hello.StateDigest == [32]byte{} || hello.ProfileDigest == [32]byte{} ||
			hello.RecipientNodeID == [32]byte{} || hello.RecipientDutyGeneration == 0 ||
			hello.ChannelNonce == [32]byte{} || hello.Deadline.IsZero() {
			return nil, errors.New("original JOIN presentation binding unavailable")
		}
		presentation := stock.Presentation{NetworkID: hello.NetworkID, StateGeneration: hello.StateGeneration, StateDigest: hello.StateDigest, ProfileDigest: hello.ProfileDigest, RecipientNodeID: hello.RecipientNodeID, RecipientDutyGeneration: hello.RecipientDutyGeneration, ChannelNonce: hello.ChannelNonce, Deadline: hello.Deadline}
		if err := authority.Presentation(presentation); err != nil {
			return nil, err
		}
		raw, missing, takeErr := holder.TakeAvailable(caller, presentation, 2)
		if missing && len(raw) == 0 {
			if takeErr == nil {
				takeErr = errors.New("admission token stock unavailable")
			}
			return nil, &channel.RefillShortage{Cause: takeErr}
		}
		if takeErr != nil {
			clear(raw)
			return nil, takeErr
		}
		if len(raw) != joinTokenBytes {
			clear(raw)
			return nil, errors.New("route refill token length invalid")
		}
		return raw, nil
	}
}
