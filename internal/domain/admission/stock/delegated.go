package stock

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

// ObtainPermission gives the authorization session only the public holder key.
// The original preparation owns the private key until verified import or retirement.
func (p *Preparation) ObtainPermission(ctx context.Context, maxima [3]uint32, cold bool, obtain func(context.Context, admission.AuthorityFacts, [32]byte) (admission.Permission, error)) error {
	if p == nil || p.self != p || ctx == nil || obtain == nil || maxima == [3]uint32{} {
		return errors.New("invalid stock authorization")
	}
	o := p.owner
	if err := o.beginUse(); err != nil {
		return err
	}
	defer o.users.Done()
	facts, at, err := o.observeAndLock()
	facts, _, err = o.current(facts, at, err)
	if err != nil || ctx.Err() != nil || p.ctx.Err() != nil || o.preparing != p || p.authorizing || o.active != nil || o.permission.HasPending() || facts.PermissionSignerKey == [32]byte{} || maxima[0] > 32 || maxima[1] > 32 || maxima[2] > 2 || o.role == admission.AllocationUser && maxima[2] != 0 {
		o.mu.Unlock()
		return errors.Join(errors.New("stock authorization unavailable"), err, ctx.Err(), p.ctx.Err())
	}
	original := o.permission
	p.authorizing = true
	o.mu.Unlock()
	defer func() { o.mu.Lock(); p.authorizing = false; o.mu.Unlock() }()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	defer clear(key)
	signed, err := obtain(ctx, facts, [32]byte(public))
	if err != nil {
		return err
	}
	fresh, now, err := o.observeAndLock()
	defer o.mu.Unlock()
	fresh, _, err = o.current(fresh, now, err)
	var batches uint8
	if cold {
		batches = 2
	}
	if err != nil || ctx.Err() != nil || p.ctx.Err() != nil || fresh != facts || o.preparing != p || o.active != nil || o.permission != original || original.HasPending() || signed.BootstrapBatches != batches || signed.Maxima != maxima || signed.HolderKey != [32]byte(public) || admission.VerifyCurrentPermission(signed, fresh, now) != nil {
		return errors.Join(errors.New("signed stock authorization changed"), err, ctx.Err(), p.ctx.Err())
	}
	next := emptyPermission(fresh)
	next.accepted, next.holder = signed, append(ed25519.PrivateKey(nil), key...)
	if original != nil {
		if original.profile == fresh && original.accepted.Delegated {
			next.stock = original.stock
			next.stockMetric = original.stockMetric
			original.stock = nil
			next.pruneExpired(now)
		}
		clearPermission(original)
	}
	o.permission = next
	return nil
}

func (perm *permission) pruneExpired(now time.Time) {
	for ch, entry := range perm.stock {
		if len(entry.Tokens) > 0 && admission.RedeemableCohort(ch.WindowStart, now, ch.ShortCohort) {
			continue
		}
		for _, raw := range entry.Tokens {
			clear(raw)
		}
		perm.stockMetric.Decrease(uint64(len(entry.Tokens)))
		delete(perm.stock, ch)
	}
}
