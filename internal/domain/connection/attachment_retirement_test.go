package connection

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// A refused final commit cannot turn physical success into logical progress.
func TestAttachmentAbandonAfterRefusal(t *testing.T) {
	for _, kind := range []string{"data", "terminal", "receipt", "confirmation"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				for _, expired := range []bool{false, true} {
					ledger := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
					w := pendingLimitedWrite(t, ledger, kind)
					limitedOK(t, ledger.Detach(1))
					if expired {
						time.Sleep(limitedCutoff)
					} else {
						ledger.seal(context.Canceled)
					}
					before := ledger.flow.Progress()
					ledger.abandonWrite(w, nil)
					if before != ledger.flow.Progress() {
						t.Error("refused completion advanced the ledger", kind, expired)
					}
					if w.Record.Data != nil && !bytes.Equal(w.Record.Data.Payload, []byte{0, 0, 0}) {
						t.Error("snapshot not cleared")
					}
					if ledger.writer != nil || !ledger.Retire() {
						t.Fatal("writer did not release its loan")
					}
				}
			})
		})
	}
}

// Drive each possible first observer of the same absolute deadline. No
// successful physical or Application authority is supplied by this fixture.
func TestAttachmentFirstExpiryObserver(t *testing.T) {
	for _, first := range []string{"write", "close", "timer", "peer-led"} {
		t.Run(first, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var ledger *limitedStream
				if first == "peer-led" {
					ledger = startLimited(t, new(LimitedOwner), wire.RolePublisher)
					r, err := ledger.BeginRecord(1)
					limitedOK(t, err)
					limitedOK(t, ledger.ensureRecovery(1, nil))
					if !errors.Is(ledger.EndRecord(r, transfer.LimitedRecord{}, io.ErrClosedPipe), io.ErrClosedPipe) || ledger.lossCause() != io.ErrClosedPipe {
						t.Fatal("missing forced interruption")
					}
				} else {
					ledger = startLimited(t, new(LimitedOwner), wire.RoleInitiator)
					limitedOK(t, ledger.ensureRecovery(1, io.ErrUnexpectedEOF))
					p, _, err := ledger.BeginReplacement(0)
					limitedOK(t, err)
					limitedOK(t, ledger.installReplacementAck(p, wire.Continuity{Role: wire.RolePublisher, AttachmentGeneration: 2}, nil))
				}
				deadline := ledger.episodeDeadline()
				var err error
				stream := newContinuousTestStream(t, t.Context(), &AuthenticatedAttachment{}, nil)
				stream.transfer = nil
				rec := newAttachmentRecords(ledger.generation(), attachmentIO{})
				stream.records = rec
				stream.service = &limitedService{stream: stream, ledger: ledger, attachmentRecords: rec}
				close(rec.readerDone)
				close(rec.writerDone)
				close(stream.watcherDone)
				time.Sleep(time.Until(deadline))
				switch first {
				case "write":
					_, _, err = ledger.writeStep(stream.ctx, []byte("later"))
				case "close":
					_, _, err = ledger.closeStep(stream.ctx)
				case "timer":
					stream.waitRecoveryBound(rec, deadline, nil, io.ErrUnexpectedEOF)
					err = errRecoveryExhausted
				case "peer-led":
					// The physical error of a forced interruption supplies no loss.
					rec.retiring = true
					err = errRecoveryExhausted
				}
				if !errors.Is(err, errRecoveryExhausted) {
					t.Fatal("deadline not observed", err)
				}
				stream.mu.Lock()
				stream.sealRetirementLocked(err)
				stream.mu.Unlock()
				stream.waitRecoveryBound(rec, deadline, nil, rec.recoveryCause)
				outcome := stream.Close()
				var want error = io.ErrUnexpectedEOF
				if first == "peer-led" {
					want = nil
				}
				if !errors.Is(outcome, errRecoveryExhausted) || RecoveryAttachmentCause(outcome) != want {
					t.Fatalf("expiry via %s returned %v, original %v", first, outcome, RecoveryAttachmentCause(outcome))
				}
				checkLimitedMemory(t, 0, 0, 0)
			})
		})
	}
}
