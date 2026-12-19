//go:build connection_limits

package transfer

import (
	"bytes"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// LimitReport describes one authenticated direction. It has no v3 encoding.
type LimitReport struct {
	Generation, Retained, Limit uint64
}

// LimitedRecord represents one decoded record. Ordinary reports and
// terminal acknowledgements cannot be interchanged.
type LimitedRecord struct {
	Data     *wire.Data
	Report   *LimitReport
	Terminal *wire.Terminal
	Receipt  *wire.Acknowledgement
}

// LimitedFlow is serialized by the owning Connection. Only the last
// admitted report authorizes input. The next report is computed from
// the current ring, so updates during a physical write coalesce.
type LimitedFlow struct {
	state           *State
	published, peer LimitReport
	active          *LimitedWrite
	confirmation    *RecoveryEpisode
}

type LimitedProgress struct {
	Progress
	peer LimitReport
}

// AdvancedFrom includes a strictly larger authenticated limit on the
// same Attachment. An initial or replacement report only establishes
// the binding. A limit never changes the retained byte offset.
func (p LimitedProgress) AdvancedFrom(before LimitedProgress) bool {
	return p.Progress != before.Progress || p.peer.Generation == before.peer.Generation && p.peer.Limit > before.peer.Limit
}

func (f *LimitedFlow) Progress() LimitedProgress {
	return LimitedProgress{f.state.Progress(), f.peer}
}

func (f *LimitedFlow) CheckReplacement(p wire.Continuity) error {
	return f.state.CheckReplacement(p.AttachmentGeneration, p)
}

const LimitedStorage = 2 * logicalQueueLimit

func NewLimitedFlow(sendBound, receiveBound uint64, continuous bool) (*LimitedFlow, error) {
	newFlow := New
	if continuous {
		newFlow = NewContinuous
	}
	s, err := newFlow(1, sendBound, receiveBound)
	if err != nil {
		return nil, err
	}
	s.receive.data = make([]byte, logicalQueueLimit)
	s.terminal.independentReceipt = true
	return &LimitedFlow{state: s}, nil
}

func (f *LimitedFlow) Offsets() ReplayOffsets     { return f.state.ReplayOffsets() }
func (f *LimitedFlow) Generation() uint64         { return f.state.Generation() }
func (f *LimitedFlow) Write(payload []byte) error { return f.state.Write(payload) }
func (f *LimitedFlow) CloseInput() error          { return f.state.CloseInput() }
func (f *LimitedFlow) CanGrowSend(n int) bool     { return f.state.CanExpandSendReplay(n) }
func (f *LimitedFlow) GrowSend(n int) bool        { return f.state.ExpandSendReplay(n) }
func (f *LimitedFlow) ReceiveFull() bool {
	r := f.state.receive
	return !r.terminal && r.next-r.readAt == logicalQueueLimit && len(r.data) == logicalQueueLimit && r.limit > logicalQueueLimit
}

func (f *LimitedFlow) CanGrowReceive() bool {
	r := f.state.receive
	return !r.terminal && len(r.data) == logicalQueueLimit && r.limit-r.readAt > logicalQueueLimit
}

// GrowReceive consumes a full expansion reservation. Copy valid history
// too, preserving its absolute offsets across a wrapped base ring.
func (f *LimitedFlow) GrowReceive() bool {
	r := f.state.receive
	if !f.CanGrowReceive() {
		return false
	}
	next := make([]byte, expandedReplayBytes)
	a, b := windowSpans(r.data, r.base, int(r.next-r.base))
	putWindow(next, r.base, a)
	putWindow(next, r.base+uint64(len(a)), b)
	clear(r.data)
	r.data = next
	return true
}

func (f *LimitedFlow) Read(dst []byte) (int, error) {
	r := f.state.receive
	n, err := r.readSize(min(len(dst), r.dataLimit))
	if n != 0 {
		a, b := windowSpans(r.data, r.readAt, n)
		copy(dst, a)
		copy(dst[len(a):], b)
		r.readAt += uint64(n)
		r.queueMetric.Decrease(uint64(n))
	}
	return n, err
}

func (f *LimitedFlow) nextReport() LimitReport {
	r := f.state.receive
	end := r.readAt + min(r.limit-r.readAt, uint64(len(r.data)))
	if r.terminal {
		end = f.published.Limit
	}
	return LimitReport{r.generation, r.next, end}
}

// No read-ahead range. Check the entire record, including any duplicate
// prefix, before committing its fresh suffix. Only history can be evicted.
func (f *LimitedFlow) acceptData(d *wire.Data) error {
	r := f.state.receive
	if d.AttachmentGeneration != r.generation || len(d.Payload) == 0 || len(d.Payload) > r.dataLimit ||
		d.Offset < r.base || d.Offset > r.next || d.Offset > f.published.Limit ||
		uint64(len(d.Payload)) > f.published.Limit-d.Offset {
		return ErrIntegrity
	}
	overlap := int(min(r.next-d.Offset, uint64(len(d.Payload))))
	a, b := windowSpans(r.data, d.Offset, overlap)
	if !bytes.Equal(a, d.Payload[:len(a)]) || !bytes.Equal(b, d.Payload[len(a):overlap]) {
		return ErrIntegrity
	}
	fresh := d.Payload[overlap:]
	if len(fresh) == 0 {
		return nil
	}
	if r.terminal || uint64(len(fresh)) > uint64(len(r.data))-(r.next-r.readAt) {
		return ErrIntegrity
	}
	putWindow(r.data, r.next, fresh)
	r.next += uint64(len(fresh))
	if r.next > uint64(len(r.data)) {
		r.base = max(r.base, r.next-uint64(len(r.data)))
	}
	r.queueMetric.Increase(uint64(len(fresh)))
	return nil
}

func validReport(v LimitReport, generation, exposed, bound uint64) bool {
	return v.Generation == generation && v.Retained <= exposed && v.Retained <= v.Limit &&
		v.Limit <= bound && v.Limit-v.Retained <= expandedReplayBytes
}

func (f *LimitedFlow) acceptReport(v LimitReport) error {
	s := f.state.send
	if !validReport(v, s.generation, s.exposedEnd, s.limit) {
		return ErrIntegrity
	}
	if f.confirmation != nil && (v.Retained != s.base || v.Limit < f.peer.Limit) {
		return ErrIntegrity
	}
	if f.peer.Generation != 0 {
		if v.Retained <= f.peer.Retained && v.Limit <= f.peer.Limit {
			return nil
		}
		if v.Retained < f.peer.Retained || v.Limit < f.peer.Limit {
			return ErrIntegrity
		}
	}
	if err := s.acknowledge(v.Generation, v.Retained); err != nil {
		return err
	}
	f.peer = v
	if f.confirmation != nil {
		f.confirmation.confirmGeneration()
		f.confirmation = nil
	}
	return nil
}

func (f *LimitedFlow) Accept(rec LimitedRecord) error {
	switch {
	case rec.Report != nil && rec.Data == nil && rec.Terminal == nil && rec.Receipt == nil:
		if f.Generation() != 1 && f.published.Generation != f.Generation() {
			return ErrIntegrity
		}
		return f.acceptReport(*rec.Report)
	case rec.Report != nil || f.confirmation != nil || f.peer.Generation != f.Generation() || f.published.Generation != f.Generation():
		return ErrIntegrity
	case rec.Data != nil && rec.Terminal == nil && rec.Receipt == nil:
		return f.acceptData(rec.Data)
	case rec.Data == nil && rec.Terminal != nil && rec.Receipt == nil:
		return f.state.AcceptRecord(wire.Record{Terminal: rec.Terminal})
	case rec.Data == nil && rec.Terminal == nil && rec.Receipt != nil && rec.Receipt.Terminal:
		return f.state.AcceptRecord(wire.Record{Acknowledgement: rec.Receipt})
	default:
		return ErrIntegrity
	}
}

// Install follows authentication and joining the old actors. The Reader
// reports first. A Publisher validates that report before committing.
// The previous peer grant cannot authorize replay on the new Attachment.
func (f *LimitedFlow) Install(episode *RecoveryEpisode, ticket *RecoveryTicket, peer wire.Continuity, reader *LimitReport) error {
	s := f.state
	if f.active != nil || episode == nil || !episode.Owns(ticket) || episode.generation != s.Generation() ||
		peer.AttachmentGeneration != ticket.Generation() {
		return ErrIntegrity
	}
	switch peer.Role {
	case wire.RoleInitiator:
		if reader == nil || reader.Limit < f.peer.Limit || reader.Retained != peer.ReceiveNext || !validReport(*reader, ticket.Generation(), peer.ReceiveNext, s.send.limit) {
			return ErrIntegrity
		}
	case wire.RolePublisher:
		if reader != nil {
			return ErrIntegrity
		}
	default:
		return ErrIntegrity
	}
	next, err := s.PrepareReplacement(ticket.Generation(), peer)
	if err != nil {
		return err
	}
	if err = episode.Commit(ticket, time.Now()); err != nil {
		next.Discard()
		return err
	}
	next.Commit()
	f.peer.Generation = 0
	f.confirmation = episode
	if reader != nil {
		f.peer = *reader
		episode.confirmGeneration()
		f.confirmation = nil
	}
	return nil
}

// Retire runs once after all physical owners have joined.
func (f *LimitedFlow) Retire() {
	clear(f.state.receive.data)
	clear(f.state.send.data)
	f.state.Retire()
}
