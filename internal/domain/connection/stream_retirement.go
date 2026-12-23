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
	if stream.closing || !stream.editionDeliveryComplete() {
		return
	}
	if err := stream.checkLocked(); err != nil {
		stream.sealRetirementLocked(err)
		return
	}
	if !stream.settled {
		stream.settled = true
		close(stream.settledDone)
		stream.signalLocked()
	}
	// One peer initiates ordered Route closure. Waiting on both sides for the
	// other's CLOSE keeps an otherwise completed transfer until its deadline.
	if stream.owner.role == wire.RoleInitiator && stream.readEOF && !stream.editionRetiring() {
		stream.sealRetirementLocked(nil)
	}
}

func (stream *Stream) watchLifetime() {
	defer close(stream.watcherDone)
	select {
	case <-stream.ctx.Done():
	case <-stream.settledDone:
		timer := time.NewTimer(time.Until(time.Unix(stream.owner.identity.NoNewRecoveryAfter, 0)))
		select {
		case <-stream.ctx.Done():
		case <-timer.C:
			stream.mu.Lock()
			stream.sealRetirementLocked(errors.Join(errTerminalCloseMissing, context.DeadlineExceeded))
			stream.mu.Unlock()
		}
		timer.Stop()
	}
	stream.retire()
}

// A nil cause selects orderly retirement after the current Terminal exchange.
// The first seal denies late effects and fixes the direction of retirement.
func (stream *Stream) sealRetirementLocked(cause error) {
	if stream.closing {
		return
	}
	// The Application, either record actor and the timer can all observe
	// the same deadline first. Attribute it before withdrawing the ledger.
	// A peer-led retirement intentionally has no triggering socket error.
	if stream.service != nil && errors.Is(cause, errRecoveryExhausted) && RecoveryAttachmentCause(cause) == nil {
		if records := stream.records; records != nil && records.retiring {
			cause = recoveryFailure(records.recoveryCause, cause)
		} else {
			cause = recoveryFailure(stream.service.ledger.lossCause(), cause)
		}
	}
	stream.closing = true
	stream.withdrawEditionLocked()
	if stream.failure == nil {
		stream.failure = cause
		if original := context.Cause(stream.ctx); original != nil {
			stream.failure = original
		}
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
		var physical attachmentIO
		if records != nil {
			physical = records.physical
		}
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
		if attachment := physical.initiator; attachment != nil {
			if orderly {
				terminalWork = attachment.close(finishInitiatorTerminal)
			} else {
				terminalWork = attachment.closeFailed()
			}
			if attachment != stream.owner.initiator {
				replacementCleanup = attachment.cleanupErr
			}
		} else if attachment := physical.service; attachment != nil {
			if orderly {
				terminalWork = attachment.Close()
			} else {
				_ = attachment.CloseFailed()
			}
		}
		if orderly {
			if err := physical.decodedPeerClose(); err != nil {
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
		ledgerErr := stream.retireEditionLedgerLocked()
		if orderly {
			stream.failure = terminalWork
		}
		stream.cleanupErr = errors.Join(stream.owner.cleanupErr, replacementCleanup, stream.recoveryCleanup, ledgerErr)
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
	return stream.settled && stream.editionTerminalComplete()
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
