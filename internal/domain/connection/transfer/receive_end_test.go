package transfer

import (
	"math"
	"testing"
)

// Accounting at the Stream lock, after authenticated record validation.
// This model has no transport, payment or buffer allocator. A growth claim
// represents the whole additional ring after the copy has completed.
type receiveEnd struct {
	bound, delivered, retained, capacity uint64
}

func (r receiveEnd) limit() uint64 {
	return r.delivered + min(r.capacity, r.bound-r.delivered)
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
	if n == 0 || n > r.limit()-r.retained {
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

func TestReceiveEndSeparateFromReplay(t *testing.T) {
	r := receiveEnd{bound: math.MaxUint64, capacity: logicalQueueLimit}
	s := sendEnd{generation: 1, bound: r.bound}
	if s.expose(1) != 0 || !s.report(1, 0, r.limit()) || s.expose(262144) != 262144 || !r.retain(262144) || r.retain(1) {
		t.Fatal("initial limit")
	}
	if !s.report(1, r.retained, r.limit()) || s.expose(1) != 0 || s.replayBase != 262144 {
		t.Fatal("ACK created space")
	}
	if !r.consume(8191) || !s.report(1, r.retained, r.limit()) || s.replayBase != 262144 || s.expose(48<<10) != 8191 {
		t.Fatal("independent limit")
	}
	if !r.retain(8191) || !s.report(1, r.retained, r.limit()) || s.replayBase != 270335 || s.expose(1) != 0 {
		t.Fatal("split record")
	}
	var pool receivePartition
	if pool.grow(&r, 4<<20-1) || r.limit() != 270335 || !pool.grow(&r, 4<<20) || pool.grow(&r, 4<<20) || r.limit() != 4202495 {
		t.Fatal("unbacked growth")
	}
	if !s.report(1, r.retained, r.limit()) || s.replayBase != 270335 || s.expose(48<<10) != 48<<10 {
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
	r := receiveEnd{bound: math.MaxUint64, delivered: math.MaxUint64 - 10, retained: math.MaxUint64 - 10, capacity: logicalQueueLimit}
	if r.limit() != math.MaxUint64 || r.retain(11) || !r.retain(10) || r.consume(11) || !r.consume(10) || r.limit() != math.MaxUint64 {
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
	if fifth.limit() != 262144 || !fifth.retain(262144) || !fifth.consume(1) || fifth.limit() != 262145 {
		t.Fatal("base stalled")
	}
	if !pool.retire(&streams[0]) || pool.retire(&streams[0]) || !pool.grow(fifth, 4<<20) || fifth.limit() != 4194305 {
		t.Fatal("reuse")
	}
}
