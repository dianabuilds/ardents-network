package join

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// Config names an already selected public recipient and one fresh opaque
// pair intent. It conveys no Publication, Instance or Application authority.
type Config struct {
	Duty                    network.RetainedDuty
	Secret, Context         [32]byte
	Deadline, SetupDeadline time.Time
	// RetainUntil is the independently covered local OPEN ceiling. Deadline
	// stays the exact first payment and intent for an extended opening.
	RetainUntil time.Time
}

// Join performs exactly one genuine terminal TLS/admission/JOIN exchange. A
// failed exchange consumes this acquisition's attempt; retry cannot reuse its
// channel or silently switch the original Source or Responder.
func (a *Acquisition) Join(ctx context.Context, config Config) (_ *Joined, result error) {
	if a == nil || a.self != a || ctx == nil || config.Secret == [32]byte{} || config.Context == [32]byte{} || !time.Now().Before(config.Deadline) || config.Deadline != config.Deadline.UTC().Truncate(time.Second) || config.Deadline.After(time.Now().Add(admission.ForwardClass.Lifetime())) || !time.Now().Before(config.SetupDeadline) || config.SetupDeadline != config.SetupDeadline.UTC().Truncate(time.Second) || config.SetupDeadline.After(config.Deadline) {
		return nil, errors.New("route JOIN intent bounds invalid")
	}
	hard, first := config.Deadline, time.Time{}
	if !config.RetainUntil.IsZero() {
		hard = config.RetainUntil
		if hard != hard.UTC().Truncate(time.Second) || hard.Before(config.Deadline) || hard.After(time.Now().Add(admission.ForwardClass.Lifetime())) {
			return nil, errors.New("invalid JOIN retention")
		}
		if config.Deadline.Before(hard) {
			first = config.Deadline
		}
	}
	if end, exists := ctx.Deadline(); exists && hard.After(end) {
		return nil, errors.New("route JOIN exceeds caller bound")
	}
	a.mu.Lock()
	if a.closed || a.attempted {
		a.mu.Unlock()
		return nil, errors.New("route JOIN acquisition already used")
	}
	a.attempted = true
	a.opening = make(chan struct{})
	opening := a.opening
	a.mu.Unlock()
	defer close(opening)
	child, cancel := context.WithDeadline(a.ctx, hard)
	callerDone := make(chan struct{})
	stopCaller := context.AfterFunc(ctx, func() { defer close(callerDone); cancel() })
	defer func() {
		if !stopCaller() {
			<-callerDone
		}
		cancel()
	}()
	physicalCheck := func() error {
		if err := errors.Join(ctx.Err(), a.caller.Err()); err != nil {
			return err
		}
		// Prefix freshly verifies the original legs and their exact recipient.
		// Scoped claims also fence that observation with their logical owners.
		if err := a.borrows.CheckRecipient(config.Duty, hard); err != nil {
			return err
		}
		return ctx.Err()
	}
	check := func() error {
		if err := a.checkLocal(); err != nil {
			return err
		}
		// Fence the original acquisition again after the authority observation.
		return errors.Join(physicalCheck(), a.checkLocal())
	}
	if err := check(); err != nil {
		return nil, err
	}
	terminal, side, err := a.borrows.OpenChannel(child, ctx, config.Duty, hard, config.SetupDeadline, first)
	var joined *Joined
	var receive *framing.JoinReceiveReservation
	defer func() {
		callerFailure := ctx.Err()
		terminal.JoinSetupInterruption()
		if result != nil {
			// Cancellation may first surface as a physical I/O failure while
			// opening the terminal or exchanging JOIN frames.
			if callerFailure != nil && !errors.Is(result, callerFailure) {
				result = errors.Join(result, callerFailure)
			}
			result = errors.Join(result, a.cleanupJoin(joined, terminal))
		}
		receive.Release()
	}()
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	receive, err = terminal.ReserveJoinReceive()
	if err != nil {
		return nil, err
	}
	request := ardp.JoinRequest{
		Secret: config.Secret, Context: config.Context, Side: side, Deadline: config.SetupDeadline,
		ReceiveCredit: receive.Credit(),
	}
	if _, err := rand.Read(request.Nonce[:]); err != nil {
		return nil, err
	}
	err = framing.WriteJoinRequest(terminal.Stream(), request)
	clear(request.Secret[:])
	clear(request.Context[:])
	if err != nil {
		return nil, err
	}
	frame, err := ardp.ReadFrame(terminal.Stream())
	if err != nil {
		return nil, err
	}
	grant, err := ardp.DecodeJoinResult(frame.Body, request.Nonce)
	if err != nil || frame.Kind != ardp.KindResult || frame.Lane != 1 || grant.Status != 0 ||
		grant.ReceiveCredit != request.ReceiveCredit {
		return nil, errors.Join(errors.New("route JOIN refused"), err)
	}
	if err := check(); err != nil {
		return nil, err
	}
	session, lane, err := terminal.PrepareJoined(physicalCheck, receive, grant.SendCredit)
	if err != nil {
		return nil, err
	}
	joined = &Joined{fund: terminal.FundTraffic, trafficReady: terminal.TrafficReady, acquisition: a, session: session, lane: lane, parent: terminal, retiring: make(chan struct{}), watcherDone: make(chan struct{}), end: config.Deadline, retention: hard, channel: terminal,
		setupEnd: config.SetupDeadline, side: side, secretDigest: sha256.Sum256(config.Secret[:]), intent: config.Context}
	go joined.watch(ctx)
	session.Start()
	if err := check(); err != nil {
		return nil, err
	}
	if err := a.publish(ctx, joined); err != nil {
		return nil, err
	}
	return joined, nil
}

// cleanupJoin joins setup resources that were never published to a.stream.
// Its result is physical retirement provenance, separate from setup refusal.
func (a *Acquisition) cleanupJoin(joined *Joined, terminal interface {
	CloseSetup() error
	SetupCleanupResult() (error, bool)
}) error {
	var retirement error
	var cleanup error
	if joined != nil {
		retirement = joined.closePhysical()
		cleanup = joined.cleanup
	} else {
		retirement = terminal.CloseSetup()
		var complete bool
		cleanup, complete = terminal.SetupCleanupResult()
		if !complete {
			cleanup = errors.Join(cleanup, errors.New("original JOIN setup cleanup did not join"))
			retirement = errors.Join(retirement, cleanup)
		}
	}
	// Close racing setup waits for opening, which closes only after this
	// original physical result has been retained. Ordinary setup refusal
	// contributes nothing here when its cleanup succeeds.
	a.mu.Lock()
	a.setupRetirement = errors.Join(a.setupRetirement, retirement)
	a.setupCleanup = errors.Join(a.setupCleanup, cleanup)
	a.mu.Unlock()
	return retirement
}
