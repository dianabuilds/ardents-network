package connection

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func (stream *Stream) Done() <-chan endpointstream.Outcome {
	if stream == nil || stream.self != stream {
		return nil
	}
	return stream.outcome
}

// Context retains the original logical cancellation and immutable safety bound.
// It exposes no cancel function or physical/protocol authority.
func (stream *Stream) Context() context.Context {
	if stream == nil || stream.self != stream {
		return nil
	}
	return stream.ctx
}

func (stream *Stream) settleLocked() {
	if stream.closing || !stream.transfer.DeliveryComplete() {
		return
	}
	if err := stream.checkLocked(); err != nil {
		stream.sealRetirementLocked(err)
		return
	}
	if !stream.settled {
		stream.closeCutoff = stream.terminalCloseCutoffLocked()
		stream.settled = true
		close(stream.settledDone)
		stream.signalLocked()
	}
	// One peer initiates ordered Route closure. Waiting on both sides for the
	// other's CLOSE keeps an otherwise completed transfer until its deadline.
	if stream.owner.role == wire.RoleInitiator && stream.readEOF && !stream.records.retiring {
		stream.sealRetirementLocked(nil)
	}
}

func (stream *Stream) watchLifetime() {
	defer close(stream.watcherDone)
	// The original watcher owns both the immutable recovery-independent
	// settlement snapshot and at most one exact retry on an active generation.
	for {
		stream.mu.Lock()
		if stream.ctx.Err() != nil {
			stream.mu.Unlock()
			break
		}
		var wake time.Time
		now := time.Now()
		if stream.settled {
			cutoff := stream.closeCutoff
			if cutoff == 0 {
				cutoff = stream.owner.identity.NoNewRecoveryAfter
			}
			wake = time.Unix(cutoff, 0)
			if !now.Before(wake) {
				stream.sealRetirementLocked(errors.Join(errTerminalCloseMissing, context.DeadlineExceeded))
			}
		} else if end := stream.effectiveEndLocked(); end != 0 {
			wake = time.Unix(end, 0)
			if !now.Before(wake) {
				stream.sealRetirementLocked(context.DeadlineExceeded)
			} else if records := stream.records; records != nil && !records.retiring {
				t := &records.service
				if !t.retryAt.IsZero() {
					if now.Before(t.retryAt) {
						wake = t.retryAt
					} else {
						t.retryAt = time.Time{}
						if !t.repeated && t.offer.Sequence != 0 && t.decision.Sequence == 0 {
							offer := t.offer
							t.output = wire.Record{Offer: &offer}
							t.repeated = true
							stream.notifyLocked(recordWriteReady)
						}
					}
				}
			}
		}
		changed := stream.changeLocked(serviceClockChanged)
		settled := stream.settledDone
		if stream.settled {
			settled = nil
		}
		stream.mu.Unlock()
		var timer *time.Timer
		var tick <-chan time.Time
		if !wake.IsZero() {
			timer = time.NewTimer(time.Until(wake))
			tick = timer.C
		}
		select {
		case <-stream.ctx.Done():
		case <-settled:
		case <-changed:
		case <-tick:
		}
		if timer != nil {
			timer.Stop()
		}
	}
	stream.retire()
}

// A nil cause selects orderly retirement after the current Terminal exchange.
// The first seal denies late effects and fixes the direction of retirement.
func (stream *Stream) sealRetirementLocked(cause error) {
	if stream.closing {
		return
	}
	stream.closing = true
	if stream.failure == nil {
		stream.failure = cause
		if original := context.Cause(stream.ctx); original != nil {
			stream.failure = original
		}
	}
	if stream.recovery != nil {
		stream.recovery.Stop()
	}
	stream.cancel()
	stream.signalLocked()
}

func (stream *Stream) retire() {
	stream.stop.Do(func() {
		stream.mu.Lock()
		stream.sealRetirementLocked(context.Canceled)
		orderly := stream.failure == nil
		records := stream.records
		proposal := stream.publisherProposal
		initiatorProposal := stream.initiatorProposal
		stream.mu.Unlock()
		if proposal != nil {
			_ = proposal.Close()
		}
		if initiatorProposal != nil {
			_ = initiatorProposal.close()
		}
		// Finish this JOIN while its caller remains live. Closing the logical
		// owner first would also cancel the framing reader that observes CLOSE.
		var terminalWork, replacementCleanup error
		if attachment := records.physical.initiator; attachment != nil {
			if orderly {
				terminalWork = attachment.close(finishInitiatorTerminal)
			} else {
				terminalWork = attachment.closeFailed()
			}
			if attachment != stream.owner.initiator {
				replacementCleanup = attachment.cleanupErr
			}
		} else if attachment := records.physical.service; attachment != nil {
			if orderly {
				terminalWork = attachment.Close()
			} else {
				_ = attachment.CloseFailed()
			}
		}
		if orderly {
			if err := records.physical.decodedPeerClose(); err != nil {
				terminalWork = errors.Join(errTerminalCloseMissing, err, terminalWork)
			}
		}
		_ = stream.owner.Close()
		stream.prepareUsers.Wait()
		stream.recoveryUsers.Wait()
		// The original records retain their raw work results after this join.
		// Intentional interruption may return a socket error as well as caller
		// cancellation; it is not a second logical or physical cleanup failure.
		// Physical failures are retained by the exact lower cleanup owners.
		_ = records.join()
		stream.mu.Lock()
		stream.transfer.Retire()
		// An expanded sender and an expanded reader each hold one window.
		if stream.replayReserved {
			stream.replayBudget.release()
		}
		if stream.readAheadReserved {
			stream.readAheadReserved = false
			stream.replayBudget.release()
		}
		if orderly {
			stream.failure = terminalWork
		}
		stream.cleanupErr = errors.Join(stream.owner.cleanupErr, replacementCleanup, stream.recoveryCleanup)
		stream.closeErr = errors.Join(stream.failure, stream.cleanupErr)
		clear(stream.key[:])
		outcome := endpointstream.Outcome{Class: endpointstream.CleanClose}
		if stream.closeErr != nil {
			reason := StreamFailureReason(stream.failure)
			if reason == "" {
				reason = "Service Connection did not complete authenticated Terminal exchange"
				if stream.failure == nil {
					reason = "Service Connection joined cleanup failed"
				}
			}
			outcome = endpointstream.Outcome{Class: endpointstream.IndeterminateFailure, Reason: reason}
		}
		stream.mu.Unlock()
		close(stream.joined)
		stream.outcome <- outcome
		close(stream.outcome)
	})
}

func (stream *Stream) Close() error {
	if stream == nil {
		return nil
	}
	if stream.self != stream {
		return errIntegrity
	}
	stream.Stop()
	stream.retire()
	<-stream.joined
	<-stream.watcherDone
	return stream.closeErr
}

// Joined observes original physical completion. Done publishes the terminal
// result after that completion.
func (stream *Stream) Joined() <-chan struct{} {
	if stream == nil || stream.self != stream {
		return nil
	}
	return stream.joined
}

// JoinedCleanup returns the retained physical cleanup result only after this
// original stream has joined. A logical refusal is not a cleanup failure.
func (stream *Stream) JoinedCleanup() error {
	if stream == nil || stream.self != stream {
		return errIntegrity
	}
	select {
	case <-stream.joined:
		return stream.cleanupErr
	default:
		return errors.New("service Connection physical cleanup has not joined")
	}
}

// Stop synchronously seals local effects without returning physical borrows.
// Close still joins the original actors, callbacks and retained resources.
func (stream *Stream) Stop() {
	if stream == nil || stream.self != stream {
		return
	}
	stream.mu.Lock()
	stream.sealRetirementLocked(context.Canceled)
	stream.mu.Unlock()
}

// Application settlement survives replacement, but the new Attachment must
// renew every Terminal proof before its clean Route close can retire the tail.
// The caller separately checks live authority and that exact child's witness.
func (stream *Stream) terminalTailCompleteLocked() bool {
	return stream.settled && stream.transfer.TerminalComplete()
}

// A clean Route terminal permits only TLS truncation after the authenticated
// exchange is complete. Joined authority, integrity and cleanup errors cannot
// be hidden merely because one of their causes is EOF.
func terminalTruncation(err error, received int) bool {
	if received != 0 {
		return false
	}
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !terminalTruncation(cause, 0) {
				return false
			}
		}
		return true
	}
	return false
}

var (
	errIntegrity            = transfer.ErrIntegrity
	errRecoveryExhausted    = transfer.ErrRecoveryExhausted
	errTerminalCloseMissing = errors.New("could not verify the original JOIN terminal")
)

// StreamFailureReason projects fixed Connection failure categories. It omits
// transport addresses, destinations, authority and detailed child errors.
func StreamFailureReason(err error) string {
	switch {
	case errors.Is(err, errRecoveryExhausted):
		const exhausted = "Service Connection recovery bound reached"
		if cause := RecoveryAttachmentCause(err); cause != nil {
			return exhausted + " after " + attachmentFailureReason(cause)
		}
		return exhausted
	case errors.Is(err, errTerminalCloseMissing):
		return "Service Connection did not verify the original JOIN terminal"
	case errors.Is(err, errIntegrity):
		return "Service Connection rejected an integrity contradiction"
	case errors.Is(err, os.ErrDeadlineExceeded):
		return "Service Connection transport deadline reached"
	case errors.Is(err, context.DeadlineExceeded):
		return "Service Connection lifetime expired"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "Service Connection was truncated"
	default:
		return ""
	}
}

// RecoveryAttachmentCause returns the original Attachment loss in a failed
// recovery. Attempt and cleanup failures do not establish that original cause.
func RecoveryAttachmentCause(err error) error {
	if errors.Is(err, errRecoveryExhausted) {
		if lost, ok := errors.AsType[originalAttachmentFailure](err); ok {
			return lost.cause
		}
	}
	return nil
}

func attachmentFailureReason(err error) string {
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return "the original attachment timed out"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "the original attachment was truncated"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrClosedPipe), errors.Is(err, net.ErrClosed):
		return "the original attachment closed"
	default:
		return "the original attachment failed"
	}
}

type originalAttachmentFailure struct{ cause error }

func (failure originalAttachmentFailure) Error() string {
	return "original Service Connection attachment failed"
}
func (failure originalAttachmentFailure) Unwrap() error { return failure.cause }

func recoveryFailure(cause, outcome error) error {
	if cause == nil {
		return outcome
	}
	return errors.Join(outcome, originalAttachmentFailure{cause: cause})
}

func (stream *Stream) effectiveEndLocked() int64 {
	if stream.owner == nil {
		return 0
	}
	end := stream.owner.identity.WorkSafetyNotAfter
	if stream.records != nil && stream.records.generation == 1 {
		t := &stream.records.service
		end = max(end, min(t.last.Until, t.covered))
	}
	return end
}

// Only a completed Service turn with independently paid coverage can move
// the wait for CLOSE. Recovery always uses the original immutable cutoff.
func (stream *Stream) terminalCloseCutoffLocked() int64 {
	identity := stream.owner.identity
	cutoff := identity.NoNewRecoveryAfter
	if stream.records == nil || cutoff <= 0 || identity.WorkSafetyNotAfter < cutoff {
		return cutoff
	}
	covered := min(stream.records.service.last.Until, stream.records.service.covered)
	if covered <= identity.WorkSafetyNotAfter {
		return cutoff
	}
	if end, ok := stream.ctx.Deadline(); ok {
		covered = min(covered, end.Unix())
	}
	return covered - (identity.WorkSafetyNotAfter - cutoff)
}
