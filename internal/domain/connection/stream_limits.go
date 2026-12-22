//go:build connection_limits

package connection

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
)

// limitedService binds one admitted limited ledger to its original authority
// fences, physical attachment and serialized record actors. Every state mutation
// runs inside Stream.commitHandoff; only physical I/O and bounded waits occur
// outside.
type limitedService struct {
	stream                     *Stream
	ledger                     *limitedStream
	physical                   attachmentIO
	generation                 uint64
	line                       transfer.TerminalBarrier
	readerDone, writerDone     chan struct{}
	readerResult, writerResult error
	retiring                   bool // guarded by Stream.mu once recovery exists.
}

func (owner *AuthenticatedAttachment) openLimitedStream(contract executionruntime.StreamContract, publisherRoute *publisherRecoveryRoute, initiatorRoute *InitiatorSource, replay *ReplayBudget, line transfer.TerminalBarrier) (*Stream, error) {
	owner.streamStart.Lock()
	defer owner.streamStart.Unlock()
	owner.mu.Lock()
	unavailable := owner.closed || owner.consumed || owner.edition.claim == nil || owner.key == [32]byte{}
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
	if line != nil {
		lineCtx = line.Context()
		if lineCtx == nil || lineCtx.Err() != nil || !continuous || publisherRoute != nil || initiatorRoute == nil || replay != nil {
			return nil, errIntegrity
		}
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
		if owner.closed || owner.consumed || owner.edition.claim == nil || owner.key == [32]byte{} {
			return errIntegrity
		}
		if err := errors.Join(checkOriginal(), owner.checkInitialCommit()); err != nil {
			return err
		}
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
		candidate := &Stream{owner: owner, continuous: continuous, ctx: ctx, cancel: cancel,
			key: owner.key, recipientRevision: owner.recipientRevision, lastProgress: time.Now(),
			outcome: make(chan endpointstream.Outcome, 1), joined: make(chan struct{}),
			settledDone: make(chan struct{}), watcherDone: make(chan struct{}),
			publisherRoute: publisherRoute, initiatorRoute: initiatorRoute}
		candidate.self = candidate
		claim := owner.edition.claim
		limited, err := claim.Install(owner.role, sendLimit, receiveLimit, continuous, time.Unix(owner.identity.NoNewRecoveryAfter, 0))
		if err != nil {
			cancel()
			return err
		}
		owner.edition.claim = nil
		service := &limitedService{stream: candidate, ledger: limited, generation: initialAttachmentGeneration, line: line,
			physical:   attachmentIO{owner: owner, initiator: owner.initiator, service: owner.service, context: owner.attachment},
			readerDone: make(chan struct{}), writerDone: make(chan struct{})}
		candidate.edition.service = service
		candidate.records = &attachmentRecords{generation: initialAttachmentGeneration, physical: service.physical,
			readerDone: service.readerDone, writerDone: service.writerDone, retired: make(chan struct{}), replaced: make(chan struct{})}
		if initiatorRoute != nil {
			initiatorRoute.mu.Lock()
			if err := initiatorRoute.localLocked(); err != nil || initiatorRoute.owner != owner || initiatorRoute.stream != nil || owner.role != wire.RoleInitiator || publisherRoute != nil {
				initiatorRoute.mu.Unlock()
				cancel()
				service.retire()
				return errors.Join(errIntegrity, err)
			}
			// Keep Source ownership and the handoff checks, but never
			// schedule a replacement on a one-use line.
			if lineCtx != nil {
				candidate.initiatorRoute = nil
			}
			initiatorRoute.stream = candidate
			initiatorRoute.mu.Unlock()
		}
		owner.consumed = true
		clear(owner.key[:])
		stream = candidate
		// The original handoff barrier has admitted both actors; they wait
		// on their first commit until that barrier and owner lock release.
		go service.readLoop(candidate.ctx)
		go service.writeLoop(candidate.ctx)
		go candidate.watchLifetime()
		return nil
	}
	if owner.role == wire.RolePublisher {
		err = owner.service.CommitStream(owner.context(), handoff)
	} else {
		err = owner.initiator.physical.CommitOriginal(owner.context(), handoff)
	}
	if err != nil {
		if stream != nil {
			_ = stream.Close()
		}
		return nil, err
	}
	if stream == nil {
		return nil, errIntegrity
	}
	return stream, nil
}

func (service *limitedService) seal() {
	if service == nil || service.ledger == nil {
		return
	}
	service.ledger.seal(nil)
}

func (service *limitedService) join() error {
	if service == nil {
		return errIntegrity
	}
	if service.readerDone != nil {
		<-service.readerDone
	}
	if service.writerDone != nil {
		<-service.writerDone
	}
	return errors.Join(service.readerResult, service.writerResult)
}

func (service *limitedService) retire() error {
	if service == nil || service.ledger == nil {
		return errIntegrity
	}
	if !service.ledger.Retire() {
		return errIntegrity
	}
	return nil
}

func (service *limitedService) readApplication(destination []byte) (int, error) {
	stream := service.stream
	limit := wire.MaximumDataBytes
	if stream.continuous {
		limit = wire.MaximumContinuousDataBytes
	}
	destination = destination[:min(len(destination), limit)]
	for {
		var n int
		var readErr error
		var wait limitedPark
		err := stream.commitHandoff(nil, func() {
			n, readErr, wait = service.ledger.readStep(stream.ctx, destination)
			if readErr == io.EOF {
				stream.readEOF = true
			}
			if n != 0 || readErr != nil || len(destination) == 0 {
				stream.notifyLocked(recordReadReady)
			}
		})
		if err != nil {
			return 0, err
		}
		if n != 0 || readErr != nil || len(destination) == 0 {
			return n, readErr
		}
		if wait.changed == nil {
			return 0, nil
		}
		parkLimited(stream.ctx, wait)
	}
}

func (service *limitedService) writeApplication(body []byte) (int, error) {
	stream := service.stream
	stream.writeMu.Lock()
	defer stream.writeMu.Unlock()
	defer service.ledger.abandonSendWindow()
	limit := wire.MaximumDataBytes
	if stream.continuous {
		limit = wire.MaximumContinuousDataBytes
	}
	accepted := 0
	for {
		size := min(len(body)-accepted, limit)
		if size == 0 {
			return accepted, nil
		}
		var writeErr error
		var wait limitedPark
		var blocked bool
		err := stream.commitHandoff(nil, func() {
			if stream.settled || service.ledger.inputClosed() {
				writeErr = io.ErrClosedPipe
				return
			}
			var ok bool
			ok, writeErr, wait = service.ledger.writeStep(stream.ctx, body[accepted:accepted+size])
			if writeErr == nil && !ok {
				blocked = true
				return
			}
			if writeErr != nil {
				stream.sealRetirementLocked(writeErr)
				return
			}
			accepted += size
		})
		if err = errors.Join(err, writeErr); err != nil {
			return accepted, err
		}
		if accepted == len(body) {
			return accepted, nil
		}
		if blocked {
			parkLimited(stream.ctx, wait)
		}
	}
}

func (service *limitedService) closeInput() error {
	stream := service.stream
	stream.writeMu.Lock()
	defer stream.writeMu.Unlock()
	for {
		var done bool
		var closeErr error
		var wait limitedPark
		err := stream.commitHandoff(nil, func() {
			done, closeErr, wait = service.ledger.closeStep(stream.ctx)
			if closeErr != nil {
				stream.sealRetirementLocked(closeErr)
			}
		})
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if done {
			return nil
		}
		if wait.changed == nil {
			return io.ErrClosedPipe
		}
		parkLimited(stream.ctx, wait)
	}
}

func (service *limitedService) readLoop(ctx context.Context) {
	defer close(service.readerDone)
	input := recordSource(service.stream.continuous, service.physical)
	defer input.Discard()
	for {
		if ctx.Err() != nil {
			return
		}
		var ticket *recordRead
		var beginErr error
		if err := service.stream.commit(func() error {
			ticket, beginErr = service.ledger.BeginRecord(service.generation)
			return nil
		}); err != nil || beginErr != nil {
			if err != nil && ticket != nil {
				service.ledger.abandonRecord(ticket)
			}
			cause := errors.Join(err, beginErr)
			service.readerResult = cause
			if ctx.Err() == nil {
				service.stream.limitedActorEnded(service, cause, false)
			}
			return
		}
		decoded, received, readErr := input.ReadRecord()
		if readErr != nil {
			service.readEnded(ctx, ticket, readErr, received)
			return
		}
		record, convErr := limitedRecordForWire(decoded)
		if convErr != nil {
			var failErr error
			commitErr := service.stream.commit(func() error {
				failErr = service.ledger.FailRecord(ticket, convErr)
				return nil
			})
			if commitErr != nil {
				service.ledger.abandonRecord(ticket)
			}
			cause := errors.Join(convErr, failErr, commitErr)
			service.readerResult = cause
			if ctx.Err() == nil {
				service.stream.limitedActorEnded(service, cause, false)
			}
			return
		}
		err := service.stream.commit(func() error {
			return service.ledger.commitRecord(ticket, record)
		})
		if err != nil {
			service.ledger.abandonRecord(ticket)
			service.readerResult = err
			if ctx.Err() == nil {
				service.stream.limitedActorEnded(service, err, false)
			}
			return
		}
	}
}

func (service *limitedService) readEnded(ctx context.Context, ticket *recordRead, readErr error, received int) {
	stream := service.stream
	peerCloseErr := errIntegrity
	if terminalTruncation(readErr, received) {
		peerCloseErr = service.physical.decodedPeerClose()
	}
	clean := terminalTruncation(readErr, received) && peerCloseErr == nil
	if clean {
		service.readEndedClean(ctx, ticket, readErr)
		return
	}
	if errors.Is(readErr, wire.ErrInvalidRecord) {
		var failErr error
		commitErr := stream.commit(func() error {
			failErr = service.ledger.FailRecord(ticket, readErr)
			return nil
		})
		if commitErr != nil {
			service.ledger.abandonRecord(ticket)
		}
		service.readerResult = errors.Join(readErr, failErr, commitErr)
		if ctx.Err() == nil {
			stream.limitedActorEnded(service, service.readerResult, false)
		}
		return
	}
	var endErr error
	commitErr := stream.commitHandoff(func() error {
		endErr = service.ledger.EndRecord(ticket, transfer.LimitedRecord{}, readErr)
		return nil
	}, nil)
	if commitErr != nil {
		service.ledger.abandonRecord(ticket)
	}
	service.readerResult = errors.Join(readErr, endErr, commitErr)
	if ctx.Err() != nil || stream.editionClosing() {
		return
	}
	if commitErr != nil && endErr == nil {
		stream.limitedActorEnded(service, service.readerResult, false)
		return
	}
	if errors.Is(endErr, transfer.ErrRecoveryExhausted) || errors.Is(commitErr, transfer.ErrRecoveryExhausted) {
		stream.sealEditionFailure(recoveryFailure(readErr, errors.Join(endErr, commitErr)))
		return
	}
	stream.limitedActorEnded(service, service.readerResult, true)
}

func (service *limitedService) readEndedClean(ctx context.Context, ticket *recordRead, readErr error) {
	stream := service.stream
	released := false
	defer func() {
		if !released {
			service.ledger.abandonRecord(ticket)
		}
	}()
	for {
		var finished, retire, recoverable bool
		var wake <-chan struct{}
		var actionErr error
		err := stream.commitHandoff(func() error {
			if !released {
				if err := service.ledger.releaseRecord(ticket); err != nil {
					actionErr = err
					return err
				}
				released = true
			}
			if stream.terminalTailCompleteLocked() && stream.readEOF {
				finished, retire = true, true
				return nil
			}
			if service.ledger.peerConfirmedTerminal() {
				wake = stream.changeLocked(recordReadReady)
				return nil
			}
			// A clean peer CLOSE without the authenticated Terminal tail is
			// a recoverable physical loss when this consumer can replace it.
			if stream.publisherRoute != nil || stream.initiatorRoute != nil {
				recoverable = true
				return nil
			}
			return readErr
		}, func() {
			if retire {
				stream.sealRetirementLocked(nil)
			}
		})
		if err != nil {
			service.readerResult = readErr
			if ctx.Err() != nil || stream.editionClosing() {
				return
			}
			if actionErr != nil {
				stream.limitedActorEnded(service, errors.Join(actionErr, err), false)
				return
			}
			if recoverable {
				stream.limitedActorEnded(service, errors.Join(readErr, err), true)
				return
			}
			stream.limitedActorEnded(service, errors.Join(readErr, err), false)
			return
		}
		if retire || finished {
			service.readerResult = nil
			return
		}
		if recoverable {
			service.readerResult = readErr
			stream.limitedActorEnded(service, readErr, true)
			return
		}
		if wake == nil {
			service.readerResult = errTerminalCloseMissing
			stream.limitedActorEnded(service, errTerminalCloseMissing, false)
			return
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return
		case <-stream.ctx.Done():
			return
		}
	}
}

func (service *limitedService) writeLoop(ctx context.Context) {
	defer close(service.writerDone)
	stream := service.stream
	var envelope []byte
	defer func() { clear(envelope) }()
	dataLimit := wire.MaximumDataBytes
	if stream.continuous {
		dataLimit = wire.MaximumContinuousDataBytes
	}
	for {
		if ctx.Err() != nil {
			return
		}
		var w *transfer.LimitedWrite
		var wait limitedPark
		var admitErr error
		err := stream.commitHandoff(nil, func() {
			w, wait, admitErr = service.ledger.admitStep(ctx, service.generation)
		})
		if err != nil || admitErr != nil {
			if err != nil && w != nil {
				service.ledger.abandonWrite(w, err)
			}
			cause := errors.Join(err, admitErr)
			service.writerResult = cause
			if ctx.Err() != nil || stream.editionClosing() {
				return
			}
			stream.limitedActorEnded(service, cause, false)
			return
		}
		if w == nil {
			if wait.changed == nil {
				continue
			}
			parkLimited(ctx, wait)
			continue
		}
		if ctx.Err() != nil {
			service.ledger.abandonWrite(w, context.Canceled)
			return
		}
		record, convErr := limitedWireRecord(w.Record)
		var writeErr error
		if convErr != nil {
			writeErr = convErr
		} else {
			if service.line != nil && (w.Record.Terminal != nil || w.Record.Receipt != nil) {
				if err := service.line.PrepareTerminalContext(ctx); err != nil {
					writeErr = err
				} else if err := errors.Join(ctx.Err(), service.line.Context().Err()); err != nil {
					writeErr = err
				}
			}
			if writeErr == nil {
				if record.Data != nil {
					writeErr = wire.WriteDataRecord(service.physical, record, dataLimit, &envelope)
				} else if stream.continuous {
					writeErr = wire.WriteContinuousRecord(service.physical, record)
				} else {
					writeErr = wire.Write(service.physical, record)
				}
			}
		}
		terminal := w.Record.Terminal != nil || w.Record.Receipt != nil
		err = stream.commit(func() error {
			finishErr := service.ledger.Finish(w, writeErr)
			if finishErr == nil && terminal {
				stream.notifyLocked(recordReadReady)
			}
			return finishErr
		})
		if err != nil {
			// The final commit may have been refused after retirement sealed
			// the stream. Clear the local writer ticket exactly once.
			service.ledger.abandonWrite(w, writeErr)
			service.writerResult = errors.Join(writeErr, err)
			if ctx.Err() != nil || stream.editionClosing() {
				return
			}
			recoverable := writeErr != nil && convErr == nil
			stream.limitedActorEnded(service, service.writerResult, recoverable)
			return
		}
		if writeErr != nil {
			service.writerResult = writeErr
			if ctx.Err() != nil || stream.editionClosing() {
				return
			}
			recoverable := convErr == nil
			stream.limitedActorEnded(service, writeErr, recoverable)
			return
		}
	}
}

// limitedActorEnded latches the first actor loss. A physical loss detaches the
// original limited ledger and starts the one original recovery episode; a
// non-recoverable contradiction seals the Stream.
func (stream *Stream) limitedActorEnded(service *limitedService, cause error, recoverable bool) {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.closing || stream.ctx.Err() != nil || stream.edition.service != service {
		return
	}
	if stream.records != nil && stream.records.retiring {
		return
	}
	detached, stopErr := service.ledger.lostState()
	if stopErr != nil {
		if errors.Is(stopErr, transfer.ErrRecoveryExhausted) {
			stream.sealRetirementLocked(recoveryFailure(cause, stopErr))
			return
		}
		if !errors.Is(stopErr, context.Canceled) {
			stream.sealRetirementLocked(errors.Join(cause, stopErr))
		}
		return
	}
	if !recoverable && !detached {
		stream.sealRetirementLocked(cause)
		return
	}
	if stream.publisherRoute == nil && stream.initiatorRoute == nil {
		stream.sealRetirementLocked(cause)
		return
	}
	if loss := service.ledger.lossCause(); loss != nil {
		cause = loss
	}
	if err := stream.startRecoveryLocked(stream.records, cause); err != nil {
		stream.sealRetirementLocked(err)
	}
}

// sealEditionFailure seals retirement with the first actor failure while the
// actor still owns its exact original evidence.
func (stream *Stream) sealEditionFailure(cause error) {
	stream.mu.Lock()
	stream.sealRetirementLocked(cause)
	stream.mu.Unlock()
}

func (stream *Stream) editionClosing() bool {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.closing || stream.ctx.Err() != nil
}
