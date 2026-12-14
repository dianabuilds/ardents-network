package stock

import (
	"errors"
	"slices"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	admissiontoken "github.com/dianabuilds/ardents-network/internal/domain/admission/token"
)

// available counts redeemable tokens and selects the oldest nonempty
// cohort first. Delegated cohorts overlap for two minutes. Derive the
// preceding window from the same schedule that governs issuance.
func (perm *permission) available(receiver [32]byte, duty uint64, class uint8, now time.Time) (admissiontoken.ClosedTokenContext, int) {
	profile := &perm.profile
	short := perm.accepted.Delegated
	current := admissiontoken.ClosedTokenContext{
		NetworkID: profile.NetworkID, ProfileDigest: profile.Digest, IssuerNodeID: profile.IssuerNodeID,
		ReceiverNodeID: receiver, ReceiverDutyGeneration: duty, Class: class, ShortCohort: short,
		WindowStart: admission.IssuingCohort(profile.NotBefore, now, short),
	}
	count := len(perm.stock[current])
	if short && current.WindowStart.After(profile.NotBefore) {
		previous := current
		previous.WindowStart = admission.IssuingCohort(profile.NotBefore, current.WindowStart.Add(-time.Nanosecond), true)
		if admission.RedeemableCohort(previous.WindowStart, now, true) {
			if n := len(perm.stock[previous]); n > 0 {
				return previous, count + n
			}
		}
	}
	return current, count
}

// Remaining owns the allocation arithmetic so malformed retained state cannot
// turn a spent grant into an apparently large unsigned balance.
func (perm *permission) Remaining(class uint8) uint32 {
	if perm == nil || class < 1 || class > 3 || perm.reserved[class-1] > perm.accepted.Maxima[class-1] {
		return 0
	}
	return perm.accepted.Maxima[class-1] - perm.reserved[class-1]
}

// reserveBatch owns exact retry matching and allocation reservation under the
// Owner lock. Challenges and delivery identity are selected by the application.
func (perm *permission) reserveBatch(profile admission.AuthorityFacts, now time.Time,
	challenges []admissiontoken.ClosedTokenContext, selection ExchangeBinding, refill bool,
	bootstrap bool) (*batch, error) {
	if batch := perm.pending; batch != nil {
		if batch.Refill != refill || !slices.Equal(batch.Challenges, challenges) || batch.Selection != selection ||
			batch.Bootstrap != bootstrap {
			return nil, errors.New("admission issuance retry must retain the original batch")
		}
		return batch, nil
	}

	if bootstrap && perm.BootstrapAllowance() == 0 {
		return nil, errors.New("admission bootstrap batch allowance is exhausted")
	}
	if len(challenges) == 0 {
		return nil, errors.New("admission issuance allocation is empty")
	}
	class := challenges[0].Class
	if class < 1 || class > 3 || uint32(len(challenges)) > perm.Remaining(class) {
		if class == uint8(admission.ControlClass) {
			return nil, admission.ErrControlIssuanceExhausted
		}
		if class == uint8(admission.ForwardClass) {
			return nil, admission.ErrForwardIssuanceExhausted
		}
		return nil, errors.New("admission issuance allocation is exhausted")
	}
	pending, err := admissiontoken.PrepareClosedTokenBatch(admissiontoken.ClosedTokenBatchConfig{Profile: profile, Contexts: challenges,
		Permission: perm.accepted, HolderKey: perm.holder, Now: now})
	if err != nil {
		return nil, err
	}
	batch := &batch{Refill: refill, Bootstrap: bootstrap, Challenges: slices.Clone(challenges), Selection: selection, Pending: pending}
	perm.pending = batch
	perm.reserved[class-1] += uint32(len(challenges))
	if bootstrap {
		perm.batches++
	}
	return batch, nil
}

// discardPendingBatch erases only the admitted batch. Its allocation remains
// reserved after cancellation, so a separate attempt cannot reuse that grant.
func (perm *permission) discardPendingBatch(batch *batch) {
	if perm == nil || batch == nil || perm.pending != batch {
		return
	}
	batch.Pending.Discard()
	perm.pending = nil
}

// acceptIssuedBatch finalizes the exact retained batch and deposits its tokens
// in the permission-owned stock. A failed finalization consumes the batch.
func (perm *permission) acceptIssuedBatch(batch *batch, body []byte, check func() error) error {
	defer measurement.Begin(runtimeevent.AdmissionImport).End()

	if perm == nil || batch == nil || perm.pending != batch {
		return errors.New("admission issuance batch owner changed")
	}
	tokens, err := batch.Pending.FinalizeEncoded(body)
	perm.pending = nil
	if err != nil {
		return err
	}
	if check != nil {
		if err := check(); err != nil {
			for _, raw := range tokens {
				clear(raw)
			}
			return err
		}
	}
	if perm.stock == nil {
		perm.stock = make(map[admissiontoken.ClosedTokenContext][][]byte)
	}
	perm.stockMetric.Increase(uint64(len(tokens)))
	for index, token := range tokens {
		challenge := batch.Challenges[index]
		perm.stock[challenge] = append(perm.stock[challenge], token)
	}
	return nil
}

// consumeToken burns one exact stock entry under the holder owner lock
// before verifying its signature. An invalid token is never returned or
// restored.
func (perm *permission) consumeToken(profile admission.AuthorityFacts, now time.Time, hello Presentation, class uint8) ([]byte, admissiontoken.ClosedTokenContext, error) {
	defer measurement.Begin(runtimeevent.AdmissionPresent).End()

	if perm == nil || perm.profile != profile || !perm.HasAccepted() || !perm.accepted.Delegated && !perm.CurrentFor(profile, now) {
		return nil, admissiontoken.ClosedTokenContext{}, TransferFailureAt("permission", errors.New("admission permission is no longer current"))
	}
	challenge, total := perm.available(hello.RecipientNodeID, hello.RecipientDutyGeneration, class, now)
	if int(profile.TokenKeyCount) > len(profile.TokenKeys) {
		return nil, admissiontoken.ClosedTokenContext{}, TransferFailureAt("key-inventory", errors.New("admission token key inventory unavailable"))
	}
	var spki []byte
	for _, key := range profile.TokenKeys[:profile.TokenKeyCount] {
		if key.Class == class && key.WindowStart == challenge.WindowStart {
			if spki != nil {
				return nil, admissiontoken.ClosedTokenContext{}, TransferFailureAt("key-ambiguity", errors.New("admission token key ambiguous"))
			}
			spki = key.SPKI[:]
		}
	}
	keep := 0
	if hello.KeepForward {
		if class != uint8(admission.ForwardClass) {
			return nil, admissiontoken.ClosedTokenContext{}, errors.New("retained Forward requires a Forward presentation")
		}
		keep = 1
	}
	if hello.KeepIssuerControl {
		if class != uint8(admission.ControlClass) || hello.RecipientNodeID != profile.IssuerNodeID {
			return nil, admissiontoken.ClosedTokenContext{}, errors.New("retained issuer Control requires an issuer Control presentation")
		}
		keep = 1
	}
	stock := perm.stock[challenge]
	if len(stock) != 0 && total > keep {
		token := stock[0]
		stock[0] = nil
		if len(stock) == 1 {
			delete(perm.stock, challenge)
		} else {
			perm.stock[challenge] = stock[1:]
		}
		perm.stockMetric.Add(-1)
		if err := admissiontoken.VerifyClosedToken(challenge, spki, token); err != nil {
			clear(token)
			return nil, admissiontoken.ClosedTokenContext{}, TransferFailureAt("verification", err)
		}
		return token, challenge, nil
	}
	if hello.KeepIssuerControl && len(stock) != 0 && total == keep {
		return nil, admissiontoken.ClosedTokenContext{}, TransferFailureAt("stock", ErrRetainedIssuerControl)
	}
	return nil, admissiontoken.ClosedTokenContext{}, TransferFailureAt("stock", errors.New("admission token stock unavailable"))
}
