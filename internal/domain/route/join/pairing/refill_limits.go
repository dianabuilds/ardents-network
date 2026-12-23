package pairing

import (
	"context"
	"crypto/sha256"
	"errors"
	"math"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

const (
	refillIncrement    = 32 << 20
	refillTokenHistory = 16
)

var errRefillTokenReplay = errors.New("route JOIN refill token replay")

func (s *joinSide) canRefill() bool {
	p := s.pair
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	return !p.sealed && s.refill != nil && s.cancelRefill == nil && s.currentCaller() == nil
}

// Under the pair lock, immediately after charging the whole ADMIT. One live
// attempt owns cancelRefill until its ACCEPT physically completes. The pump
// stays free to process paid traffic while the receiving owner spends.
func (s *joinSide) beginLimitedRefill(peer *joinSide, token []byte) error {
	p := s.pair
	if s.refill == nil || s.cancelRefill != nil || s.limit < s.used ||
		s.transfer.cover.Protected < initialFloor+21 {
		return errInitialCover
	}
	remaining := s.limit - s.used
	if remaining == 0 || remaining > refillIncrement {
		return errInitialCover
	}
	if s.transfer.seenRefillToken(token) {
		return errRefillTokenReplay
	}
	ctx, cancel := context.WithDeadline(s.ctx, s.hello.Deadline)
	refill := s.refill
	s.cancelRefill = cancel
	s.transfer.rememberRefillToken(token)
	copyToken := append([]byte(nil), token...)
	p.refills.Go(func() {
		defer cancel()
		defer clear(copyToken)
		err := s.completeLimitedRefill(ctx, peer, refill, remaining, copyToken)
		p.owner.mu.Lock()
		defer p.owner.mu.Unlock()
		if err != nil || p.sealed {
			s.cancelRefill = nil
		}
		if err != nil && !(p.sealed && framing.OnlyCancellation(err, ctx.Err())) {
			p.refillErr = errors.Join(p.refillErr, err)
			p.sealLocked(err)
		}
	})
	return nil
}

// Keep a fixed-size token-digest history under the pair lock. Durable
// single-use presentation remains with the receiving Admission owner; this
// local profile refuses an exact replay before another spend attempt.
func (d *limitRelay) seenRefillToken(token []byte) bool {
	digest := sha256.Sum256(token)
	for i := range int(d.refillCount) {
		if d.refillTokens[i] == digest {
			return true
		}
	}
	return false
}

func (d *limitRelay) rememberRefillToken(token []byte) {
	digest := sha256.Sum256(token)
	d.refillTokens[d.refillNext] = digest
	d.refillNext = (d.refillNext + 1) % refillTokenHistory
	if d.refillCount < refillTokenHistory {
		d.refillCount++
	}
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
	// The old remainder is positive and at most 32 MiB; one increment
	// leaves a resulting balance of at most 64 MiB.
	if allowance != remaining+refillIncrement || s.limit < s.used ||
		s.limit > math.MaxUint64-refillIncrement || s.limit-s.used > refillIncrement {
		return errInitialCover
	}
	newLimit := s.limit + refillIncrement
	oldEnd := s.transfer.cover.End
	for i := range 2 {
		if err := s.transfer.cover.Restore(i, newLimit-s.used, false); err != nil {
			s.transfer.cover.End = oldEnd
			return errInitialCover
		}
	}
	s.limit = newLimit
	// Leave this ADMIT charged. The original writer still debits the
	// matching ACCEPT when it enters physical output.
	s.transfer.cover.Protected = initialFloor + initialControl - initialSetupCost - (ardp.HeaderSize + 355)
	s.transfer.accepting = true
	s.signalLimits(peer)
	peer.signalLimits(s)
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
