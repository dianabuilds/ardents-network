package prefix

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	issuertransport "github.com/dianabuilds/ardents-network/internal/domain/route/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// IssuerBinding is private delivery provenance for the actual retained opening.
// It is not sent as a path identity and grants no Stock or Admission authority.
type IssuerBinding struct {
	ID, ProfileDigest [32]byte
	Deadline          time.Time
	Bootstrap         bool
}

// IssuerBatch transfers copied request bytes to this operation. Complete owns
// Stock finalization and must enforce check after verification, before deposit.
// The check performs only local original-lifetime checks, without I/O.
type IssuerBatch struct {
	Request  []byte
	Deadline time.Time
	Complete func(payload []byte, exchangeErr error, check func() error) error
}

// Issue retains preparation, transport, physical join and Stock completion
// under one original opening. Prefix retirement cancels and waits for it; a
// replacement generation cannot acquire its response or completion callback.
func (h *SourceHandle) Issue(ctx context.Context, end time.Time, begin func(IssuerBinding) (IssuerBatch, error)) error {
	if err := h.Check(); err != nil {
		return err
	}
	err := h.generation.physical.Issue(ctx, end, begin)
	return errors.Join(err, h.Check())
}

func (p *Prefix) Issue(caller context.Context, end time.Time, begin func(IssuerBinding) (IssuerBatch, error)) (result error) {
	if caller != nil {
		if bound, ok := caller.Deadline(); ok && bound.Before(end) {
			end = bound.UTC().Truncate(time.Second)
		}
	}
	if p == nil || begin == nil || end != end.UTC().Truncate(time.Second) || !time.Now().Before(end) || end.After(p.config.Deadline) || end.After(time.Now().Add(admission.ControlClass.Lifetime())) {
		return errors.New("route issuer original bounds invalid")
	}
	ctx, cancel, opening, err := p.beginTerminalOpening(caller, end)
	if err != nil {
		return err
	}
	defer opening.finish()
	defer cancel()
	callerDone := make(chan struct{})
	stopCaller := context.AfterFunc(caller, func() { defer close(callerDone); cancel() })
	defer func() {
		if !stopCaller() {
			<-callerDone
		}
	}()
	checkLocal := func() error {
		p.lifetimeMu.Lock()
		defer p.lifetimeMu.Unlock()
		if !time.Now().Before(end) {
			return context.DeadlineExceeded
		}
		return errors.Join(p.localCurrent(), caller.Err(), ctx.Err())
	}
	view, err := p.observeOriginal()
	if err = errors.Join(err, checkLocal()); err != nil {
		return err
	}
	duty, err := p.config.Leg.IssuerDuty(view)
	if err != nil {
		return err
	}
	authority := role.Authority{Current: p.observeOriginal, Duty: duty, Profile: p.config.Leg.Profile}
	check := func() error {
		if err := checkLocal(); err != nil {
			return err
		}
		v, err := p.observeOriginal()
		if err != nil {
			return err
		}
		current, err := p.config.Leg.IssuerDuty(v)
		if err != nil || current != duty {
			return errors.Join(errors.New("route original issuer changed"), err)
		}
		return checkLocal()
	}
	if err := check(); err != nil {
		return err
	}
	if p.queues == nil {
		return errors.New("route issuer queue owner absent")
	}
	releaseCopies, err := p.queues.HoldChild(4*(ardp.HeaderSize+ardp.IssuerBodySize) + admission.MaximumBatchTokens*admission.BlindSignatureSize)
	if err != nil {
		return err
	}
	defer releaseCopies()
	batch, err := begin(IssuerBinding{ID: p.entryHello.ChannelNonce, ProfileDigest: p.config.Leg.Profile.Digest, Deadline: end, Bootstrap: p.bootstrap})
	if err != nil {
		return err
	}
	defer clear(batch.Request)
	var payload []byte
	// Complete follows all physical cleanup, while the opening is still held.
	defer func() {
		// Interruption can make a physical read return EOF before its next
		// success-path check. Retain the original caller/generation cause even
		// on failed I/O, and deny Stock deposit before completion sees it.
		result = errors.Join(result, checkLocal())
		if batch.Complete == nil {
			result = errors.Join(result, errors.New("route issuer Stock completion absent"))
			return
		}
		result = errors.Join(result, batch.Complete(payload, result, checkLocal))
		clear(payload)
		if result == nil {
			result = check()
		}
	}()
	if batch.Complete == nil || batch.Deadline.IsZero() || batch.Deadline.After(end) || batch.Deadline != batch.Deadline.UTC().Truncate(time.Second) {
		return errors.New("route issuer batch original bounds invalid")
	}
	end = batch.Deadline
	if err := check(); err != nil {
		return err
	}
	release, err := p.interior.HoldControl()
	if err != nil {
		return err
	}
	defer release()
	lane, interruption, err := p.openRoleLane(ctx, caller, duty, ardp.PurposeIssuer, end)
	if err != nil {
		return err
	}
	defer lane.Finish()
	defer func() { result = errors.Join(result, lane.Close()) }()
	defer interruption.join()
	member, err := authority.Member()
	if err != nil {
		return err
	}
	conn, _, err := p.presentRoleLane(ctx, caller, lane, authority, member, ardp.PurposeIssuer, end, end, p.bootstrap)
	if conn != nil {
		defer func() { result = errors.Join(result, conn.Close()) }()
	}
	if err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	payload, err = issuertransport.Exchange(conn, batch.Request, check)
	if err != nil {
		return err
	}
	// The relay must be able to join the holder-to-Issuer copy independently
	// of the Issuer-to-holder terminal. TLS CloseWrite has already completed
	// and shortened its lower write deadline; restore only the original end.
	if !p.bootstrap {
		if err := lane.SetWriteDeadline(end); err != nil {
			return err
		}
		if err := lane.CloseWrite(); err != nil {
			return err
		}
	}
	if err := requireIssuerLowerEOF(caller, lane); err != nil {
		return err
	}
	if !p.bootstrap {
		if err := lane.WaitPeerRetirement(ctx); err != nil {
			return err
		}
	}
	return check()
}

func requireIssuerLowerEOF(caller context.Context, lane *framing.Lane) error {
	var extra [1]byte
	n, err := lane.Read(extra[:])
	if n == 0 {
		if errors.Is(err, io.EOF) {
			return nil
		}
		// A voluntarily canceled caller can interrupt an empty read. Return
		// that refusal without adding a second failure to the owning refill.
		if caller.Err() == context.Canceled && framing.OnlyCancellation(err, context.Canceled) {
			return err
		}
	}
	return errors.Join(errors.New("route issuer lower peer terminal required"), err)
}
