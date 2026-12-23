package connection

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// The reader and writer can both be inside TLS after the Reader installs
// locally. No Application operation, record completion or poll drives expiry.
func TestAttachmentConfirmationBound(t *testing.T) {
	for _, what := range []string{"blocked", "confirmed", "canceled", "another-loss"} {
		t.Run(what, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ledger := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
				limitedOK(t, ledger.ensureRecovery(1, io.ErrUnexpectedEOF))
				p, _, err := ledger.BeginReplacement(0)
				limitedOK(t, err)
				time.Sleep(2 * time.Second)
				limitedOK(t, ledger.installReplacementAck(p, wire.Continuity{Role: wire.RolePublisher, AttachmentGeneration: 2}, nil))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				rec := newAttachmentRecords(2, attachmentIO{})
				stream := &Stream{ctx: ctx, cancel: cancel, records: rec}
				stream.self = stream
				service := &limitedService{stream: stream, ledger: ledger, attachmentRecords: rec}
				stream.service = service
				stream.mu.Lock()
				stream.watchConfirmationLocked(service)
				stream.mu.Unlock()
				writer := nextLimited(t, ledger, 2)
				reader, err := ledger.BeginRecord(2)
				limitedOK(t, err)
				time.Sleep(time.Until(p.Deadline()) - time.Nanosecond)
				if stream.ctx.Err() != nil {
					t.Fatal("interrupted before original deadline")
				}
				switch what {
				case "confirmed":
					limitedOK(t, ledger.Finish(writer, nil))
					limitedOK(t, ledger.EndRecord(reader, limitedPair(2, 0, 262144), nil))
				case "canceled":
					stream.Stop()
				case "another-loss":
					limitedOK(t, ledger.Detach(2))
					if ledger.lossCause() != io.ErrUnexpectedEOF || !ledger.episodeDeadline().Equal(p.Deadline()) {
						t.Fatal("restarted the episode")
					}
				}
				synctest.Wait()
				time.Sleep(time.Nanosecond)
				synctest.Wait()
				stream.recoveryUsers.Wait()
				switch what {
				case "confirmed":
					if stream.closing || stream.ctx.Err() != nil {
						t.Fatal("stale deadline closed the stream")
					}
				case "canceled":
					if !errors.Is(stream.failure, context.Canceled) {
						t.Fatal("overwrote cancellation", stream.failure)
					}
				case "blocked", "another-loss":
					if stream.ctx.Err() == nil || !errors.Is(stream.failure, transfer.ErrRecoveryExhausted) || RecoveryAttachmentCause(stream.failure) != io.ErrUnexpectedEOF {
						t.Fatal("blocked physical operations extended the original deadline", stream.failure)
					}
				}
				if what != "confirmed" {
					checkLimitedMemory(t, 1, 0, 0)
					if ledger.Retire() {
						t.Fatal("released base before actor completion")
					}
					ledger.abandonRecord(reader)
					ledger.abandonWrite(writer, io.ErrClosedPipe)
				}
				if !ledger.Retire() {
					t.Fatal("failed to retire")
				}
				checkLimitedMemory(t, 0, 0, 0)
			})
		})
	}
}

// Both the old physical join and final close must see the original results.
func TestAttachmentGenerationJoinsActualActors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old := newAttachmentRecords(1, attachmentIO{})
		service := &limitedService{attachmentRecords: old}
		next := newAttachmentRecords(2, attachmentIO{})
		done := make(chan error, 1)
		go func() { done <- old.join() }()
		service.readerResult = io.ErrUnexpectedEOF
		close(service.readerDone)
		close(next.readerDone)
		close(next.writerDone)
		synctest.Wait()
		if len(done) != 0 {
			t.Fatal("unrelated actors released a generation")
		}
		service.writerResult = io.ErrShortWrite
		close(service.writerDone)
		err := <-done
		if !errors.Is(err, io.ErrShortWrite) || !errors.Is(err, io.ErrUnexpectedEOF) || next.join() != nil {
			t.Fatal("lost or misattributed physical results", err)
		}
	})
}
