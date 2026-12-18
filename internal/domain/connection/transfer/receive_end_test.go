package transfer

import (
	"math"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// Accounting at the Stream lock, after authenticated record validation.
// This model has no transport, payment or buffer allocator. A growth claim
// represents the whole additional ring after the copy has completed.
type receiveEnd struct {
	bound, delivered, retained, capacity uint64
	reported, published                  uint64
	writing                              bool
}

func (r receiveEnd) backedEnd() uint64 {
	return r.delivered + min(r.capacity, r.bound-r.delivered)
}

// The freshest (R,L) is implicit in the stream state. Snapshot it at
// physical writer admission, even if local completion comes after DATA.
// A failed or ambiguous completion cannot retract either position.
func (r *receiveEnd) admitReport() bool {
	next := r.backedEnd()
	if r.writing || (r.reported == r.retained && r.published == next) {
		return false
	}
	r.reported, r.published, r.writing = r.retained, next, true
	return true
}

func (r *receiveEnd) finishReport() {
	r.writing = false
}

// The receive expansion partition is independent of replay storage.
// Claims stay with their original stream until joined retirement.
type receivePartition struct{ claims [4]*receiveEnd }

func (pool *receivePartition) grow(r *receiveEnd, reserved uint64) bool {
	if r.capacity != logicalQueueLimit || reserved != expandedReplayBytes {
		return false
	}
	for i, owner := range pool.claims {
		if owner == nil {
			pool.claims[i] = r
			r.capacity = reserved
			return true
		}
	}
	return false
}

func (pool *receivePartition) retire(r *receiveEnd) bool {
	for i, owner := range pool.claims {
		if owner == r {
			pool.claims[i] = nil
			return true
		}
	}
	return false
}

func (r *receiveEnd) retain(n uint64) bool {
	if n == 0 || n > wire.MaximumContinuousDataBytes || r.retained > r.published || n > r.published-r.retained {
		return false
	}
	r.retained += n
	return true
}

func (r *receiveEnd) consume(n uint64) bool {
	if n == 0 || n > r.retained-r.delivered {
		return false
	}
	r.delivered += n
	return true
}

type sendEnd struct {
	generation, bound, replayBase, exposed, limit uint64
}

func (s *sendEnd) report(generation, retained, limit uint64) bool {
	if generation != s.generation || retained > s.exposed || retained > limit || limit > s.bound || limit-retained > expandedReplayBytes {
		return false
	}
	if retained <= s.replayBase && limit <= s.limit {
		return true
	}
	if retained < s.replayBase || limit < s.limit {
		return false
	}
	s.replayBase, s.limit = retained, limit
	return true
}

// The caller supplies the already queued, record-capped suffix.
func (s *sendEnd) expose(queued uint64) uint64 {
	n := min(queued, s.limit-s.exposed)
	s.exposed += n
	return n
}

func publishEnd(t *testing.T, r *receiveEnd, s *sendEnd) {
	t.Helper()
	if !r.admitReport() || !s.report(1, r.reported, r.published) {
		t.Fatal("report")
	}
	r.finishReport()
}

func TestReceiveEndSeparateFromReplay(t *testing.T) {
	r := receiveEnd{bound: math.MaxUint64, capacity: logicalQueueLimit}
	s := sendEnd{generation: 1, bound: r.bound}
	if s.expose(1) != 0 || r.retain(1) {
		t.Fatal("implicit initial limit")
	}
	publishEnd(t, &r, &s)
	for left := uint64(262144); left > 0; {
		n := min(left, wire.MaximumContinuousDataBytes)
		if s.expose(n) != n || !r.retain(n) {
			t.Fatal("initial limit")
		}
		left -= n
	}
	if r.retain(1) {
		t.Fatal("full")
	}
	publishEnd(t, &r, &s)
	if s.expose(1) != 0 || s.replayBase != 262144 {
		t.Fatal("ACK created space")
	}
	if !r.consume(8191) {
		t.Fatal("consume")
	}
	publishEnd(t, &r, &s)
	if s.replayBase != 262144 || s.expose(48<<10) != 8191 {
		t.Fatal("independent limit")
	}
	if !r.retain(8191) {
		t.Fatal("split record")
	}
	publishEnd(t, &r, &s)
	if s.replayBase != 270335 || s.expose(1) != 0 {
		t.Fatal("split ACK")
	}
	var pool receivePartition
	if pool.grow(&r, 4<<20-1) || r.backedEnd() != 270335 || !pool.grow(&r, 4<<20) || pool.grow(&r, 4<<20) || r.backedEnd() != 4202495 {
		t.Fatal("unbacked growth")
	}
	if r.retain(1) {
		t.Fatal("unpublished expansion")
	}
	publishEnd(t, &r, &s)
	if s.replayBase != 270335 || s.expose(48<<10) != 48<<10 {
		t.Fatal("growth changed replay")
	}
}

func TestReceiveEndAtomicReports(t *testing.T) {
	s := sendEnd{generation: 3, bound: math.MaxUint64, exposed: 80, replayBase: 40, limit: 100}
	old := s
	for _, v := range [][3]uint64{{2, 40, 101}, {3, 81, 110}, {3, 41, 99}, {3, 39, 101}, {3, 42, 41}, {3, 40, 40 + (4 << 20) + 1}} {
		if s.report(v[0], v[1], v[2]) || s != old {
			t.Fatal("invalid pair committed", v)
		}
	}
	if !s.report(3, 40, 100) || !s.report(3, 30, 90) || s != old {
		t.Fatal("dominated")
	}
	r := receiveEnd{bound: math.MaxUint64, delivered: math.MaxUint64 - 10, retained: math.MaxUint64 - 10, capacity: logicalQueueLimit, published: math.MaxUint64}
	if r.backedEnd() != math.MaxUint64 || r.retain(11) || !r.retain(10) || r.consume(11) || !r.consume(10) || r.backedEnd() != math.MaxUint64 {
		t.Fatal("wrap")
	}
}

func TestReceiveEndExpansionPartition(t *testing.T) {
	var streams [5]receiveEnd
	var pool receivePartition
	for i := range streams {
		r := &streams[i]
		r.bound, r.capacity = 8<<20, logicalQueueLimit
		if pool.grow(r, 4<<20) != (i < 4) {
			t.Fatal(i)
		}
	}
	fifth := &streams[4]
	if !fifth.admitReport() || fifth.published != 262144 {
		t.Fatal("base")
	}
	fifth.finishReport()
	for range 8 {
		if !fifth.retain(32768) {
			t.Fatal("base record")
		}
	}
	if !fifth.consume(1) || fifth.backedEnd() != 262145 {
		t.Fatal("base stalled")
	}
	if !pool.retire(&streams[0]) || pool.retire(&streams[0]) || !pool.grow(fifth, 4<<20) || fifth.backedEnd() != 4194305 {
		t.Fatal("reuse")
	}
}

func TestReceiveEndPublicationFence(t *testing.T) {
	r := receiveEnd{bound: 1 << 20, capacity: logicalQueueLimit}
	if !r.admitReport() || r.published != 262144 {
		t.Fatal("initial L")
	}
	r.finishReport()
	for range 5 {
		if !r.retain(49152) {
			t.Fatal("record")
		}
	}
	if !r.consume(10000) || !r.retain(16384) || r.retained != 262144 {
		t.Fatal("through L")
	}
	before := r
	if r.retain(1) || r != before {
		t.Fatalf("unpublished L+1 accepted: %+v", r)
	}

	if !r.admitReport() || r.published != 272144 || r.reported != 262144 || !r.retain(1) || r.retained != 262145 || r.admitReport() {
		t.Fatal("admission did not expose new L")
	}
	r.finishReport()
	if !r.admitReport() || r.reported != 262145 || r.published != 272144 {
		t.Fatal("missed progress during I/O")
	}
	r.finishReport()
	if r.admitReport() {
		t.Fatal("duplicate report")
	}
}
