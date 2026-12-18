package connection

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/recordio"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// Application delivery leaves the physical tail responsible for returning
// the original replay reservation.
func TestReplayBudgetReturnsWindowAfterOriginalActorsJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var budget ReplayBudget
		var memory endpointMemory
		newStream := func() (*Stream, []byte) {
			t.Helper()
			owner := &AuthenticatedAttachment{}
			owner.self = owner
			stream := newContinuousTestStream(t, t.Context(), owner, &budget)
			admitTestStream(t, &memory, stream)
			stream.settled = true
			close(stream.records.readerDone)
			block := fillApplicationSendQueue(t, stream)
			_, ticket := beginApplicationRecordWrite(t, stream)
			if err := stream.writeApplicationLocked(block); err != transfer.ErrBackpressure || stream.replayReserved {
				t.Fatal("full unsent queue reserved replay", err)
			}
			if err := stream.transfer.FinishRecordWrite(ticket, nil); err != nil {
				t.Fatal("complete physical write without acknowledgement", err)
			}
			return stream, block
		}
		streams := make([]*Stream, replayWindowsPerOwner)
		for index := range streams {
			stream, block := newStream()
			streams[index] = stream
			if err := stream.writeApplicationLocked(block); err != nil || !stream.replayReserved ||
				stream.transfer.ReplayOffsets().SendEnd != 6*uint64(len(block)) || budget.windows != index+1 {
				t.Fatal("replay expansion did not admit the blocked write once", index, err)
			}
		}
		waiting, block := newStream()
		if err := waiting.writeApplicationLocked(block); err != transfer.ErrBackpressure || waiting.replayReserved {
			t.Fatal("write acquired a window beyond the budget", err)
		}
		original := streams[0]
		writerHeld := true
		defer func() {
			if writerHeld {
				close(original.records.writerDone)
			}
		}()
		go original.retire()
		synctest.Wait()
		if err := waiting.writeApplicationLocked(block); err != transfer.ErrBackpressure || waiting.replayReserved {
			t.Fatal("reservation returned before original writer joined", err)
		}
		close(original.records.writerDone)
		writerHeld = false
		<-original.joined
		if err := waiting.writeApplicationLocked(block); err != nil || !waiting.replayReserved {
			t.Fatal("joined transfer did not return its reservation", err)
		}
		for _, stream := range append(streams[1:], waiting) {
			close(stream.records.writerDone)
			stream.retire()
		}
		if budget.windows != 0 {
			t.Fatal("retirement leaked replay reservations", budget.windows)
		}
	})
}

// The local transfer tests control when the record actors finish.
func newContinuousTestStream(t *testing.T, caller context.Context, owner *AuthenticatedAttachment, budget *ReplayBudget) *Stream {
	t.Helper()
	flow, err := transfer.NewContinuous(initialAttachmentGeneration, 16<<20, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(caller)
	t.Cleanup(cancel)
	stream := &Stream{
		owner: owner, continuous: true, ctx: ctx, cancel: cancel, transfer: flow, replayBudget: budget,
		records: &attachmentRecords{generation: initialAttachmentGeneration, readerDone: make(chan struct{}), writerDone: make(chan struct{})},
		joined:  make(chan struct{}), outcome: make(chan endpointstream.Outcome, 1),
		settledDone: make(chan struct{}), watcherDone: make(chan struct{}),
	}
	stream.self = stream
	return stream
}

func beginApplicationRecordWrite(t *testing.T, stream *Stream) (wire.Record, *transfer.RecordWrite) {
	t.Helper()
	record, ticket, err := stream.transfer.BeginRecordWrite(wire.MaximumContinuousDataBytes)
	if record.Data == nil || ticket == nil || err != nil {
		t.Fatal("begin physical Data write", err)
	}
	return record, ticket
}

// These local retirement states supply no successful authentication or
// Application outcome. They isolate denial before record interruption.
func TestStreamRetirementSealPrecedesLateRecordFailure(t *testing.T) {
	// Deterministically schedule the old cancellation-before-seal window.
	// A settled state alone cannot stop failRecord from retaining cancellation.
	before, cancelBefore := context.WithCancel(t.Context())
	unsealed := &Stream{ctx: before, cancel: cancelBefore, settled: true}
	oldRecords := &attachmentRecords{}
	unsealed.records = oldRecords
	cancelBefore()
	unsealed.failRecord(oldRecords, context.Canceled)
	if !errors.Is(unsealed.failure, context.Canceled) {
		t.Fatal("control did not reproduce the unsealed cancellation window")
	}
	for _, settled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		stream := &Stream{ctx: ctx, cancel: cancel, settled: settled}
		records := &attachmentRecords{}
		stream.records = records
		stream.sealRetirementLocked(context.Canceled)
		if !stream.closing || ctx.Err() == nil {
			t.Fatal("retirement did not deny effects before interruption")
		}
		lateFailure := errors.New("record read interrupted")
		stream.failRecord(records, lateFailure)
		if !errors.Is(stream.failure, context.Canceled) {
			t.Fatal("retirement lost cancellation", settled, stream.failure)
		}
		if errors.Is(stream.failure, lateFailure) {
			t.Fatal("late record replaced the earlier retirement cause")
		}
	}
}

func TestStreamRetirementSealRetainsOriginalFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	original := errors.New("original authority refused")
	stream := &Stream{ctx: ctx, cancel: cancel, failure: original}
	stream.sealRetirementLocked(context.Canceled)
	stream.failRecord(&attachmentRecords{}, context.Canceled)
	if stream.failure != original {
		t.Fatal("retirement replaced original failure", stream.failure)
	}
}

func TestSettledDeliveryCannotPublishCleanWithoutJoinedPeerClose(t *testing.T) {
	for _, orderly := range []bool{false, true} {
		name := "wait-until-cutoff"
		if orderly {
			name = "local-close"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				owner := &AuthenticatedAttachment{identity: wire.LogicalIdentity{NoNewRecoveryAfter: time.Now().Add(time.Second).Unix()}}
				owner.self = owner
				records := &attachmentRecords{readerDone: make(chan struct{}), writerDone: make(chan struct{})}
				close(records.readerDone)
				stream := &Stream{
					ctx: ctx, cancel: cancel, owner: owner, records: records, transfer: completedTransfer(t), settled: true,
					settledDone: make(chan struct{}), watcherDone: make(chan struct{}),
					outcome: make(chan endpointstream.Outcome, 1), joined: make(chan struct{}),
				}
				stream.self = stream
				close(stream.settledDone)
				if orderly {
					stream.sealRetirementLocked(nil)
				}
				go stream.watchLifetime()
				synctest.Wait()
				select {
				case outcome := <-stream.Done():
					t.Fatal("Application result preceded the original writer join", outcome)
				default:
				}
				close(records.writerDone)
				outcome := <-stream.Done()
				if outcome.Class != endpointstream.IndeterminateFailure || outcome.Reason != "Service Connection did not verify the original JOIN terminal" {
					t.Fatal("missing exact JOIN CLOSE produced a different terminal result", outcome)
				}
				select {
				case <-stream.Joined():
				default:
					t.Fatal("published result did not retain physical join")
				}
				if _, open := <-stream.Done(); open {
					t.Fatal("multiple terminal results published")
				}
				if !errors.Is(stream.Close(), errTerminalCloseMissing) || !orderly && !errors.Is(stream.failure, context.DeadlineExceeded) {
					t.Fatal("retirement did not retain the original cause", stream.failure)
				}
			})
		})
	}
}

func TestTailReaderDistinguishesPartialServiceRecordFromEmptyTLSTail(t *testing.T) {
	prefix := []byte("ardents-service-connection-v3\x00")
	for size := range prefix {
		read := recordio.NewStreamReader(bytes.NewReader(prefix[:size]))
		_, received, err := read.ReadRecord()
		if received != size || terminalTruncation(err, received) != (size == 0) {
			t.Fatal("actual partial record lost plaintext/physical error", size, received, err)
		}
	}
}

// Error classification grants no completion: the caller must separately have
// all authenticated Terminal proofs and exact decoded Route-child evidence.
func TestTerminalTruncationCannotHideAnotherFailure(t *testing.T) {
	for _, err := range []error{io.EOF, io.ErrUnexpectedEOF, errors.Join(io.EOF, io.ErrUnexpectedEOF), errors.Join(errors.Join(io.ErrUnexpectedEOF))} {
		if !terminalTruncation(err, 0) {
			t.Fatal("sole physical truncation refused", err)
		}
	}
	for _, err := range []error{nil, context.Canceled, net.ErrClosed, errIntegrity, wire.ErrInvalidRecord,
		fmt.Errorf("unclassified wrapper: %w", io.EOF),
		errors.Join(io.EOF, context.Canceled), errors.Join(io.ErrUnexpectedEOF, errIntegrity),
		errors.Join(io.EOF, errors.Join(io.ErrUnexpectedEOF, wire.ErrInvalidRecord))} {
		if terminalTruncation(err, 0) {
			t.Fatal("retained failure classified as sole TLS truncation", err)
		}
	}
}

// These ordered controls supply no authority or exact Route CLOSE witness.
func TestTerminalTailReplacementRequiresCurrentControlProofs(t *testing.T) {
	flow := completedTransfer(t)
	stream := &Stream{settled: true, transfer: flow}
	if !stream.terminalTailCompleteLocked() {
		t.Fatal("complete original controls did not permit the separate tail check")
	}
	replacement, err := flow.PrepareReplacement(2, wire.Continuity{})
	if err != nil {
		t.Fatal(err)
	}
	replacement.Commit()
	checkIncomplete := func(boundary string) {
		t.Helper()
		if stream.terminalTailCompleteLocked() {
			t.Fatal("old Application settlement retired incomplete replacement controls", boundary)
		}
	}
	checkIncomplete("replacement")
	finishTerminalRecord(t, flow, false, false)
	checkIncomplete("local Terminal only")
	acceptTerminalRecord(t, flow, wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 2}})
	finishTerminalRecord(t, flow, true, false)
	checkIncomplete("peer receipt missing")
	acceptTerminalRecord(t, flow, wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 2, Terminal: true}})
	finishTerminalRecord(t, flow, true, true)
	checkIncomplete("peer confirmation missing")
	acceptTerminalRecord(t, flow, wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 2, Terminal: true, TerminalConfirmation: true}})
	if !stream.terminalTailCompleteLocked() || !stream.settled {
		t.Fatal("complete replacement controls lost original settlement")
	}
}

func TestPeerConfirmationAllowsWaitingForOriginalWriteButCannotSettleIt(t *testing.T) {
	flow, err := transfer.New(1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := flow.CloseInput(); err != nil {
		t.Fatal(err)
	}
	acceptTerminalRecord(t, flow, wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 1}})
	finishTerminalRecord(t, flow, false, false)
	finishTerminalRecord(t, flow, true, false)
	acceptTerminalRecord(t, flow, wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1, Terminal: true}})
	_, ticket, err := flow.BeginRecordWrite(wire.MaximumDataBytes)
	if err != nil || ticket == nil || flow.PeerConfirmedTerminal() {
		t.Fatal("in-flight write supplied missing peer confirmation", err)
	}
	acceptTerminalRecord(t, flow, wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1, Terminal: true, TerminalConfirmation: true}})
	if !flow.PeerConfirmedTerminal() || flow.DeliveryComplete() {
		t.Fatal("peer confirmation bypassed the writer's return")
	}
	if err := flow.FinishRecordWrite(ticket, io.ErrClosedPipe); !errors.Is(err, io.ErrClosedPipe) || flow.DeliveryComplete() {
		t.Fatal("failed original write produced clean settlement", err)
	}
}

func completedTransfer(t *testing.T) *transfer.State {
	t.Helper()
	flow, err := transfer.New(1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := flow.CloseInput(); err != nil {
		t.Fatal(err)
	}
	acceptTerminalRecord(t, flow, wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 1}})
	finishTerminalRecord(t, flow, false, false)
	finishTerminalRecord(t, flow, true, false)
	acceptTerminalRecord(t, flow, wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1, Terminal: true}})
	finishTerminalRecord(t, flow, true, true)
	acceptTerminalRecord(t, flow, wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1, Terminal: true, TerminalConfirmation: true}})
	if !flow.DeliveryComplete() {
		t.Fatal("fixture did not complete the terminal exchange")
	}
	return flow
}

func finishTerminalRecord(t *testing.T, flow *transfer.State, acknowledgement, confirmation bool) {
	t.Helper()
	record, ticket, err := flow.BeginRecordWrite(wire.MaximumDataBytes)
	if err != nil || ticket == nil {
		t.Fatal("missing original control record", err)
	}
	if acknowledgement {
		if record.Acknowledgement == nil || !record.Acknowledgement.Terminal || record.Acknowledgement.TerminalConfirmation != confirmation {
			t.Fatal("unexpected control acknowledgement", record)
		}
	} else if record.Terminal == nil {
		t.Fatal("expected Terminal", record)
	}
	if flow.DeliveryComplete() {
		t.Fatal("control write became complete before physical result")
	}
	if err := flow.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
}

func acceptTerminalRecord(t *testing.T, flow *transfer.State, record wire.Record) {
	t.Helper()
	if err := flow.AcceptRecord(record); err != nil {
		t.Fatal("apply terminal control", err)
	}
}

func TestStreamFailureReasonRetainsOriginalLossWithoutPrivateError(t *testing.T) {
	err := recoveryFailure(errors.Join(io.ErrUnexpectedEOF, errors.New("private value")), errRecoveryExhausted)
	if got := StreamFailureReason(err); got != "Service Connection recovery bound reached after the original attachment was truncated" {
		t.Fatal(got)
	}
}

func TestExpiredRecoveryRetainsOriginalLossThroughJoinedRetirement(t *testing.T) {
	for _, test := range []struct {
		name                 string
		cutoff, lastProgress time.Duration
	}{
		{"idle deadline", time.Minute, -20 * time.Second},
		{"absolute cutoff after last progress", -time.Second, -2 * time.Second},
		{"absolute cutoff before last progress", -2 * time.Second, -time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				now := time.Now()
				owner := &AuthenticatedAttachment{
					identity: wire.LogicalIdentity{NoNewRecoveryAfter: now.Add(test.cutoff).Unix()},
					// Only the original record actors need to join in this fixture.
					role: wire.RolePublisher,
				}
				owner.self = owner
				stream := newContinuousTestStream(t, t.Context(), owner, nil)
				stream.lastProgress = now.Add(test.lastProgress)
				records := stream.records
				original := fmt.Errorf("private original detail: %w", io.ErrUnexpectedEOF)
				stream.mu.Lock()
				err := stream.beginRecoveryEpisodeLocked(records.generation, original)
				stream.mu.Unlock()
				if !errors.Is(err, errRecoveryExhausted) || RecoveryAttachmentCause(err) != original {
					t.Fatalf("expired recovery did not retain the original loss: %v", err)
				}
				// The record actor submits the refusal to the ordinary failure path.
				stream.failRecord(records, errors.Join(original, err))
				close(records.readerDone)
				go stream.watchLifetime()
				writerHeld := true
				defer func() {
					if writerHeld {
						close(records.writerDone)
					}
				}()
				synctest.Wait()
				select {
				case outcome := <-stream.Done():
					t.Fatal("terminal result preceded the writer join", outcome)
				default:
				}
				close(records.writerDone)
				writerHeld = false
				if outcome := <-stream.Done(); outcome.Class != endpointstream.IndeterminateFailure ||
					outcome.Reason != "Service Connection recovery bound reached after the original attachment was truncated" {
					t.Fatal("terminal result lost the safe original cause", outcome)
				}
				if err := stream.Close(); RecoveryAttachmentCause(err) != original || !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatal("joined Close lost the original cause", err)
				}
				if err := stream.JoinedCleanup(); err != nil {
					t.Fatal("logical refusal changed the physical cleanup result", err)
				}
				if _, open := <-stream.Done(); open {
					t.Fatal("terminal result published twice")
				}
			})
		})
	}
}

func TestRecoveryFailureKeepsOriginalAttachmentCause(t *testing.T) {
	original := errors.New("original attachment refused")
	err := recoveryFailure(original, errRecoveryExhausted)
	if !errors.Is(err, original) || !errors.Is(err, errRecoveryExhausted) {
		t.Fatal(err)
	}
}

func TestRecoveryAttachmentCauseExcludesReplacementRefusal(t *testing.T) {
	original := errors.New("original attachment refused")
	err := recoveryFailure(original, errRecoveryExhausted)
	if !errors.Is(err, original) || !errors.Is(err, errRecoveryExhausted) || RecoveryAttachmentCause(err) != original {
		t.Fatal(err)
	}
	attempt := errors.New("replacement attempt refused")
	err = recoveryFailure(original, errors.Join(errRecoveryExhausted, attempt))
	if !errors.Is(err, attempt) || RecoveryAttachmentCause(err) != original {
		t.Fatal(err)
	}
	if cause := RecoveryAttachmentCause(recoveryFailure(nil, errors.Join(errRecoveryExhausted, attempt))); cause != nil {
		t.Fatal("replacement refusal became the original loss", cause)
	}
}

func TestUnknownStreamFailureDoesNotExposePrivateReason(t *testing.T) {
	private := errors.New("private synthetic diagnostic")
	for _, err := range []error{private, fmt.Errorf("wrapped: %w", private), errors.Join(private, errors.New("other detail"))} {
		if got := StreamFailureReason(err); got != "" {
			t.Fatal("unknown cause projected to public reason", got)
		}
	}
	if got := StreamFailureReason(errors.Join(private, io.ErrUnexpectedEOF)); got != "Service Connection was truncated" {
		t.Fatal("known category lost", got)
	}
}

// This starts at the replacement flight boundary and uses genuine proposal
// rejection and ticket accounting without authorizing a replacement stream.
func TestInitiatorReplacementRejectionRetainsFirstSetupFailure(t *testing.T) {
	submissionFailure := errors.New("matching Submission refused the replacement")
	joinFailure := errors.New("JOIN refused the replacement")
	physicalFailure := errors.New("original replacement acquisition cleanup failed")
	for _, tc := range []struct {
		name  string
		first error
	}{
		{"Submission first", submissionFailure},
		{"JOIN first", joinFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			episode, err := transfer.NewRecoveryEpisode(1, now, now.Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := episode.Begin(1, now)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithDeadline(t.Context(), ticket.Deadline())
			defer cancel()
			stream := &Stream{owner: &AuthenticatedAttachment{}, recovery: episode}
			proposal := &initiatorReplacement{stream: stream, ticket: ticket, ctx: ctx, cancel: cancel,
				prepared: make(chan struct{})}
			stream.initiatorProposal = proposal
			interrupted := make(chan struct{})
			joinStarted := make(chan struct{})
			proposal.failure = runInitiatorSetupFlights(ctx, func() error {
				close(interrupted)
				return physicalFailure
			}, func(ctx context.Context) error {
				<-joinStarted
				if tc.first == submissionFailure {
					return submissionFailure
				}
				<-ctx.Done()
				return ctx.Err()
			}, func() error {
				close(joinStarted)
				if tc.first == joinFailure {
					return joinFailure
				}
				<-interrupted
				return context.Canceled
			})
			if ctx.Err() != nil {
				t.Fatal("private flight interruption reached the proposal context", ctx.Err())
			}
			close(proposal.prepared)
			err = proposal.close()
			if !errors.Is(err, tc.first) || !errors.Is(err, physicalFailure) || errors.Is(err, context.Canceled) {
				t.Fatal("replacement rejection changed the original setup failure", err)
			}
			if episode.Owns(ticket) || stream.initiatorProposal != nil {
				t.Fatal("joined rejection did not return the original proposal")
			}
		})
	}
}
