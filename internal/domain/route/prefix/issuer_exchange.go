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
	// RequestBuffer is writable only during begin. Do not retain it.
	RequestBuffer []byte
}

// IssuerBatch reports the bytes written to RequestBuffer. Complete owns
// Stock finalization and must enforce check after verification, before deposit.
// The payload is borrowed only for the duration of Complete. The check
// performs only local original-lifetime checks, without I/O.
type IssuerBatch struct {
	RequestSize int
	Deadline    time.Time
	// Present optionally supplies the local Stock presentation for this exchange.
	Present  role.Presentation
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
	return p.exchangePermissionOrBatch(caller, end, ardp.PurposeIssuer, begin, nil)
}

// The holder reuses the request frame for RESULT. Outcome checking and
// Stock verification decode signatures successively. Authorization retains
// its independent copy allowance and never borrows this frame.
func holderCopyBytes(purpose ardp.Purpose) uint64 {
	const signatures = admission.MaximumBatchTokens * admission.BlindSignatureSize
	if purpose == ardp.PurposeIssuer {
		return uint64(len(ardp.IssuerFrame{})) + signatures
	}
	return 4*(ardp.HeaderSize+ardp.IssuerBodySize) + signatures
}

func (p *Prefix) exchangePermissionOrBatch(caller context.Context, end time.Time, purpose ardp.Purpose, begin func(IssuerBinding) (IssuerBatch, error), proof role.PermissionProof) (result error) {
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
	selectDuty := p.config.Leg.IssuerDuty
	if purpose == ardp.PurposeAuthorization {
		selectDuty = p.config.Leg.AuthorizationDuty
	}
	duty, err := selectDuty(view)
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
		current, err := selectDuty(v)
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
	releaseCopies, err := p.queues.HoldChild(holderCopyBytes(purpose))
	if err != nil {
		return err
	}
	defer releaseCopies()
	binding := IssuerBinding{ID: p.entryHello.ChannelNonce, ProfileDigest: p.config.Leg.Profile.Digest, Deadline: end, Bootstrap: p.bootstrap}
	var frame *ardp.IssuerFrame
	if purpose == ardp.PurposeIssuer {
		frame = new(ardp.IssuerFrame)
		defer clear(frame[:])
		binding.RequestBuffer = frame.RequestBuffer()
	}
	batch, err := begin(binding)
	if err != nil {
		return err
	}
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
	lane, interruption, err := p.openRoleLane(ctx, caller, duty, purpose, end)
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
	conn, hello, err := p.presentRoleLane(ctx, caller, lane, authority, member, purpose, end, end, p.bootstrap, batch.Present)
	if conn != nil {
		defer func() { result = errors.Join(result, conn.Close()) }()
	}
	if err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	if purpose == ardp.PurposeAuthorization {
		payload, err = role.RequestPermission(conn, hello, proof, check)
	} else {
		payload, err = issuertransport.Exchange(conn, frame, batch.RequestSize, check)
	}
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
	var extra [1]byte
	if n, err := lane.Read(extra[:]); n != 0 || !errors.Is(err, io.EOF) {
		// An empty read stopped by the original caller retains its
		// cancellation without adding a second failure to the owning refill.
		if n == 0 && caller.Err() == context.Canceled && framing.OnlyCancellation(err, context.Canceled) {
			return err
		}
		return errors.Join(errors.New("route issuer lower peer terminal required"), err)
	}
	if !p.bootstrap {
		if err := lane.WaitPeerRetirement(ctx); err != nil {
			return err
		}
	}
	return check()
}
