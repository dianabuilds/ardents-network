package funding

import "github.com/dianabuilds/ardents-network/internal/domain/admission/token"

// PublisherIssuerControls pays for the initial Forward and Registration
// batches and retains a pair for the incoming Rendezvous.
const PublisherIssuerControls = 2 + 2

// Opening a paid authorization channel can cost a second presentation
// on exact replay. Descriptor lookup uses its own receiver.
func (opening sourceOpening) controlReceivers(issuer, auth, store [32]byte, enrolled bool) [][32]byte {
	receivers := make([][32]byte, opening.controls, opening.controls+3)
	for i := range receivers {
		receivers[i] = issuer
	}
	if enrolled {
		receivers = append(receivers, auth, auth)
	}
	if opening.resolution {
		receivers = append(receivers, store)
	}
	return receivers
}

// A paid Control batch also replaces the issuer token used for that batch.
// With no deficit there is no exchange to pay for.
func controlBatch(missing []token.ClosedTokenContext, issuer [32]byte) [][32]byte {
	if len(missing) == 0 {
		return nil
	}
	receivers := make([][32]byte, 0, len(missing)+1)
	for _, ch := range missing {
		receivers = append(receivers, ch.ReceiverNodeID)
	}
	return append(receivers, issuer)
}

type renewal struct {
	maxima                  [3]uint32
	bootstrap, replacements [][32]byte
}

// absent is the ordered deficit for three Authorization Controls and one
// issuer Control. A paid request must also be able to replay a lost reply.
func planRenewal(need [3]uint32, auth, issuer [32]byte, absent []token.ClosedTokenContext) renewal {
	plan := renewal{maxima: need}
	if len(absent) > 1 || len(absent) == 1 && absent[0].ReceiverNodeID == issuer {
		plan.bootstrap = [][32]byte{auth, auth, issuer, issuer}
	} else {
		plan.replacements = [][32]byte{auth}
		if len(absent) == 1 {
			plan.replacements = append(plan.replacements, auth)
		}
		// If no other Control batch was planned, this one pays for itself.
		if need[0] == 0 {
			plan.replacements = append(plan.replacements, issuer)
		}
	}
	plan.maxima[0] += uint32(len(plan.bootstrap) + len(plan.replacements))
	return plan
}
