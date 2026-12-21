package prefix

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// JoinChannel retains the exact original parent's physical setup and
// shared framing budget. JOIN owns operation bytes, RESULT and its acquisition;
// Prefix owns opening the authenticated terminal and preparing its framing.
// A retained acquisition keeps this parent's generation alive until cleanup.
type JoinChannel struct {
	joinPreparation
	prefix                      *Prefix
	hello                       ardp.Hello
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
	joined, lane, err := t.owner.PrepareNegotiatedJoined(t.lifetime, t.conn, t.end,
		admission.ForwardClass.ByteLimit()-role.AdmissionWireBytes-2*ardp.HeaderSize-4096-16384, check, receive, sendCredit)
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
	if t == nil || t.prefix == nil || (t.joined == nil && !t.limitedJoin()) || t.hello.Purpose != ardp.PurposeDataJoin {
		return false
	}
	p := t.prefix
	ready := p.entry.HasRemaining(joinRefillThreshold) && p.interior.HasRemaining(joinRefillThreshold)
	if t.joined != nil {
		ready = ready && t.joined.HasRemaining(joinRefillThreshold)
	}
	return p.config.HoldRefill == nil || ready
}

// FundTraffic replenishes only the original active JOIN or its forwarding
// parents after actual use. The outer parent covers the local interface bytes
// for the nested channels. The receiving roles each admit their own resource.
// The isolated limited JOIN replenishes its own dedicated account internally;
// this path keeps its enclosing Entry and Interior parents funded.
func (t *JoinChannel) FundTraffic(ctx context.Context) error {
	joined := t.joined
	p := t.prefix
	if p == nil || joined == nil && !t.limitedJoin() || ctx == nil || t.hello.Purpose != ardp.PurposeDataJoin {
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
	if !p.entry.HasRemaining(joinRefillThreshold) || !p.interior.HasRemaining(joinRefillThreshold) {
		if err := p.replenish(ctx, joinRefillThreshold); err != nil {
			return err
		}
	}
	if joined == nil || joined.HasRemaining(joinRefillThreshold) {
		return nil
	}
	if err := p.originalCurrent(nil); err != nil {
		return err
	}
	return exchangeRefill(joined, ctx, ctx, t.hello, p.config.Present)
}
