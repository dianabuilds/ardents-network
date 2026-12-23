package connection

import (
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
)

// Stream.mu admits one original interruption/join and clock for both physical
// actors, including simultaneous losses and peer proposals before local loss.
func (stream *Stream) startRecoveryLocked(records *attachmentRecords, cause error) error {
	if stream.records != records || records.generation != stream.editionGenerationLocked() || (stream.publisherRoute == nil && stream.initiatorRoute == nil) {
		return errIntegrity
	}
	if err := stream.checkLocked(); err != nil {
		return err
	}
	if records.retiring {
		return nil
	}
	if err := stream.editionBeginRecoveryLocked(records.generation, cause); err != nil {
		return err
	}
	records.recoveryCause = cause
	records.retiring = true
	// Deferred bytes were never acknowledged. The peer replays them, so the
	// retiring Attachment's undelivered range must not enter the ledgers.
	stream.editionDropReceivePendingLocked()
	deadline := stream.editionRecoveryDeadlineLocked()
	stream.recoveryUsers.Add(1)
	stream.signalLocked()
	go stream.joinFailedAttachment(records, deadline)
	if stream.initiatorRoute != nil {
		stream.recoveryUsers.Add(1)
		go stream.recoverInitiator(records)
	}
	return nil
}

// beginRecoveryEpisodeLocked applies the original recovery bounds after the
// caller verifies the live Attachment and before it starts joining that child.
func (stream *Stream) beginRecoveryEpisodeLocked(generation uint64, cause error) error {
	now := time.Now()
	if stream.recovery == nil {
		cutoff := time.Unix(stream.owner.identity.NoNewRecoveryAfter, 0)
		if !now.Before(cutoff) {
			return recoveryFailure(cause, errRecoveryExhausted)
		}
		var err error
		stream.recovery, err = transfer.NewRecoveryEpisode(generation, stream.lastProgress, cutoff)
		if err != nil {
			return err
		}
	}
	err := stream.recovery.Start(generation, now)
	if errors.Is(err, errRecoveryExhausted) {
		return recoveryFailure(cause, err)
	}
	return err
}

func (stream *Stream) joinFailedAttachment(records *attachmentRecords, deadline time.Time) {
	defer stream.recoveryUsers.Done()
	go func() {
		var work, physical error
		if records.physical.initiator != nil {
			work = records.physical.initiator.closeFailed()
			physical = records.physical.initiator.cleanupErr
		} else {
			work = records.physical.service.CloseFailed()
			var joined bool
			physical, joined = records.physical.service.CleanupResult()
			if !joined {
				physical = errors.Join(physical, errIntegrity)
			}
		}
		work = errors.Join(work, records.join())
		stream.owner.operation.RetainCleanup(physical)
		stream.mu.Lock()
		if stream.recoveryLoss == nil {
			stream.recoveryLoss = work
		}
		stream.recoveryCleanup = errors.Join(stream.recoveryCleanup, physical)
		close(records.retired)
		stream.mu.Unlock()
	}()
	// A bound expires independently of a blocked physical join. Deny logical
	// effects on time, but retain the actor until that exact join really returns.
	defer func() { <-records.retired }()
	stream.waitRecoveryBound(records, deadline, records.replaced, records.recoveryCause)
}

// An installed Reader still awaits peer confirmation. If both physical
// actors are blocked in I/O, neither a parked call nor an actor can be relied
// upon to observe expiry. Keep the original deadline across that gap.
func (stream *Stream) watchConfirmationLocked(service *limitedService) {
	s := service.ledger
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.flow.AwaitingConfirmation() {
		return
	}
	deadline, cause := s.episode.Deadline(), s.loss
	done := s.confirmation.subscribe()
	stream.recoveryUsers.Go(func() {
		stream.waitRecoveryBound(service.attachmentRecords, deadline, done, cause)
	})
}

// The timer can race a successful handoff or an acknowledged generation.
// Recheck its exact completion under the same lock as the handoff.
func (stream *Stream) waitRecoveryBound(records *attachmentRecords, deadline time.Time, done <-chan struct{}, cause error) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-stream.ctx.Done():
	case <-done:
	case <-timer.C:
		stream.mu.Lock()
		defer stream.mu.Unlock()
		if stream.records != records || stream.closing {
			return
		}
		select {
		case <-done:
			return
		default:
			if service := stream.service; service != nil {
				service.ledger.seal(errRecoveryExhausted)
			}
			stream.sealRetirementLocked(recoveryFailure(cause, errRecoveryExhausted))
		}
	}
}

// Both authenticated proposals reach this point only after joining the
// previous generation and committing the original ledger and authority.
func (stream *Stream) replaceRecordsLocked(previous, next *attachmentRecords) {
	stream.records = next
	close(previous.replaced)
	stream.signalLocked()
	stream.editionStartRecordsLocked(next)
}

func (proposal *initiatorReplacement) commit() (result error) {
	<-proposal.prepared
	defer func() {
		if result != nil {
			result = errors.Join(result, proposal.close())
		}
	}()
	proposal.joinSetup()
	if err := errors.Join(proposal.check(), proposal.attachment.binding.check(true), proposal.attachment.check()); err != nil {
		return err
	}
	stream := proposal.stream
	source := stream.initiatorRoute
	return proposal.sourceHandle.Commit(func(checkOriginal func() error) error {
		stream.mu.Lock()
		defer stream.mu.Unlock()
		source.mu.Lock()
		defer source.mu.Unlock()
		if proposal.closed || proposal.transferred || proposal.failure != nil || stream.initiatorProposal != proposal ||
			stream.records != proposal.previous || !stream.editionRecoveryOwnsLocked(proposal.ticket) ||
			stream.closing || stream.ctx.Err() != nil || source.owner != stream.owner || source.stream != stream ||
			proposal.attachment.binding.revision < stream.recipientRevision || !stream.editionCanReplaceLocked() {
			return errIntegrity
		}
		select {
		case <-proposal.previous.retired:
		default:
			return errIntegrity
		}
		now := time.Now()
		if !now.Before(proposal.ticket.Deadline()) || !now.Before(proposal.attachment.binding.expires) || !now.Before(proposal.attachment.binding.recipientEnd) {
			return errRecoveryExhausted
		}
		if err := errors.Join(checkOriginal(), source.localLocked(), proposal.ctx.Err(), stream.owner.context().Err()); err != nil {
			return err
		}
		if err := stream.owner.checkLogicalCommit(); err != nil {
			return err
		}
		proposal.attachment.mu.Lock()
		attachmentErr := proposal.attachment.checkLocked()
		proposal.attachment.mu.Unlock()
		if attachmentErr != nil {
			return attachmentErr
		}
		if err := stream.editionInstallReplacementLocked(proposal.ticket, proposal.peer, nil); err != nil {
			return err
		}
		stream.recipientRevision = proposal.attachment.binding.revision
		// Logical provenance stays with the immutable original authentication;
		// the new record owner retains this exact physical child through Close.
		next := newAttachmentRecords(proposal.ticket.Generation(), attachmentIO{owner: stream.owner, initiator: proposal.attachment, context: proposal.attachment.binding.attachment})
		stream.initiatorProposal = nil
		proposal.closed, proposal.transferred = true, true
		proposal.cancel()
		stream.replaceRecordsLocked(proposal.previous, next)
		return nil
	})
}

// Commit transfers only this completed original-key proposal, after both old
// actors and setup callbacks have joined. It atomically advances all logical
// ledgers, preserving accepted byte counters and starting the replay writer
// immediately; it never opens another Application request or grants authority.
func (proposal *PublisherReplacement) Commit() (result error) {
	if proposal == nil || proposal.self != proposal || proposal.stream == nil || proposal.prepared == nil {
		return errIntegrity
	}
	proposal.commitMu.Lock()
	defer proposal.commitMu.Unlock()
	<-proposal.prepared
	stream := proposal.stream
	stream.mu.Lock()
	accepted := proposal.transferred
	stream.mu.Unlock()
	if accepted {
		return nil // Retained original transfer, never a second permission.
	}
	defer func() {
		if result != nil {
			result = errors.Join(result, proposal.Close())
		}
	}()
	proposal.joinSetup()
	// Observe the original Instance/native authority before taking the
	// logical state lock; the local gate below rechecks seals and identity.
	if err := stream.owner.checkLogical(); err != nil {
		return err
	}
	stream.mu.Lock()
	if err := proposal.checkCommitStateLocked(); err != nil {
		stream.mu.Unlock()
		return err
	}
	stream.mu.Unlock()
	if _, _, err := proposal.opening.Request(proposal.ctx); err != nil {
		return err
	}
	if err := proposal.service.TransferReplacement(proposal.ctx); err != nil {
		return err
	}
	if err := stream.publisherRoute.check(stream.owner); err != nil {
		return err
	}
	if err := proposal.service.CheckIdentity(stream.owner.identity, stream.owner.logical, proposal.attachment); err != nil {
		return err
	}
	return proposal.route.commit(func(checkOriginal func() error) error {
		stream.mu.Lock()
		defer stream.mu.Unlock()
		if err := errors.Join(checkOriginal(), proposal.checkCommitStateLocked(), proposal.service.CheckReplacementCommit(proposal.ctx)); err != nil {
			return err
		}
		// Prepare all next state without trimming the live replay allocation.
		// None of the three ledger transitions can leave a partial generation.
		if err := stream.editionInstallReplacementLocked(proposal.ticket, proposal.peer, proposal.readerACK); err != nil {
			return err
		}
		stream.recipientRevision = proposal.revision
		next := newAttachmentRecords(proposal.ticket.Generation(), attachmentIO{owner: stream.owner, service: proposal.service, context: proposal.attachment})
		stream.publisherProposal = nil
		proposal.transferred, proposal.closed = true, true
		proposal.cancel() // Joined callbacks no longer interrupt the accepted TLS.
		stream.replaceRecordsLocked(proposal.previous, next)
		return nil
	})
}

// Native authority is reobserved above before entering Source generation locks.
// This final transition checks only local seals, contexts, time and byte state.
func (proposal *PublisherReplacement) checkCommitStateLocked() error {
	if proposal.caller == nil {
		return errIntegrity
	}
	// Joining the setup callback detaches future interruption of an accepted
	// child. It does not detach caller authority before the actual transfer.
	if err := proposal.caller.Err(); err != nil {
		return err
	}
	stream := proposal.stream
	if proposal.closed || proposal.transferred || proposal.failure != nil || proposal.service == nil || proposal.previous == nil ||
		proposal.revision < stream.recipientRevision || proposal.revision == 0 ||
		stream.publisherProposal != proposal || stream.records != proposal.previous || !stream.editionRecoveryOwnsLocked(proposal.ticket) ||
		proposal.opening == nil || !stream.editionCanReplaceLocked() || !time.Now().Before(proposal.ticket.Deadline()) {
		return errIntegrity
	}
	select {
	case <-proposal.previous.retired:
	default:
		return errIntegrity
	}
	if stream.closing || stream.failure != nil || stream.ctx.Err() != nil {
		return errors.Join(errIntegrity, stream.failure, stream.ctx.Err())
	}
	if err := stream.owner.checkLogicalCommit(); err != nil {
		return err
	}
	return errors.Join(proposal.ctx.Err(), stream.owner.context().Err(),
		stream.editionCheckReplacementLocked(proposal.ticket, proposal.peer))
}
