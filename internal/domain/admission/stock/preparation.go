package stock

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
)

// Preparation excludes unrelated issuance across one original stock/opening
// sequence. It grants no permission, transport, token or worker authority.
type Preparation struct {
	authorizing bool
	self        *Preparation
	owner       *Owner
	ctx         context.Context
}

func (o *Owner) Prepare(ctx context.Context) (*Preparation, error) {
	if o == nil || ctx == nil || ctx.Err() != nil {
		return nil, errors.New("stock preparation unavailable")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || o.failure != nil || o.preparing != nil || o.active != nil {
		return nil, errors.New("stock preparation unavailable")
	}
	// Request and preparation exclude each other. A retained but unsigned
	// request must be able to adopt its response before another opening.
	if o.permission != nil && !o.permission.HasAccepted() {
		return nil, errors.New("stock preparation requires the retained permission")
	}
	p := &Preparation{owner: o, ctx: ctx}
	p.self = p
	o.preparing = p
	return p, nil
}

func (p *Preparation) Begin(intent IssuanceIntent) (Attempt, error) {
	if p == nil || p.self != p || p.owner == nil {
		return Attempt{}, errors.New("original stock preparation unavailable")
	}
	return p.owner.begin(intent, p)
}

// DiscardJoinedBootstrapBatch erases a pending batch for the exact Bootstrap
// opening that composition has already joined. It does not return any rights.
func (p *Preparation) DiscardJoinedBootstrapBatch(binding ExchangeBinding) error {
	if p == nil || p.self != p || p.owner == nil || binding.ID == [32]byte{} || binding.ProfileDigest == [32]byte{} {
		return errors.New("original stock bootstrap retirement unavailable")
	}
	o := p.owner
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.preparing != p || o.permission == nil {
		return nil
	}
	if o.active != nil || p.authorizing {
		return errors.New("original stock exchange has not joined")
	}
	if pending := o.permission.pending; pending != nil && pending.Bootstrap && pending.Selection == binding {
		o.permission.discardPendingBatch(pending)
	}
	return nil
}

// Missing returns only the ordered deficit for these requested challenges.
// The fresh observation is outside stock state; Begin/Take still independently
// validate current authority and irreversible effects.
func (p *Preparation) Missing(challenges []token.ClosedTokenContext) ([]token.ClosedTokenContext, error) {
	if p == nil || p.self != p || p.owner == nil || len(challenges) == 0 || len(challenges) > admission.MaximumBatchTokens {
		return nil, errors.New("stock preparation unavailable")
	}
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	o := p.owner
	if err := o.beginUse(); err != nil {
		return nil, err
	}
	defer o.users.Done()
	profile, now, err := o.observeAndLock()
	defer o.mu.Unlock()
	if err != nil || profile.ValidateAt(now) != nil {
		return nil, errors.Join(errors.New("stock authority unavailable"), err)
	}
	if o.closed || o.failure != nil || o.preparing != p || now.Before(o.floor) || (o.permission == nil || !o.permission.HasAccepted() || o.permission.profile != profile || (!o.permission.accepted.Delegated && !o.permission.CurrentFor(profile, now))) {
		return nil, errors.Join(errors.New("original stock preparation retired"), p.ctx.Err())
	}
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	o.floor = now
	requested := make(map[token.ClosedTokenContext]int)
	var missing []token.ClosedTokenContext
	for _, challenge := range challenges {
		if challenge.NetworkID != profile.NetworkID || challenge.ProfileDigest != profile.Digest || challenge.IssuerNodeID != profile.IssuerNodeID ||
			challenge.ReceiverNodeID == [32]byte{} || challenge.ReceiverDutyGeneration == 0 || challenge.Class < 1 || challenge.Class > 3 ||
			challenge.ShortCohort != o.permission.accepted.Delegated || challenge.WindowStart != admission.IssuingCohort(profile.NotBefore, now, challenge.ShortCohort) {
			return nil, errors.New("stock challenge binding unavailable")
		}
		requested[challenge]++
		if requested[challenge] > o.permission.StockCountForDuty(challenge.ProfileDigest, challenge.ReceiverNodeID, challenge.ReceiverDutyGeneration, challenge.Class, now) {
			missing = append(missing, challenge)
		}
	}
	return missing, nil
}

// Close returns only coordination after the caller's original exchange joins.
// It never cancels/completes an in-flight batch or refunds its quota.
func (p *Preparation) Close() error {
	if p == nil {
		return nil
	}
	if p.self != p || p.owner == nil {
		return errors.New("original stock preparation unavailable")
	}
	o := p.owner
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.preparing != p {
		return nil
	}
	if o.active != nil || p.authorizing {
		return errors.New("original stock exchange has not joined")
	}
	o.preparing = nil
	return nil
}

// CanIssue reobserves the original grant before requesting more blind signatures.
func (p *Preparation) CanIssue(need [3]uint32) (bool, error) {
	if p == nil || p.self != p || p.owner == nil {
		return false, errors.New("original stock preparation unavailable")
	}
	o := p.owner
	if err := o.beginUse(); err != nil {
		return false, err
	}
	defer o.users.Done()
	facts, now, err := o.observeAndLock()
	defer o.mu.Unlock()
	facts, now, err = o.current(facts, now, err)
	if err != nil || o.preparing != p || p.authorizing || p.ctx.Err() != nil {
		return false, errors.Join(errors.New("stock preparation retired"), err, p.ctx.Err())
	}
	if !o.permission.CurrentFor(facts, now) {
		return false, nil
	}
	for i, n := range need {
		if n > o.permission.Remaining(uint8(i+1)) {
			return false, nil
		}
	}
	return true, nil
}
