//go:build join_limits

package pairing

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

const (
	initialFloor      = 16 << 10
	initialControl    = 64 << 10
	initialMaximum    = 2*ardp.InitialJoinEnd + initialControl + initialFloor
	initialResultCost = ardp.HeaderSize + 16384
	initialSetupCost  = role.AdmissionWireBytes + ardp.HeaderSize + 4096 + initialResultCost
)

var errInitialCover = errors.New("initial JOIN pair coverage unavailable")

// InitialCapacity owns one original frame reservation through physical join.
// A premature return request cannot free an active reader or writer.
type InitialCapacity struct {
	self                     *InitialCapacity
	mu                       sync.Mutex
	frames                   *Capacity
	active, taken, returning bool
}

// ReserveInitialCapacity is the local pre-spend test for a class-2 right.
// The receiving owner still verifies, spends and installs the actual right.
func ReserveInitialCapacity(q *framing.Budget, denomination uint64) (*InitialCapacity, error) {
	if denomination != 32<<20 || denomination < initialSetupCost+initialMaximum || initialMaximum > 16<<20 {
		return nil, errInitialCover
	}
	frames, err := ReserveCapacity(q)
	if err != nil {
		return nil, err
	}
	c := &InitialCapacity{frames: frames}
	c.self = c
	return c, nil
}

func (c *InitialCapacity) take() bool {
	if c == nil || c.self != c {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.taken || c.returning {
		return false
	}
	c.taken, c.active = true, true
	return true
}

// Release is idempotent. Refused admission and completed work have the
// same owner. Neither can transfer a used claim to another channel.
func (c *InitialCapacity) Release() {
	if c == nil || c.self != c {
		return
	}
	c.mu.Lock()
	c.returning = true
	active := c.active
	c.mu.Unlock()
	if !active {
		c.frames.Release()
	}
}

func (c *InitialCapacity) joined() {
	c.mu.Lock()
	c.active = false
	release := c.returning
	c.mu.Unlock()
	if release {
		c.frames.Release()
	}
}

// InitialReceipt describes only this side's completed setup. Paired records
// the two-write barrier, never permission to start a relay after retirement.
type InitialReceipt struct {
	Charged uint64
	Paired  bool
}

// ServeInitial starts after the original role admission. It handles only
// the initial pair and retires both connections at the local barrier.
// Receiver.Serve continues to use the serving profile exclusively.
func (o *Pairing) ServeInitial(ctx context.Context, conn net.Conn, hello ardp.Hello, limit uint64, check func() error, capacity *InitialCapacity, interruptIO func() error) (InitialReceipt, error) {
	return o.serveLimits(ctx, conn, hello, limit, check, capacity, interruptIO, false, nil)
}

// ServeLimited keeps the original pair alive through data retirement.
// Its optional single Refill is bound by the receiving owner to this exact
// admitted stream. That owner retains reservations through physical return.
func (o *Pairing) ServeLimited(ctx context.Context, conn net.Conn, hello ardp.Hello, limit uint64, check func() error, capacity *InitialCapacity, interruptIO func() error, refill Refill) (uint64, error) {
	receipt, err := o.serveLimits(ctx, conn, hello, limit, check, capacity, interruptIO, true, refill)
	return receipt.Charged, err
}

func (o *Pairing) serveLimits(ctx context.Context, conn net.Conn, hello ardp.Hello, limit uint64, check func() error, capacity *InitialCapacity, interruptIO func() error, relay bool, refill Refill) (InitialReceipt, error) {
	if o == nil || ctx == nil || conn == nil || hello.Purpose != ardp.PurposeDataJoin || hello.ProfileDigest == [32]byte{} ||
		check == nil || limit < initialSetupCost+initialFloor || limit > 32<<20 || !capacity.take() {
		return InitialReceipt{}, errInitialCover
	}
	defer capacity.joined()
	s := &joinSide{ctx: ctx, conn: conn, hello: hello, limit: limit, used: role.AdmissionWireBytes, check: check, interruptIO: interruptIO, refill: refill}
	s.initial = true
	if relay {
		s.transfer = &limitRelay{wake: make(chan struct{}, 1)}
	}
	err := o.serve(s, capacity.frames)
	return InitialReceipt{Charged: s.used, Paired: s.barrier}, err
}

// Protected by the original Pairing lock once attached. The maximum is
// an admission check. Only the unspent part of setup remains live.
type resultSetup struct {
	initial, barrier    bool
	transfer            *limitRelay
	ends                [2]uint64
	protected, selected uint64
}

func (r resultSetup) compatible(other resultSetup) bool {
	return r.initial == other.initial && (r.transfer == nil) == (other.transfer == nil)
}

func (r resultSetup) limited() bool { return r.initial }

// Sealing the pair stops causal slot reuse. A late physical return cannot
// release an obligation admitted before the seal.
func (r resultSetup) sealLimits() {
	if r.transfer != nil {
		r.transfer.cover.Seal()
	}
}

func (r resultSetup) decodeRequest(body []byte) (ardp.JoinRequest, error) {
	if r.initial {
		return ardp.DecodeInitialJoinRequest(body)
	}
	return ardp.DecodeJoinRequest(body)
}

func (s *joinSide) refusalBody() ([]byte, error) {
	if s.initial {
		return ardp.EncodeInitialJoinResult(s.request.Nonce, false)
	}
	return ardp.EncodeJoinResult(s.request.Nonce, ardp.JoinResult{Status: 1})
}

func (p *joinPair) runResults(sides [2]*joinSide, setup time.Time, timer *time.Timer) {
	if !sides[0].initial {
		p.runCreditResults(sides, setup, timer)
		return
	}
	// The second request can have an earlier setup deadline.
	timer.Reset(time.Until(setup))
	// Fix both physical horizons before either output can start.
	for _, s := range sides {
		if err := s.deadline(setup, false); err != nil {
			p.stop(err)
			return
		}
	}
	for _, s := range sides {
		if err := s.current(); err != nil {
			p.stop(err)
			return
		}
	}
	funded, err := p.reserveResults()
	if err != nil {
		p.stop(err)
		return
	}
	done := make(chan error, 2)
	for _, s := range sides {
		go func() { done <- p.writeInitial(s, funded) }()
	}
	for remaining := 2; remaining > 0; {
		select {
		case err := <-done:
			remaining--
			if err != nil {
				p.stop(err)
			}
		case <-timer.C:
			p.stop(context.DeadlineExceeded)
		}
	}
	p.owner.mu.Lock()
	sealed := p.sealed
	p.owner.mu.Unlock()
	if sealed {
		return
	}
	if !funded {
		p.stop(errInitialCover)
		return
	}
	for _, s := range sides {
		if err := s.current(); err != nil {
			p.stop(err)
			return
		}
	}
	p.owner.mu.Lock()
	if err = p.setupLiveLocked(); err == nil {
		for _, s := range sides {
			s.barrier = true
		}
	}
	p.owner.mu.Unlock()
	if err != nil {
		p.stop(err)
		return
	}
	if sides[0].transfer != nil {
		timer.Stop()
		p.relayLimits(sides)
	}
}

func (p *joinPair) setupLiveLocked() error {
	if p.sealed {
		return &joinPairSealed{}
	}
	if !time.Now().Before(p.setup) {
		return context.DeadlineExceeded
	}
	for _, s := range p.sides {
		if err := s.currentCaller(); err != nil {
			return err
		}
	}
	return nil
}

// Both or neither. Each account funds its own ingress and the other
// side's egress, with setup and termination protected independently.
func (p *joinPair) reserveResults() (bool, error) {
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	if err := p.setupLiveLocked(); err != nil {
		return false, err
	}
	funded := true
	for _, s := range p.sides {
		if s.used > s.limit || s.limit-s.used < initialFloor+initialResultCost {
			return false, errInitialCover
		}
		if s.limit-s.used < initialMaximum {
			funded = false
		}
	}
	for _, s := range p.sides {
		s.protected = initialFloor
		if funded {
			s.ends = [2]uint64{ardp.InitialJoinEnd, ardp.InitialJoinEnd}
			s.protected += initialControl - initialSetupCost
		}
		s.selected = initialResultCost
	}
	return funded, nil
}

// This is the sole writer on its side before the barrier. A selection
// converts to a debit immediately before the physical call. Never roll
// back an ambiguous or partial write, even if the opposite side failed.
func (p *joinPair) writeInitial(s *joinSide, funded bool) error {
	body, err := ardp.EncodeInitialJoinResult(s.request.Nonce, funded)
	if err != nil {
		return err
	}
	defer clear(body)
	if err := s.current(); err != nil {
		return err
	}
	p.owner.mu.Lock()
	err = p.setupLiveLocked()
	if err == nil {
		for _, side := range p.sides {
			held := side.ends[0] + side.ends[1] + side.protected + side.selected
			if side.used > side.limit || held > side.limit-side.used {
				err = errInitialCover
				break
			}
		}
	}
	if err == nil {
		s.used += s.selected
		s.selected = 0
		s.activeKind = ardp.KindResult
	}
	p.owner.mu.Unlock()
	if err != nil {
		return err
	}
	out := framing.WriteFrame(s.conn, ardp.Frame{Kind: ardp.KindResult, Lane: 1, Body: body})
	p.owner.mu.Lock()
	s.activeKind = 0
	if out.Unstarted() {
		// Restore the original selection until both physical owners join.
		s.used -= initialResultCost
		s.selected = initialResultCost
	}
	s.physicalErr = errors.Join(s.physicalErr, out.PhysicalFailure())
	p.owner.mu.Unlock()
	if err := out.Err(); err != nil {
		return err
	}
	return s.current()
}

func (r *resultSetup) releaseResults() {
	r.transfer = nil
	r.ends = [2]uint64{}
	r.protected, r.selected = 0, 0
}
