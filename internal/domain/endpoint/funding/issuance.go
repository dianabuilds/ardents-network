package funding

import (
	"context"
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// IssuerPreparation binds the issuance request to its original owners.
// Stock owns permission, request/retry identity and verified token deposit.
// Route supplies the actual mode, exact opening binding and final local guard.
// An automatic Source may retain an attempt for retirement after its exchange joins.
func IssuerPreparation(ctx context.Context, authority Authority, holder *stock.Owner, leg selection.Leg, class uint8, receivers [][32]byte, preparation *stock.Preparation, retainAttempt func(stock.Attempt), retry ...stock.IssuanceIntent) func(prefix.IssuerBinding) (prefix.IssuerBatch, error) {
	return func(binding prefix.IssuerBinding) (prefix.IssuerBatch, error) {
		if ctx.Err() != nil || (len(retry) == 0 && (class < 1 || class > 3)) {
			return prefix.IssuerBatch{}, errors.New("route issuance intent invalid")
		}
		view, err := authority.CurrentContext(ctx)
		if err != nil || view.ProfileBinding().Digest != binding.ProfileDigest {
			return prefix.IssuerBatch{}, errors.Join(errors.New("route issuance profile differs"), err)
		}
		var intent stock.IssuanceIntent
		if len(retry) != 0 {
			intent = retry[0]
			if intent.Selection != (stock.ExchangeBinding{ID: binding.ID, ProfileDigest: binding.ProfileDigest}) ||
				intent.Bootstrap != binding.Bootstrap || !intent.Deadline.Equal(binding.Deadline) {
				return prefix.IssuerBatch{}, errors.New("original issuer retry binding changed")
			}
		} else {
			if len(receivers) == 0 {
				switch class {
				case 1:
					receivers = [][32]byte{view.IssuerNodeID()}
				case 2:
					receivers = [][32]byte{leg.Entry.NodeID, leg.Interior.NodeID}
				default:
					return prefix.IssuerBatch{}, errors.New("route issuance receivers absent")
				}
			}
			var challenges []token.ClosedTokenContext
			for _, id := range receivers {
				member, err := view.Member(id, view.ObservedAt())
				if err != nil {
					return prefix.IssuerBatch{}, err
				}
				challenges = append(challenges, token.ClosedTokenContext{NetworkID: view.ProfileBinding().Network, ProfileDigest: binding.ProfileDigest, IssuerNodeID: view.IssuerNodeID(), ReceiverNodeID: id, ReceiverDutyGeneration: member.DutyGeneration, Class: class, WindowStart: admission.IssuingCohort(view.ProfileBinding().NotBefore, view.ObservedAt(), view.AuthorizationNodeID() != [32]byte{}), ShortCohort: view.AuthorizationNodeID() != [32]byte{}})
			}
			intent = stock.IssuanceIntent{Challenges: challenges, Selection: stock.ExchangeBinding{ID: binding.ID, ProfileDigest: binding.ProfileDigest}, Bootstrap: binding.Bootstrap, Deadline: binding.Deadline, RequireAttemptForRetry: retainAttempt != nil}
		}
		// Only pure draft construction separates this view from validation.
		// Stock.Begin and RequestInto independently reobserve before their effects;
		// the original Route also retains its own I/O and final live gates.
		if err := ValidateIntent(view, intent); err != nil {
			return prefix.IssuerBatch{}, err
		}
		var attempt stock.Attempt
		if preparation != nil {
			attempt, err = preparation.Begin(intent)
		} else {
			attempt, err = holder.Begin(intent)
		}
		if err != nil {
			return prefix.IssuerBatch{}, err
		}
		if retainAttempt != nil {
			retainAttempt(attempt)
		}
		size, end, err := attempt.RequestInto(binding.RequestBuffer)
		if err != nil {
			return prefix.IssuerBatch{}, errors.Join(err, attempt.Complete(nil, err))
		}
		return prefix.IssuerBatch{RequestSize: size, Deadline: end, Complete: attempt.CompleteBound}, nil
	}
}
