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
	edition           streamEdition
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
	if limited, handled, err := openLimitedStreamEdition(owner, contract, publisherRoute, initiatorRoute, replay, line); handled {
		return limited, err
	}
	if owner == nil || owner.self != owner {
		return nil, errIntegrity
	}
	owner.streamStart.Lock()
	defer owner.streamStart.Unlock()
	owner.mu.Lock()
	unavailable := owner.closed || owner.consumed || owner.memory == nil || owner.key == [32]byte{}
	owner.mu.Unlock()
	if unavailable {
		return nil, errIntegrity
	}
	sendLimit, receiveLimit, err := contract.Limits(owner.operation)
	if err != nil {
		return nil, err
	}
	continuous := contract.Continuous()
	var lineCtx context.Context
	newFlow := transfer.New
	if line != nil {
		lineCtx = line.Context()
		if lineCtx == nil || lineCtx.Err() != nil || !continuous || publisherRoute != nil || initiatorRoute == nil || replay != nil {
			return nil, errIntegrity
		}
		newFlow = func(g, a, b uint64) (*transfer.State, error) { return transfer.NewManagedContinuous(g, a, b, line) }
	} else if continuous {
		newFlow = transfer.NewContinuous
	} else {
		replay = nil
	}
	flow, err := newFlow(initialAttachmentGeneration, sendLimit, receiveLimit)
	if err != nil {
		return nil, err
	}
	// Full Instance/native and Route observations precede the original JOIN
	// handoff barrier and the consumer's state mutex.
	if err := errors.Join(owner.check(), publisherRoute.check(owner)); err != nil {
		return nil, err
	}
	var stream *Stream
	handoff := func(checkOriginal func() error) error {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		if owner.closed || owner.consumed || owner.memory == nil || owner.key == [32]byte{} {
			return errIntegrity
		}
		if err := errors.Join(checkOriginal(), owner.checkInitialCommit()); err != nil {
			return err
		}
		// The original immutable workload contract is checked again at the
		// handoff, after all potentially blocking owner observations.
		currentSend, currentReceive, err := contract.Limits(owner.operation)
		if err != nil || currentSend != sendLimit || currentReceive != receiveLimit {
			return errors.Join(errIntegrity, err)
		}
		if lineCtx != nil && lineCtx.Err() != nil {
			return errIntegrity
		}
		ctx, cancel := context.WithCancel(owner.context())
		if lineCtx != nil {
			stop := context.AfterFunc(lineCtx, cancel)
			original := cancel
			cancel = func() { stop(); original() }
		}
		stream = &Stream{owner: owner, continuous: continuous, ctx: ctx, cancel: cancel, transfer: flow, replayBudget: replay, publisherRoute: publisherRoute,
			initiatorRoute: initiatorRoute, key: owner.key, recipientRevision: owner.recipientRevision, lastProgress: time.Now(), outcome: make(chan endpointstream.Outcome, 1), joined: make(chan struct{}), settledDone: make(chan struct{}), watcherDone: make(chan struct{})}
		stream.self = stream
		if initiatorRoute != nil {
			initiatorRoute.mu.Lock()
			if err := initiatorRoute.localLocked(); err != nil || initiatorRoute.owner != owner || initiatorRoute.stream != nil || owner.role != wire.RoleInitiator || publisherRoute != nil {
				initiatorRoute.mu.Unlock()
				cancel()
				return errors.Join(errIntegrity, err)
			}
			// Keep Source ownership and the handoff checks, but never
			// schedule a replacement on a one-use line.
			if lineCtx != nil {
				stream.initiatorRoute = nil
			}
			owner.transferMemoryLocked(stream)
			initiatorRoute.stream = stream
			initiatorRoute.mu.Unlock()
		} else {
			owner.transferMemoryLocked(stream)
		}
		owner.consumed = true
		clear(owner.key[:])
		stream.records = &attachmentRecords{generation: initialAttachmentGeneration,
			physical:   attachmentIO{owner: owner, initiator: owner.initiator, service: owner.service, context: owner.attachment},
			readerDone: make(chan struct{}), writerDone: make(chan struct{}), retired: make(chan struct{}), replaced: make(chan struct{})}
		go stream.readRecords(stream.records, recordSource(stream.continuous, stream.records.physical), stream.commitHandoff)
		go stream.writeRecords(stream.records)
		go stream.watchLifetime()
		return nil
	}
	if owner.role == wire.RolePublisher {
		err = owner.service.CommitStream(owner.context(), handoff)
	} else {
		err = owner.initiator.physical.CommitOriginal(owner.context(), handoff)
	}
	if err != nil {
		return nil, err
	}
	return stream, nil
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
