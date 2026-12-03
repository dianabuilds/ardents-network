package transfer

import (
	"errors"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

const (
	logicalQueueLimit   = 256 << 10
	expandedReplayBytes = 4 << 20
)

// sendLedger owns one direction's accepted bytes across every Attachment.
// The surrounding stream serializes calls and checks original live authority
// before admission and after physical I/O. This ledger grants no authority.
type sendLedger struct {
	retainedMetric, queueMetric measurement.Gauge
	generation, limit           uint64
	base, end, next, exposedEnd uint64
	firstSent, capacity         uint64
	data                        []byte
	closed                      bool
	active                      *dataWrite
	dataLimit                   int
}

type dataWrite struct {
	self       *dataWrite
	owner      *sendLedger
	generation uint64
	record     wire.Data
	consumed   bool
}

func newSendLedger(generation, limit uint64) (*sendLedger, error) {
	if generation == 0 || limit == 0 {
		return nil, ErrIntegrity
	}
	return &sendLedger{
		retainedMetric: measurement.Track(runtimeevent.ConnectionSendBytes),
		queueMetric:    measurement.Track(runtimeevent.ConnectionUnsentBytes),
		generation:     generation, limit: limit, capacity: logicalQueueLimit, dataLimit: wire.MaximumDataBytes,
	}, nil
}

func (ledger *sendLedger) accept(payload []byte) error {
	if err := ledger.checkAccept(len(payload)); err != nil {
		return err
	}
	if ledger.data == nil {
		ledger.data = make([]byte, min(ledger.limit, ledger.capacity))
	}
	storeWindow(ledger.data, ledger.end, payload)
	ledger.end += uint64(len(payload))
	ledger.queueMetric.Increase(uint64(len(payload)))
	ledger.retainedMetric.Increase(uint64(len(payload)))
	return nil
}

// Admission planning changes neither accepted bytes nor the replay cursor.
// The Stream performs accept only after its original final handoff fences.
func (ledger *sendLedger) checkAccept(size int) error {
	if ledger.closed || size <= 0 || size > ledger.dataLimit ||
		uint64(size) > ^uint64(0)-ledger.end || ledger.end+uint64(size) > ledger.limit {
		return ErrIntegrity
	}
	unsent, replay := ledger.space()
	if uint64(size) > min(unsent, replay) {
		return ErrBackpressure
	}
	return nil
}

func (ledger *sendLedger) space() (unsent, replay uint64) {
	return logicalQueueLimit - (ledger.end - ledger.firstSent), ledger.capacity - (ledger.end - ledger.base)
}

// growReplay keeps absolute offsets and moves only the bytes still retained.
// The Stream already holds the additional storage reservation.
func (ledger *sendLedger) growReplay() {
	next := make([]byte, expandedReplayBytes)
	first, second := windowSpans(ledger.data, ledger.base, int(ledger.end-ledger.base))
	storeWindow(next, ledger.base, first)
	storeWindow(next, ledger.base+uint64(len(first)), second)
	ledger.data, ledger.capacity = next, expandedReplayBytes
}

func storeWindow(window []byte, offset uint64, payload []byte) {
	first, second := windowSpans(window, offset, len(payload))
	copy(first, payload)
	copy(second, payload[len(first):])
}

func (ledger *sendLedger) closeInput() uint64 {
	ledger.closed = true
	return ledger.end
}

// beginWrite replays retained bytes before admitting a later physical write.
// Copying the record prevents a concurrent ACK from changing its payload.
func (ledger *sendLedger) beginWrite(dataLimit int) (*dataWrite, error) {
	if ledger.active != nil {
		return nil, errors.New("data writer already retained")
	}
	if ledger.next == ledger.end {
		return nil, nil
	}
	if ledger.next < ledger.base || ledger.next > ledger.end || dataLimit <= 0 || dataLimit > ledger.dataLimit {
		return nil, ErrIntegrity
	}
	size := min(ledger.end-ledger.next, uint64(dataLimit))
	first, second := windowSpans(ledger.data, ledger.next, int(size))
	payload := make([]byte, int(size))
	copy(payload, first)
	copy(payload[len(first):], second)
	ticket := &dataWrite{owner: ledger, generation: ledger.generation, record: wire.Data{
		AttachmentGeneration: ledger.generation, Offset: ledger.next,
		Payload: payload,
	}}
	ticket.self = ticket
	ledger.active = ticket
	ledger.exposedEnd = max(ledger.exposedEnd, ledger.next+size)
	return ticket, nil
}

func (ledger *sendLedger) finishWrite(ticket *dataWrite, physicalErr error) (current bool, err error) {
	if ticket == nil || ticket.self != ticket || ticket.owner != ledger || ticket.consumed {
		return false, ErrIntegrity
	}
	if ticket.generation != ledger.generation {
		ticket.consumed = true
		return false, physicalErr
	}
	if ledger.active != ticket {
		return false, ErrIntegrity
	}
	ticket.consumed = true
	ledger.active = nil
	if physicalErr == nil {
		ledger.next = max(ledger.next, ticket.record.Offset+uint64(len(ticket.record.Payload)))
		ledger.markSent(ledger.next)
	}
	return true, physicalErr
}

// acknowledge requires the authenticated current generation and a range that
// has actually entered its physical writer, including an in-flight write.
func (ledger *sendLedger) acknowledge(generation, offset uint64) error {
	if generation != ledger.generation || offset > ledger.end || offset > ledger.exposedEnd {
		return ErrIntegrity
	}
	if offset <= ledger.base {
		return nil
	}
	// Confirmed slots become available for the next write. The live suffix
	// stays at its original absolute offsets in the replay window.
	ledger.retainedMetric.Decrease(offset - ledger.base)
	ledger.base = offset
	ledger.next = max(ledger.next, offset)
	ledger.markSent(offset)
	return nil
}

func (ledger *sendLedger) markSent(offset uint64) {
	if offset > ledger.firstSent {
		ledger.queueMetric.Decrease(offset - ledger.firstSent)
		ledger.firstSent = offset
	}
}

// replace is an authenticated Continuity commit, performed by the surrounding
// stream after joining the old writer. It never clears accepted byte counters,
// extends the byte limit, or repeats the Application request.
func (ledger *sendLedger) replace(generation, peerReceiveNext uint64) error {
	if err := ledger.checkReplacement(generation, peerReceiveNext); err != nil {
		return err
	}
	if err := ledger.acknowledge(ledger.generation, peerReceiveNext); err != nil {
		return err
	}
	ledger.generation = generation
	ledger.next = ledger.base
	// Continuity commits exactly the peer's retained ReceiveNext. An old
	// Attachment's writer exposure cannot authorize a larger ACK in this
	// generation before the suffix enters its own replay writer.
	ledger.exposedEnd = ledger.base
	ledger.active = nil
	return nil
}

func (ledger *sendLedger) checkReplacement(generation, peerReceiveNext uint64) error {
	if !ReplacementGenerationAllowed(ledger.generation, generation) || peerReceiveNext < ledger.base ||
		peerReceiveNext > ledger.exposedEnd || peerReceiveNext > ledger.end {
		return ErrIntegrity
	}
	return nil
}

func (ledger *sendLedger) retireObservation() {
	ledger.retainedMetric.Decrease(ledger.end - ledger.base)
	ledger.queueMetric.Decrease(ledger.end - ledger.firstSent)
	ledger.retainedMetric = measurement.Gauge{}
	ledger.queueMetric = measurement.Gauge{}
}

// prepareReplacement stages cursor changes under the same Stream lock.
// Replacing an Attachment gives the next cursors ownership of the same window.
func (ledger *sendLedger) prepareReplacement(generation, peerReceiveNext uint64) (*sendLedger, error) {
	next := *ledger
	next.retainedMetric, next.queueMetric = measurement.Gauge{}, measurement.Gauge{}
	if err := next.replace(generation, peerReceiveNext); err != nil {
		return nil, err
	}
	return &next, nil
}

func (ledger *sendLedger) finishReplacement(next *sendLedger) {
	next.retainedMetric, next.queueMetric = ledger.retainedMetric, ledger.queueMetric
	next.retainedMetric.Decrease(next.base - ledger.base)
	next.queueMetric.Decrease(next.firstSent - ledger.firstSent)
}
