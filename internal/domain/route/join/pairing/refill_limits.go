//go:build join_limits

package pairing

import (
	"context"
	"errors"

	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

const refillIncrement = 32 << 20

func (s *joinSide) canRefill() bool {
	p := s.pair
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	return !p.sealed && s.refill != nil && s.currentCaller() == nil
}

// Under the pair lock, immediately after charging the whole ADMIT. Consume
// the only callback before allowing another header. The pump stays free to
// process paid traffic while the receiving owner reserves and spends.
func (s *joinSide) beginLimitedRefill(peer *joinSide, token []byte) error {
	p := s.pair
	remaining := s.limit - s.used
	if s.refill == nil || remaining == 0 || remaining > refillIncrement ||
		s.transfer.cover.Protected < initialFloor+21 {
		return errInitialCover
	}
	ctx, cancel := context.WithDeadline(s.ctx, s.hello.Deadline)
	refill := s.refill
	s.refill, s.cancelRefill = nil, cancel
	copyToken := append([]byte(nil), token...)
	p.refills.Go(func() {
		defer cancel()
		defer clear(copyToken)
		err := s.completeLimitedRefill(ctx, peer, refill, remaining, copyToken)
		p.owner.mu.Lock()
		defer p.owner.mu.Unlock()
		s.cancelRefill = nil
		if err != nil && !(p.sealed && framing.OnlyCancellation(err, ctx.Err())) {
			p.refillErr = errors.Join(p.refillErr, err)
			p.sealLocked(err)
		}
	})
	return nil
}

func (s *joinSide) completeLimitedRefill(ctx context.Context, peer *joinSide, refill Refill, remaining uint64, token []byte) error {
	if err := errors.Join(s.current(), peer.current(), ctx.Err()); err != nil {
		return err
	}
	allowance, err := refill(ctx, remaining, token)
	if err := errors.Join(err, s.current(), peer.current(), ctx.Err()); err != nil {
		return err
	}
	p := s.pair
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	if p.sealed {
		return nil
	}
	if err := errors.Join(ctx.Err(), s.currentCaller(), peer.currentCaller()); err != nil {
		return err
	}
	// The returned balance belongs to the ADMIT position, never today's
	// debit counter. Preserve intervening input, output and all holds.
	if allowance != remaining+refillIncrement || s.limit > refillIncrement {
		return errInitialCover
	}
	s.limit += refillIncrement
	for i := range 2 {
		if err := s.transfer.cover.Restore(i, s.limit-s.used, false); err != nil {
			return err
		}
	}
	s.transfer.accepting = true
	s.signalLimits()
	peer.signalLimits()
	return nil
}

// A demand may reach the pair before the ADMIT. Do not treat a still
// deficient holder offer as final shortage. Recheck with the next offer,
// including a smaller funded answer after a local refusal.
func (s *joinSide) restoreDemand(peer *joinSide) error {
	d, other := s.transfer, peer.transfer
	if !d.requested {
		return nil
	}
	target := d.cover.Position[1] + minimumJoinFrame
	in := d.cover.Restore(1, s.limit-s.used, s.cancelRefill == nil && d.sendOffer >= target)
	out := other.cover.Restore(0, peer.limit-peer.used, peer.cancelRefill == nil && other.receiveOffer >= target)
	return errors.Join(in, out)
}
