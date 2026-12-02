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
// The stream owns synchronization, authenticated generation and live authority.
type receiveLedger struct {
	queueMetric        measurement.Gauge
	generation, limit  uint64
	base, next, readAt uint64
	data               []byte
	dataLimit          int
	terminal           bool
}

func newReceiveLedger(generation, limit uint64) (*receiveLedger, error) {
	if generation == 0 || limit == 0 {
		return nil, ErrIntegrity
	}
	return &receiveLedger{queueMetric: measurement.Track(runtimeevent.ConnectionReceiveBytes), generation: generation, limit: limit,
		data: make([]byte, logicalQueueLimit), dataLimit: wire.MaximumDataBytes}, nil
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
// A capacity refusal changes neither the byte counters nor comparison history;
// the stream must wait for Application consumption before retrying this record.
func (ledger *receiveLedger) accept(value wire.Data) error {
	if value.AttachmentGeneration != ledger.generation || len(value.Payload) == 0 || len(value.Payload) > ledger.dataLimit ||
		uint64(len(value.Payload)) > ^uint64(0)-value.Offset {
		return ErrIntegrity
	}
	end := value.Offset + uint64(len(value.Payload))
	if end > ledger.limit || value.Offset > ledger.next || value.Offset < ledger.base {
		return ErrIntegrity
	}
	duplicateEnd := min(end, ledger.next)
	duplicateSize := duplicateEnd - value.Offset
	prior, wrapped := windowSpans(ledger.data, value.Offset, int(duplicateSize))
	if !bytes.Equal(prior, value.Payload[:len(prior)]) || !bytes.Equal(wrapped, value.Payload[len(prior):duplicateSize]) {
		return ErrIntegrity
	}
	if end <= ledger.next {
		return nil
	}
	if ledger.terminal {
		return ErrIntegrity
	}
	fresh := value.Payload[duplicateSize:]
	if uint64(len(fresh)) > logicalQueueLimit-(ledger.next-ledger.readAt) {
		return ErrBackpressure
	}
	// The unread-capacity check permits overwriting only consumed history.
	first, second := windowSpans(ledger.data, ledger.next, len(fresh))
	copy(first, fresh)
	copy(second, fresh[len(first):])
	if end > logicalQueueLimit {
		ledger.base = end - logicalQueueLimit
	}
	ledger.queueMetric.Add(int64(len(fresh)))
	ledger.next = end
	return nil
}

// read presents each accepted byte once. EOF requires authenticated Terminal;
// an empty active queue supplies no synthetic Application EOF.
func (ledger *receiveLedger) read(destination []byte) (int, error) {
	n, err := ledger.readSize(len(destination))
	first, second := windowSpans(ledger.data, ledger.readAt, n)
	copy(destination, first)
	copy(destination[len(first):], second)
	ledger.readAt += uint64(n)
	ledger.queueMetric.Add(-int64(n))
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

func (ledger *receiveLedger) closeInput(value wire.Terminal) error {
	if value.AttachmentGeneration != ledger.generation || value.Offset != ledger.next {
		return ErrIntegrity
	}
	ledger.terminal = true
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

func (ledger *receiveLedger) checkReplacement(generation, peerSendBase, peerSendEnd uint64) error {
	if !ReplacementGenerationAllowed(ledger.generation, generation) || peerSendBase > ledger.next || peerSendEnd < ledger.next || peerSendEnd > ledger.limit ||
		ledger.terminal && peerSendEnd != ledger.next {
		return ErrIntegrity
	}
	return nil
}

func (ledger *receiveLedger) retireObservation() {
	ledger.queueMetric.Decrease(ledger.next - ledger.readAt)
	ledger.queueMetric = measurement.Gauge{}
}
