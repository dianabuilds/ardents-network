//go:build !connection_limits

package connection

import (
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
)

// MemoryOwner names the per-Reader or per-Publication storage owner. Serving A
// keeps its process-wide endpointMemory claim; the value carries no state here.
type MemoryOwner struct{}

// attachmentEditionState carries profile-only Attachment state. A reserves
// through endpointMemory, so this value stays empty.
type attachmentEditionState struct{}

// streamEditionState carries profile-only Stream state. Serving A keeps its
// original transfer.State and record actors, so this value stays empty.
type streamEditionState struct{}

func (owner *AuthenticatedAttachment) reserveEditionMemory(*MemoryOwner) error {
	return owner.attachmentEditionState.reserve(owner)
}

func (attachmentEditionState) reserve(owner *AuthenticatedAttachment) error {
	return processMemory.reserveInitial(owner)
}

func (owner *AuthenticatedAttachment) releaseEditionMemoryLocked() {
	owner.releaseInitialLocked()
}

func openLimitedStreamEdition(*AuthenticatedAttachment, executionruntime.StreamContract, *publisherRecoveryRoute, *InitiatorSource, *ReplayBudget, transfer.TerminalBarrier) (*Stream, bool, error) {
	return nil, false, nil
}

func (stream *Stream) readLimitedEdition([]byte) (int, error, bool) {
	return 0, nil, false
}

func (stream *Stream) writeLimitedEdition([]byte) (int, error, bool) {
	return 0, nil, false
}

func (stream *Stream) closeInputLimitedEdition() (error, bool) {
	return nil, false
}

func (stream *Stream) editionDeliveryComplete() bool {
	return stream.streamEditionState.deliveryComplete(stream.transfer)
}

func (streamEditionState) deliveryComplete(state *transfer.State) bool {
	return state.DeliveryComplete()
}

func (stream *Stream) editionTerminalComplete() bool {
	return stream.transfer.TerminalComplete()
}

func (stream *Stream) editionRetiring() bool {
	return stream.records.retiring
}

func (stream *Stream) withdrawEditionLocked() {
	stream.withdrawReplayLocked()
	if stream.recovery != nil {
		stream.recovery.Stop()
	}
}

func (stream *Stream) retirePhysical() attachmentIO {
	if stream.records == nil {
		return attachmentIO{}
	}
	return stream.records.physical
}

func (stream *Stream) retireEditionProposals() {}

func (stream *Stream) joinEditionActors() error {
	return stream.records.join()
}

func (stream *Stream) retireEditionLedgerLocked() error {
	stream.transfer.Retire()
	stream.releaseMemoryLocked()
	return nil
}

func (stream *Stream) editionGenerationLocked() uint64 {
	return stream.transfer.Generation()
}

func (stream *Stream) editionCanReplaceLocked() bool {
	return stream.transfer.CanReplace()
}

func (stream *Stream) editionSameGenerationLocked() bool {
	return stream.transfer.SameGeneration()
}

func (stream *Stream) editionCheckReplacementLocked(ticket *transfer.RecoveryTicket, peer wire.Continuity) error {
	return stream.transfer.CheckReplacement(ticket.Generation(), peer)
}

func (stream *Stream) editionInstallReplacementLocked(ticket *transfer.RecoveryTicket, peer wire.Continuity, readerACK *wire.Acknowledgement) error {
	return stream.transfer.InstallReplacement(stream.recovery, ticket, peer, readerACK)
}

func (stream *Stream) editionReplayOffsetsLocked() transfer.ReplayOffsets {
	return stream.transfer.ReplayOffsets()
}

func (stream *Stream) editionDropReceivePendingLocked() {
	stream.transfer.DropReceivePending()
}

func (stream *Stream) editionBeginRecoveryLocked(generation uint64, cause error) error {
	return stream.beginRecoveryEpisodeLocked(generation, cause)
}

func (stream *Stream) editionRecoveryDeadlineLocked() time.Time {
	if stream.recovery == nil {
		return time.Time{}
	}
	return stream.recovery.Deadline()
}

func (stream *Stream) editionRecoveryCanRetryLocked(now time.Time) bool {
	return stream.recovery != nil && stream.recovery.CanRetry(now)
}

func (stream *Stream) editionRecoveryOwnsLocked(ticket *transfer.RecoveryTicket) bool {
	return stream.recovery != nil && stream.recovery.Owns(ticket)
}

func (stream *Stream) editionRecoveryRejectLocked(ticket *transfer.RecoveryTicket, cause error) error {
	return stream.recovery.Reject(ticket, cause)
}

func (stream *Stream) editionBeginInitiatorProposalLocked(generation uint64, now time.Time) (*transfer.RecoveryTicket, error) {
	return stream.recovery.Begin(generation, now)
}

func (stream *Stream) editionBeginPublisherProposalLocked(offered uint64, now time.Time) (*transfer.RecoveryTicket, error) {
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
	go stream.readRecords(next, recordSource(stream.continuous, next.physical), stream.commitHandoff)
	go stream.writeRecords(next)
}
