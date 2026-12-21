//go:build (linux || darwin) && !join_limits

package session

import (
	"context"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// joinPresenter keeps the serving A presentation contract: the original guard
// precedes the single Stock take and every refusal is returned unchanged.
func joinPresenter(authority funding.Authority, holder *stock.Owner) role.Presentation {
	return func(caller context.Context, hello ardp.Hello) ([]byte, error) {
		presentation := stock.Presentation{NetworkID: hello.NetworkID, StateGeneration: hello.StateGeneration, StateDigest: hello.StateDigest, ProfileDigest: hello.ProfileDigest, RecipientNodeID: hello.RecipientNodeID, RecipientDutyGeneration: hello.RecipientDutyGeneration, ChannelNonce: hello.ChannelNonce, Deadline: hello.Deadline}
		if err := authority.Presentation(presentation); err != nil {
			return nil, err
		}
		return holder.Take(caller, presentation, 2)
	}
}
