package prefix

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// JoinChannel retains the exact original parent's physical setup and
// shared framing budget. JOIN owns operation bytes, RESULT and its acquisition;
// Prefix owns opening the authenticated terminal and preparing its framing.
// A retained acquisition keeps this parent's generation alive until cleanup.
type JoinChannel struct {
	joined                      *framing.Session // Set before publishing the exact authenticated JOIN.
	prefix                      *Prefix
	hello                       ardp.Hello
	binding                     [32]byte
	ctx, lifetime               context.Context
	owner                       *framing.Session
	end                         time.Time
	conn                        net.Conn
	parent                      *framing.Lane
	release                     func()
	interruption                prefixSetupInterruption
	parentOnce                  sync.Once
	parentResult, parentCleanup error
	parentJoined                atomic.Bool
	setupOnce                   sync.Once
	setupResult, setupCleanup   error
	setupJoined                 atomic.Bool
}

// Even a failed opening returns its exact partial setup for joined retirement.
// Its caller retains that physical result before completing the acquisition's
// opening, so concurrent Close cannot lose a late setup failure.
func (p *Prefix) openJoinChannel(ctx, caller context.Context, duty network.RetainedDuty, end, setup, first time.Time) (*JoinChannel, error) {
	t := &JoinChannel{prefix: p, ctx: ctx, lifetime: p.ctx, owner: p.interior, end: end}
	var err error
	t.release, err = p.interior.HoldControl()
	if err != nil {
		return t, err
	}
	authority := role.Authority{Current: p.observeOriginal, Duty: duty, Profile: p.config.Leg.Profile}
	member, err := authority.Member()
	if err != nil {
		return t, err
	}
	t.parent, t.interruption, err = p.openRoleLane(ctx, caller, duty, ardp.PurposeDataJoin, end)
	if err != nil {
		return t, err
	}
	t.conn, t.hello, err = p.presentRoleLane(ctx, caller, t.parent, authority, member, ardp.PurposeDataJoin, end, setup, first, false)
	return t, err
}

func (t *JoinChannel) JoinSetupInterruption() bool {
	return t.interruption.join()
}

func (t *JoinChannel) CloseSetup() error {
	t.setupOnce.Do(func() {
		t.JoinSetupInterruption()
		var output error
		if t.conn != nil {
			output = t.conn.Close()
		}
		t.setupResult = errors.Join(output, t.CloseParent())
		t.setupCleanup = t.parentCleanup
		if t.parent == nil {
			// Before acquiring a lower lane, only this directly owned partial
			// connection can have a physical close result. With a lower lane,
			// its joined receipt retains actual output/close failures separately
			// from the complete failed setup outcome above.
			t.setupCleanup = errors.Join(t.setupCleanup, output)
		}
		t.setupJoined.Store(true)
	})
	return t.setupResult
}

// SetupCleanupResult retains only original physical retirement after the setup
// callback, partial connection, lower lane and control return have joined.
// A failed setup or work refusal remains in CloseSetup, not this receipt.
func (t *JoinChannel) SetupCleanupResult() (error, bool) {
	if t == nil || !t.setupJoined.Load() {
		return nil, false
	}
	return t.setupCleanup, true
}

// CloseParent returns only this terminal's original lower lane and control
// hold. Its operation owner calls it after the inner reader, writer and
// authenticated terminal have joined, or after failed setup has joined.
// JOIN never receives a raw parent or a separate capacity return callback.
func (t *JoinChannel) CloseParent() error {
	t.parentOnce.Do(func() {
		if t.parent != nil {
			t.parentResult = t.parent.Close()
			cleanup, complete := t.parent.CleanupResult()
			if !complete {
				cleanup = errors.Join(cleanup, errors.New("original JOIN parent lane cleanup did not join"))
			}
			t.parentCleanup = cleanup
			t.parent.FinishDiscardInput()
		}
		if t.release != nil {
			t.release()
		}
		t.parentJoined.Store(true)
	})
	return t.parentResult
}

// ParentCleanupResult is the exact joined lower lane/control return, not the
// parent Close authority/work outcome or permission for another JOIN.
func (t *JoinChannel) ParentCleanupResult() (error, bool) {
	if t == nil || !t.parentJoined.Load() {
		return nil, false
	}
	return t.parentCleanup, true
}

// ReserveJoinReceive holds the originating prefix's receive offer before JOIN.
func (t *JoinChannel) ReserveJoinReceive() (*framing.JoinReceiveReservation, error) {
	return t.owner.ReserveJoinReceive()
}

// PrepareJoined runs only after JOIN has verified RESULT. Stop and join setup interruption
// before transferring framing; local seal may still emit bounded termination,
// with the original caller and both generations checked at every frame effect.
func (t *JoinChannel) PrepareJoined(check func() error, receive *framing.JoinReceiveReservation, sendCredit uint32) (*framing.Session, *framing.Lane, error) {
	if err := t.conn.SetDeadline(t.end); err != nil {
		return nil, nil, err
	}
	if t.JoinSetupInterruption() {
		return nil, nil, t.ctx.Err()
	}
	if t.prefix != nil && t.prefix.config.PresentTransfer != nil {
		binding, err := role.Binding(t.conn, t.hello)
		if err != nil {
			return nil, nil, err
		}
		t.binding = binding
	}
	joined, lane, err := t.owner.PrepareNegotiatedJoined(t.lifetime, t.conn, t.end,
		admission.ForwardClass.ByteLimit()-role.AdmissionWireBytes-t.hello.PaymentBytes()-2*ardp.HeaderSize-4096-16384, check, receive, sendCredit)
	if err == nil && !t.hello.FirstUntil.IsZero() {
		if err = joined.StartPayment(t.hello.FirstUntil); err != nil {
			return nil, nil, errors.Join(err, joined.Close())
		}
	}
	if err == nil {
		t.joined = joined
	}
	return joined, lane, err
}

// Stream carries only this admitted terminal's ordered role bytes. Its lower
// parent/control hold remain private and return only after joined retirement.
func (t *JoinChannel) Stream() net.Conn { return t.conn }

const joinRefillThreshold = 16 << 20

// TrafficReady reports whether the original low-water check permits work
// without starting funding. Read uses this same policy for CREDIT. Payload
// admission belongs to the writer and checks the wire charge at every level.
func (t *JoinChannel) TrafficReady() bool {
	if t == nil || t.prefix == nil || t.joined == nil || t.hello.Purpose != ardp.PurposeDataJoin {
		return false
	}
	p := t.prefix
	return p.config.HoldRefill == nil || (!t.paymentDue() && p.entry.HasRemaining(joinRefillThreshold) &&
		p.interior.HasRemaining(joinRefillThreshold) && t.joined.HasRemaining(joinRefillThreshold))
}

// FundTraffic replenishes only the original active JOIN or its forwarding
// parents after actual use. The outer parent covers the local interface bytes
// for the nested channels. The receiving roles each admit their own resource.
func (t *JoinChannel) FundTraffic(ctx context.Context) error {
	joined := t.joined
	p := t.prefix
	if p == nil || joined == nil || ctx == nil || t.hello.Purpose != ardp.PurposeDataJoin {
		return errors.New("original JOIN funding unavailable")
	}
	if t.TrafficReady() {
		return nil
	}
	release, err := p.beginFunding(ctx)
	if err != nil {
		return err
	}
	defer release()
	if t.paymentDue() {
		if err := t.renewTime(ctx, framing.MinDeadline(t.end, time.Now().UTC().Truncate(time.Second).Add(p.config.ForwardInterval))); err != nil {
			return err
		}
	}
	if !p.entry.HasRemaining(joinRefillThreshold) || !p.interior.HasRemaining(joinRefillThreshold) {
		if err := p.replenish(ctx, joinRefillThreshold); err != nil {
			return err
		}
	}
	if joined.HasRemaining(joinRefillThreshold) {
		return nil
	}
	if err := p.originalCurrent(nil); err != nil {
		return err
	}
	present := p.config.Present
	if refill := p.config.PresentTransfer; refill != nil {
		present = func(ctx context.Context, hello ardp.Hello) ([]byte, error) {
			return refill(ctx, hello, p)
		}
	}
	return exchangeRefill(joined, ctx, ctx, t.hello, t.binding, present)
}

// The original caller, selection and Work Safety have already bounded end.
// Without a shorter requested payment, retain the full first interval.
func (p *Prefix) firstPayment(end time.Time) time.Time {
	if d := p.config.ForwardInterval; d > 0 {
		first := time.Now().UTC().Truncate(time.Second).Add(d)
		if first.Before(end) {
			return first
		}
	}
	return time.Time{}
}

func (t *JoinChannel) paymentDue() bool {
	d := t.prefix.config.ForwardInterval
	if d == 0 {
		return false
	}
	end := t.joined.PaidUntil()
	return end.Before(t.end) && !time.Now().Add(min(d/2, 120*time.Second)).Before(end)
}

// The Prefix funding turn spans all three receipts. A sibling can already
// have paid either parent. A failed child never rolls that effect back.
func (t *JoinChannel) renewTime(ctx context.Context, until time.Time) error {
	p := t.prefix
	for _, leg := range []struct {
		s       *framing.Session
		h       ardp.Hello
		binding [32]byte
	}{
		{p.entry, p.entryHello, p.entryBinding}, {p.interior, p.interiorHello, p.interiorBinding}, {t.joined, t.hello, t.binding},
	} {
		if err := p.originalCurrent(nil); err != nil {
			return err
		}
		prior := leg.s.PaidUntil()
		if !leg.s.Live() || !time.Now().Before(prior) || until.After(leg.h.Deadline) || leg.binding == [32]byte{} || p.config.PresentTransfer == nil {
			return errors.New("cannot pay outside the original live Forward channel")
		}
		if !until.After(prior) {
			continue
		}
		err := leg.s.ExchangeParent(ctx, ctx, leg.h.Deadline, admission.ForwardClass.ByteLimit(), func(c context.Context) (ardp.Frame, error) {
			raw, err := p.config.PresentTransfer(c, leg.h, p)
			defer clear(raw)
			if err != nil {
				return ardp.Frame{}, err
			}
			return leg.s.PaymentFrame(leg.binding, until, raw, false)
		})
		if err != nil {
			return err
		}
	}
	return p.originalCurrent(nil)
}

// PayThrough holds the same exclusive funding turn as byte replenishment.
// The original HELLO and both paid parents remain independently binding.
func (t *JoinChannel) PayThrough(ctx context.Context, until time.Time) error {
	if t == nil || t.joined == nil || t.prefix == nil || ctx == nil || until.After(t.end) || !time.Now().Before(until) {
		return errors.New("invalid JOIN time coverage")
	}
	release, err := t.prefix.beginFunding(ctx)
	if err != nil {
		return err
	}
	defer release()
	return t.renewTime(ctx, until)
}
