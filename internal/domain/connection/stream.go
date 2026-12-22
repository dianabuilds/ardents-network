package connection

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
)

const initialAttachmentGeneration uint64 = 1

type streamEvent uint8

const (
	applicationReadReady streamEvent = iota
	applicationWriteReady
	recordReadReady
	recordWriteReady
	streamEventCount
)

// Stream owns the logical byte and Terminal state of one authenticated
// Connection. Physical authentication remains with its exact retained owner;
// neither a supplied transport nor copied offsets can construct this stream.
// Recovery source composition and replacement are additional admission work,
// not permission to expose an incompletely composed ordinary Service path.
type Stream struct {
	self              *Stream
	owner             *AuthenticatedAttachment
	continuous        bool
	ctx               context.Context
	cancel            context.CancelFunc
	mu                sync.Mutex
	changed           [streamEventCount]chan struct{} // Stream.mu owns notification replacement.
	writeMu           sync.Mutex
	transfer          *transfer.State
	replayBudget      *ReplayBudget
	replayReserved    bool
	writeAwaitsACK    bool // An Application Write waits for acknowledged replay capacity.
	memory            *endpointMemory
	charge            int64
	request           *replayRequest
	key               [32]byte
	failure           error
	closing           bool
	settled           bool
	readEOF           bool // original Application received directional EOF
	outcome           chan endpointstream.Outcome
	records           *attachmentRecords
	publisherRoute    *publisherRecoveryRoute
	initiatorRoute    *InitiatorSource
	recipientRevision uint64
	recoveryUsers     sync.WaitGroup
	service           *limitedService
	joined            chan struct{}
	settledDone       chan struct{}
	watcherDone       chan struct{}
	stop              sync.Once
	closeErr          error
	cleanupErr        error
	lastProgress      time.Time
	recovery          *transfer.RecoveryEpisode
	publisherProposal *PublisherReplacement
	initiatorProposal *initiatorReplacement
	prepareUsers      sync.WaitGroup
	recoveryCleanup   error
	recoveryLoss      error // First retired Attachment work failure, not logical permission.
}

// OpenStream consumes the exact completed initial authentication once and
// retains its original logical Instance/Execution borrow. Trusted composition
// must finish its Route-backed replacement source before Application handoff.
func (owner *AuthenticatedAttachment) OpenStream(contract executionruntime.StreamContract) (*Stream, error) {
	return owner.openStream(contract, nil, nil, nil, nil)
}

func (owner *AuthenticatedAttachment) openStream(contract executionruntime.StreamContract, publisherRoute *publisherRecoveryRoute, initiatorRoute *InitiatorSource, replay *ReplayBudget, line transfer.TerminalBarrier) (*Stream, error) {
	if owner == nil || owner.self != owner {
		return nil, errIntegrity
	}
	return owner.openLimitedStream(contract, publisherRoute, initiatorRoute, replay, line)
}

func (stream *Stream) checkLocked() error {
	if stream.closing {
		return errors.Join(io.ErrClosedPipe, stream.failure)
	}
	if err := stream.ctx.Err(); err != nil {
		return errors.Join(stream.failure, context.Cause(stream.ctx))
	}
	return stream.owner.checkLogicalCommit()
}

// commit observes foreign authority before taking any state mutex. The exact
// retained Route owners then serialize this bounded local state transition;
// action must never observe another owner, wait, perform I/O or join.
func (stream *Stream) commit(action func() error) error {
	return stream.commitHandoff(action, nil)
}

// Delivery is bounded local memory work after the original final fences, under
// the same locks. It cannot observe another owner, perform I/O or wait.
func (stream *Stream) commitHandoff(action func() error, delivery func()) (result error) {
	if stream == nil || stream.self != stream || stream.owner == nil || action == nil && delivery == nil {
		return errIntegrity
	}
	// Original-owner refusal can happen before the local handoff takes its
	// lock. Cancellation of a failed stream must not hide its retained cause.
	defer func() {
		if result != nil {
			stream.mu.Lock()
			first := stream.failure
			if first == nil && stream.ctx != nil {
				first = context.Cause(stream.ctx)
			}
			stream.mu.Unlock()
			if first != nil && !errors.Is(result, first) {
				result = errors.Join(first, result)
			}
		}
	}()
	if err := errors.Join(stream.owner.checkLogical(), stream.publisherRoute.check(stream.owner)); err != nil {
		return err
	}
	handoff := func(checkOriginal func() error) error {
		stream.mu.Lock()
		defer stream.mu.Unlock()
		if stream.initiatorRoute != nil {
			source := stream.initiatorRoute
			if source.self != source || stream.owner.role != wire.RoleInitiator || stream.owner.initiator == nil || stream.owner.initiator.binding == nil || stream.owner.initiator.binding.source != source {
				return errIntegrity
			}
			source.mu.Lock()
			defer source.mu.Unlock()
			if source.owner != stream.owner || source.stream != stream {
				return errIntegrity
			}
			if err := source.localLocked(); err != nil {
				return err
			}
		}
		if action != nil {
			if err := errors.Join(checkOriginal(), stream.checkLocked()); err != nil {
				return err
			}
			if err := action(); err != nil {
				return err
			}
		}
		if err := errors.Join(checkOriginal(), stream.checkLocked()); err != nil {
			return err
		}
		if delivery != nil {
			delivery()
		}
		// Record Application delivery after the final original checks. The
		// terminal result still requires joined retirement of the current JOIN.
		stream.settleLocked()
		return nil
	}
	if stream.publisherRoute != nil {
		return stream.publisherRoute.responder.Commit(handoff)
	}
	if stream.initiatorRoute != nil {
		return stream.initiatorRoute.scope.Commit(handoff)
	}
	// A bounded non-recovering consumer retains its original physical JOIN.
	if stream.owner.role == wire.RolePublisher {
		return stream.owner.service.CommitStream(stream.ctx, handoff)
	}
	return stream.owner.initiator.physical.CommitOriginal(stream.ctx, handoff)
}

func (stream *Stream) changeLocked(event streamEvent) <-chan struct{} {
	if stream.changed[event] == nil {
		stream.changed[event] = make(chan struct{})
	}
	return stream.changed[event]
}

// Retirement and Attachment replacement can invalidate every outstanding wait.
func (stream *Stream) signalLocked() {
	for event := range streamEventCount {
		stream.notifyLocked(event)
	}
}

func (stream *Stream) notifyLocked(event streamEvent) {
	if ready := stream.changed[event]; ready != nil {
		close(ready)
		stream.changed[event] = nil
	}
}

func (stream *Stream) waitChange(changed <-chan struct{}) {
	stream.waitChangeOrReplay(changed, nil)
}

func (stream *Stream) waitChangeOrReplay(changed, replay <-chan struct{}) {
	select {
	case <-changed:
	case <-replay:
	case <-stream.ctx.Done():
	}
}
