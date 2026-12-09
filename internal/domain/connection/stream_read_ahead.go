package connection

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// readStep is the record reader's next action after one locked decision.
type readStep struct {
	finished bool            // The actor exits.
	retire   bool            // The authenticated Terminal authorized retirement.
	changed  <-chan struct{} // nil: decode the next record.
	err      error
}

// readRecordLocked applies one decoded record. An acknowledgement behind a
// Data record that the full unread queue deferred is never delayed. Deferred
// bytes then hold the next decode until an Application write awaits
// acknowledgements and the deferred range stays within its bound.
func (stream *Stream) readRecordLocked(record wire.Record) readStep {
	before := stream.transfer.Progress()
	if err := stream.acceptRecordLocked(record); err != nil && !errors.Is(err, transfer.ErrBackpressure) {
		return readStep{err: err}
	}
	stream.noteRecordProgressLocked(before)
	return stream.readBehindLocked()
}

// readBehindLocked re-decides after a wakeup behind deferred bytes. Without
// acknowledgement demand the reader leaves the next record on its Attachment,
// exactly as it left the waiting record itself.
func (stream *Stream) readBehindLocked() readStep {
	deferred := stream.transfer.ReceiveDeferred()
	if deferred > 0 && (!stream.writeAwaitsACK || !stream.readAheadRoomLocked(deferred)) {
		return readStep{changed: stream.changeLocked(recordReadReady)}
	}
	return readStep{}
}

// readAheadRoomLocked reports whether one more Data record fits the bound on
// deferred bytes: one peer replay window plus the record being decoded. The
// peer can never have more unacknowledged bytes in flight than that window.
// An expanded window comes from the same owner budget as an expanded sender.
func (stream *Stream) readAheadRoomLocked(deferred int) bool {
	limit := wire.MaximumDataBytes
	if stream.continuous {
		limit = wire.MaximumContinuousDataBytes
	}
	if deferred+limit <= transfer.ReceiveReadAhead(stream.readAheadReserved, limit) {
		return true
	}
	if !stream.readAheadReserved && stream.replayBudget != nil && stream.replayBudget.reserve() {
		stream.readAheadReserved = true
	}
	return deferred+limit <= transfer.ReceiveReadAhead(stream.readAheadReserved, limit)
}

// readTailLocked applies the decoded end of this Attachment. A clean
// truncation never retires behind deferred bytes: settlement requires their
// delivery, so the peer's confirmation keeps the reader waiting for it.
func (stream *Stream) readTailLocked(records *attachmentRecords, readErr error, received int, peerCloseErr error) readStep {
	if terminalTruncation(readErr, received) && peerCloseErr == nil {
		if stream.terminalTailCompleteLocked() && stream.readEOF {
			return readStep{finished: true, retire: true}
		}
		if stream.transfer.PeerConfirmedTerminal() {
			return readStep{changed: stream.changeLocked(recordReadReady)}
		}
	}
	if !errors.Is(readErr, wire.ErrInvalidRecord) && (stream.publisherRoute != nil || stream.initiatorRoute != nil) {
		if err := stream.startRecoveryLocked(records, readErr); err != nil {
			return readStep{err: errors.Join(readErr, err)}
		}
		return readStep{finished: true}
	}
	return readStep{err: readErr}
}
