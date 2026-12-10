package transfer

import (
	"bytes"
	"io"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// receiveLedger retains one ordered direction through physical replacement.
// One bounded buffer holds both unread Application bytes and comparison history;
// consuming bytes moves the cursor without duplicating the retained payload.
// Fresh bytes that arrive while unread capacity is exhausted wait in one
// deferred range beyond next until Application reads admit them. The stream
// owns synchronization, authenticated generation and live authority, and bounds
// how long its reader keeps decoding behind that range.
type receiveLedger struct {
	queueMetric        measurement.Gauge
	generation, limit  uint64
	base, next, readAt uint64
	data               []byte // Allocated on first accepted Data, retained for replay.
	dataLimit          int
	pending            []byte // Fresh decoded bytes beyond next, in wire order.
	terminal           bool   // The peer closed this direction and nothing is deferred.
	peerClosed         bool
	peerOffset         uint64
}

func newReceiveLedger(generation, limit uint64) (*receiveLedger, error) {
	if generation == 0 || limit == 0 {
		return nil, ErrIntegrity
	}
	return &receiveLedger{queueMetric: measurement.Track(runtimeevent.ConnectionReceiveBytes), generation: generation, limit: limit,
		dataLimit: wire.MaximumDataBytes}, nil
}

// The same absolute offset addresses the same slot across Attachments. A wire
// record or Application read spans at most two contiguous slices.
func windowSpans(window []byte, offset uint64, size int) ([]byte, []byte) {
	start := int(offset % uint64(len(window)))
	first := min(size, len(window)-start)
	return window[start : start+first], window[:size-first]
}

// accept checks the complete duplicate prefix before admitting any fresh suffix.
// Reliable ordered Attachments and serialized replay cannot create forward gaps.
// Every contradiction refuses before fresh-byte admission. A full unread queue
// defers the fresh suffix beyond next, unacknowledged, and reports
// ErrBackpressure: the bytes are retained, so the caller never retries them.
func (ledger *receiveLedger) accept(value wire.Data) error {
	if value.AttachmentGeneration != ledger.generation || len(value.Payload) == 0 || len(value.Payload) > ledger.dataLimit ||
		uint64(len(value.Payload)) > ^uint64(0)-value.Offset {
		return ErrIntegrity
	}
	end := value.Offset + uint64(len(value.Payload))
	received := ledger.next + uint64(len(ledger.pending))
	if end > ledger.limit || value.Offset > received || value.Offset < ledger.base {
		return ErrIntegrity
	}
	// Below next the ring retains comparison history; deferred bytes repeat pending.
	if duplicateEnd := min(end, ledger.next); duplicateEnd > value.Offset {
		prior, wrapped := windowSpans(ledger.data, value.Offset, int(duplicateEnd-value.Offset))
		if !bytes.Equal(prior, value.Payload[:len(prior)]) || !bytes.Equal(wrapped, value.Payload[len(prior):duplicateEnd-value.Offset]) {
			return ErrIntegrity
		}
	}
	if deferredEnd := min(end, received); deferredEnd > ledger.next {
		repeated := max(ledger.next, value.Offset)
		if !bytes.HasPrefix(ledger.pending[repeated-ledger.next:], value.Payload[repeated-value.Offset:deferredEnd-value.Offset]) {
			return ErrIntegrity
		}
	}
	if end <= received {
		return nil
	}
	if ledger.peerClosed {
		return ErrIntegrity
	}
	fresh := value.Payload[received-value.Offset:]
	ledger.queueMetric.Add(int64(len(fresh)))
	if len(ledger.pending) > 0 || uint64(len(fresh)) > logicalQueueLimit-(ledger.next-ledger.readAt) {
		ledger.pending = append(ledger.pending, fresh...)
		return ErrBackpressure
	}
	// The unread-capacity check permits overwriting only consumed history.
	if ledger.data == nil {
		ledger.data = make([]byte, logicalQueueLimit)
	}
	first, second := windowSpans(ledger.data, ledger.next, len(fresh))
	copy(first, fresh)
	copy(second, fresh[len(first):])
	ledger.advance(len(fresh))
	return nil
}

// advance joins bytes to the unread queue and retires consumed history.
func (ledger *receiveLedger) advance(size int) {
	ledger.next += uint64(size)
	if end := ledger.next; end > logicalQueueLimit {
		ledger.base = end - logicalQueueLimit
	}
}

// dropPending forgets the deferred range together with the peer's close behind it.
func (ledger *receiveLedger) dropPending() {
	ledger.queueMetric.Decrease(uint64(len(ledger.pending)))
	clear(ledger.pending)
	ledger.pending = nil
	ledger.peerClosed, ledger.peerOffset = false, 0
}

// admit moves deferred bytes into the space that Application consumption freed.
// The peer's EOF follows its last byte.
func (ledger *receiveLedger) admit() {
	size := min(len(ledger.pending), int(logicalQueueLimit-(ledger.next-ledger.readAt)))
	if size <= 0 {
		return
	}
	first, second := windowSpans(ledger.data, ledger.next, size)
	copy(first, ledger.pending)
	copy(second, ledger.pending[len(first):size])
	ledger.advance(size)
	if ledger.pending = ledger.pending[size:]; len(ledger.pending) == 0 {
		ledger.pending = nil
		ledger.terminal = ledger.peerClosed
	}
}

// read presents each accepted byte once. EOF requires authenticated Terminal;
// an empty active queue supplies no synthetic Application EOF. Consumption
// admits deferred bytes at once, so their acknowledgement does not wait for a
// later Application read.
func (ledger *receiveLedger) read(destination []byte) (int, error) {
	ledger.admit()
	n, err := ledger.readSize(len(destination))
	if n == 0 {
		return 0, err
	}
	first, second := windowSpans(ledger.data, ledger.readAt, n)
	copy(destination, first)
	copy(destination[len(first):], second)
	ledger.readAt += uint64(n)
	ledger.queueMetric.Add(-int64(n))
	ledger.admit()
	return n, err
}

// A reader plans its handoff without exposing or copying private bytes.
func (ledger *receiveLedger) readSize(capacity int) (int, error) {
	if capacity <= 0 {
		return 0, nil
	}
	if ledger.readAt == ledger.next {
		if ledger.terminal {
			return 0, io.EOF
		}
		return 0, nil
	}
	return int(min(uint64(capacity), ledger.next-ledger.readAt)), nil
}

// closeInput records the peer's closed direction at the end of every deferred
// byte. That direction admits no fresh Data afterwards, while its EOF surfaces
// only once the last deferred byte has entered the unread queue.
func (ledger *receiveLedger) closeInput(value wire.Terminal) error {
	if value.AttachmentGeneration != ledger.generation || value.Offset != ledger.next+uint64(len(ledger.pending)) ||
		ledger.peerClosed && ledger.peerOffset != value.Offset {
		return ErrIntegrity
	}
	ledger.peerClosed, ledger.peerOffset = true, value.Offset
	ledger.terminal = len(ledger.pending) == 0
	return nil
}

// replace follows authenticated Continuity, after joining the old receiver.
// The sender must still retain every byte not yet received here. Nothing
// resets the accepted or Application cursors, Terminal or workload counter.
func (ledger *receiveLedger) replace(generation, peerSendBase, peerSendEnd uint64) error {
	if err := ledger.checkReplacement(generation, peerSendBase, peerSendEnd); err != nil {
		return err
	}
	ledger.generation = generation
	return nil
}

// A retiring Attachment leaves no deferred bytes: recovery drops them for the
// peer's replay before any replacement is prepared.
func (ledger *receiveLedger) checkReplacement(generation, peerSendBase, peerSendEnd uint64) error {
	if !ReplacementGenerationAllowed(ledger.generation, generation) || peerSendBase > ledger.next || peerSendEnd < ledger.next || peerSendEnd > ledger.limit ||
		len(ledger.pending) > 0 || ledger.terminal && peerSendEnd != ledger.next {
		return ErrIntegrity
	}
	return nil
}

func (ledger *receiveLedger) retireObservation() {
	ledger.queueMetric.Decrease(ledger.next - ledger.readAt + uint64(len(ledger.pending)))
	ledger.queueMetric = measurement.Gauge{}
}
