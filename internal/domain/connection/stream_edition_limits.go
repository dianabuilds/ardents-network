//go:build connection_limits

package connection

import (
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
)

// MemoryOwner is the per-Reader or per-Publication storage owner. Under the
// isolated profile one owner supplies its streams' base claims and expansion
// queues independently of other owners in the process.
type MemoryOwner = LimitedOwner

type attachmentEdition struct {
	claim *limitedClaim
}

type streamEdition struct {
	service *limitedService
}

// attachmentEditionState embeds the isolated Attachment edition into the
// original AuthenticatedAttachment without adding state to serving A.
type attachmentEditionState struct {
	edition attachmentEdition
}

// streamEditionState embeds the isolated Stream edition into the original
// Stream without adding state to serving A.
type streamEditionState struct {
	edition streamEdition
}

func (owner *AuthenticatedAttachment) reserveEditionMemory(memory *MemoryOwner) error {
	if memory == nil {
		return endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.CapacityUnavailable})
	}
	claim, err := memory.Reserve()
	if err != nil {
		if errors.Is(err, transfer.ErrBackpressure) {
			return endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.CapacityUnavailable})
		}
		return err
	}
	owner.edition.claim = claim
	return nil
}

func (owner *AuthenticatedAttachment) releaseEditionMemoryLocked() {
	if claim := owner.edition.claim; claim != nil {
		owner.edition.claim = nil
		claim.Cancel()
		return
	}
	// Serving-A fixtures under the isolated tag reserve endpointMemory
	// directly; closing their failed setup still returns that claim once.
	owner.releaseInitialLocked()
}

func openLimitedStreamEdition(owner *AuthenticatedAttachment, contract executionruntime.StreamContract, publisherRoute *publisherRecoveryRoute, initiatorRoute *InitiatorSource, replay *ReplayBudget, line transfer.TerminalBarrier) (*Stream, bool, error) {
	if owner == nil || owner.self != owner {
		return nil, true, errIntegrity
	}
	stream, err := owner.openLimitedStream(contract, publisherRoute, initiatorRoute, replay, line)
	return stream, true, err
}

func (stream *Stream) currentLimitedService() *limitedService {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.edition.service
}

func (stream *Stream) readLimitedEdition(dst []byte) (int, error, bool) {
	if service := stream.currentLimitedService(); service != nil {
		n, err := service.readApplication(dst)
		return n, err, true
	}
	return 0, nil, false
}

func (stream *Stream) writeLimitedEdition(body []byte) (int, error, bool) {
	if service := stream.currentLimitedService(); service != nil {
		n, err := service.writeApplication(body)
		return n, err, true
	}
	return 0, nil, false
}

func (stream *Stream) closeInputLimitedEdition() (error, bool) {
	if service := stream.currentLimitedService(); service != nil {
		return service.closeInput(), true
	}
	return nil, false
}

func (stream *Stream) editionDeliveryComplete() bool {
	if service := stream.edition.service; service != nil {
		return service.ledger.deliveryComplete()
	}
	return stream.transfer.DeliveryComplete()
}

func (stream *Stream) editionTerminalComplete() bool {
	if service := stream.edition.service; service != nil {
		return service.ledger.terminalComplete()
	}
	return stream.transfer.TerminalComplete()
}

func (stream *Stream) editionRetiring() bool {
	if stream.records != nil {
		return stream.records.retiring
	}
	return false
}

func (stream *Stream) withdrawEditionLocked() {
	if service := stream.edition.service; service != nil {
		service.seal()
		return
	}
	stream.withdrawReplayLocked()
	if stream.recovery != nil {
		stream.recovery.Stop()
	}
}

func (stream *Stream) retirePhysical() attachmentIO {
	if service := stream.edition.service; service != nil {
		return service.physical
	}
	if stream.records == nil {
		return attachmentIO{}
	}
	return stream.records.physical
}

func (stream *Stream) retireEditionProposals() {}

func (stream *Stream) joinEditionActors() error {
	if service := stream.currentLimitedService(); service != nil {
		return service.join()
	}
	return stream.records.join()
}

func (stream *Stream) retireEditionLedgerLocked() error {
	if service := stream.edition.service; service != nil {
		return service.retire()
	}
	stream.transfer.Retire()
	stream.releaseMemoryLocked()
	return nil
}

func (stream *Stream) editionGenerationLocked() uint64 {
	if service := stream.edition.service; service != nil {
		return service.ledger.generation()
	}
	if stream.transfer != nil {
		return stream.transfer.Generation()
	}
	return 0
}

func (stream *Stream) editionCanReplaceLocked() bool {
	if service := stream.edition.service; service != nil {
		return service.line == nil && service.ledger.canReplace()
	}
	return stream.transfer != nil && stream.transfer.CanReplace()
}

func (stream *Stream) editionSameGenerationLocked() bool {
	if service := stream.edition.service; service != nil {
		return service.ledger.sameGeneration()
	}
	return stream.transfer != nil && stream.transfer.SameGeneration()
}

func (stream *Stream) editionCheckReplacementLocked(ticket *transfer.RecoveryTicket, peer wire.Continuity) error {
	if service := stream.edition.service; service != nil {
		return service.ledger.CheckReplacement(ticket, peer)
	}
	return stream.transfer.CheckReplacement(ticket.Generation(), peer)
}

func (stream *Stream) editionInstallReplacementLocked(ticket *transfer.RecoveryTicket, peer wire.Continuity, readerACK *wire.Acknowledgement) error {
	if service := stream.edition.service; service != nil {
		return service.ledger.installReplacementAck(ticket, peer, readerACK)
	}
	return stream.transfer.InstallReplacement(stream.recovery, ticket, peer, readerACK)
}

func (stream *Stream) editionReplayOffsetsLocked() transfer.ReplayOffsets {
	if service := stream.edition.service; service != nil {
		return service.ledger.offsets()
	}
	return stream.transfer.ReplayOffsets()
}

func (stream *Stream) editionDropReceivePendingLocked() {
	if service := stream.edition.service; service != nil {
		return
	}
	stream.transfer.DropReceivePending()
}

func (stream *Stream) editionBeginRecoveryLocked(generation uint64, cause error) error {
	if service := stream.edition.service; service != nil {
		if err := service.ledger.ensureRecovery(generation, cause); err != nil {
			if errors.Is(err, errRecoveryExhausted) {
				return recoveryFailure(cause, err)
			}
			return err
		}
		return nil
	}
	return stream.beginRecoveryEpisodeLocked(generation, cause)
}

func (stream *Stream) editionRecoveryDeadlineLocked() time.Time {
	if service := stream.edition.service; service != nil {
		deadline := service.ledger.episodeDeadline()
		if !deadline.IsZero() {
			return deadline
		}
	}
	if stream.recovery != nil {
		return stream.recovery.Deadline()
	}
	return time.Time{}
}

func (stream *Stream) editionRecoveryCanRetryLocked(now time.Time) bool {
	if service := stream.edition.service; service != nil {
		return service.ledger.canRetry(now)
	}
	return stream.recovery != nil && stream.recovery.CanRetry(now)
}

func (stream *Stream) editionRecoveryOwnsLocked(ticket *transfer.RecoveryTicket) bool {
	if service := stream.edition.service; service != nil {
		return service.ledger.ownsProposal(ticket)
	}
	return stream.recovery != nil && stream.recovery.Owns(ticket)
}

func (stream *Stream) editionRecoveryRejectLocked(ticket *transfer.RecoveryTicket, cause error) error {
	if service := stream.edition.service; service != nil {
		return service.ledger.Reject(ticket, cause)
	}
	return stream.recovery.Reject(ticket, cause)
}

func (stream *Stream) editionBeginInitiatorProposalLocked(generation uint64, now time.Time) (*transfer.RecoveryTicket, error) {
	if service := stream.edition.service; service != nil {
		ticket, _, err := service.ledger.BeginReplacement(0)
		return ticket, err
	}
	return stream.recovery.Begin(generation, now)
}

func (stream *Stream) editionBeginPublisherProposalLocked(offered uint64, now time.Time) (*transfer.RecoveryTicket, error) {
	if service := stream.edition.service; service != nil {
		return service.ledger.reservePublisherProposal(offered, now)
	}
	if stream.recovery == nil {
		var err error
		stream.recovery, err = transfer.NewRecoveryEpisode(stream.transfer.Generation(), stream.lastProgress,
			time.Unix(stream.owner.identity.NoNewRecoveryAfter, 0))
		if err != nil {
			return nil, err
		}
	}
	return stream.recovery.BeginOffered(stream.transfer.Generation(), offered, now)
}

func (stream *Stream) editionStartRecordsLocked(next *attachmentRecords) {
	if service := stream.edition.service; service != nil {
		nextService := &limitedService{stream: stream, ledger: service.ledger, generation: next.generation, physical: next.physical,
			readerDone: next.readerDone, writerDone: next.writerDone}
		stream.edition.service = nextService
		go nextService.readLoop(stream.ctx)
		go nextService.writeLoop(stream.ctx)
		return
	}
	go stream.readRecords(next, recordSource(stream.continuous, next.physical), stream.commitHandoff)
	go stream.writeRecords(next)
}
