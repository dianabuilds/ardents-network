package channel

import (
	"errors"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
)

// Budget belongs to one physical Route principal, not one connection.
// Control reservations and retained payload share its finite aggregate cap.
type Budget struct {
	mu                                          sync.Mutex
	bytesMetric, childrenMetric, channelsMetric measurement.Gauge
	used, maximum                               uint64
	channels, children                          uint32
	idleJoinOwner                               *Session
	idleJoinOutput                              []byte
}

// NewBudget creates the finite memory owner shared by one physical principal.
func NewBudget(maximum uint64) *Budget {
	return &Budget{maximum: maximum, bytesMetric: measurement.Track(runtimeevent.RouteReservedBytes), childrenMetric: measurement.Track(runtimeevent.RouteChildren), channelsMetric: measurement.Track(runtimeevent.RouteChannels)}
}

// HoldChild reserves one child and its fixed memory together. The release
// belongs to this exact claim and is idempotent; callers retain it until join.
func (q *Budget) HoldChild(memory uint64) (func(), error) {
	if q == nil {
		return nil, errors.New("route child capacity unavailable")
	}
	q.mu.Lock()
	if q.children >= 1024 || !q.fitsLocked(memory, 0) {
		q.mu.Unlock()
		return nil, errors.New("route child capacity unavailable")
	}
	q.children++
	q.childrenMetric.Add(1)
	q.used += memory
	q.bytesMetric.Increase(memory)
	q.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			q.mu.Lock()
			q.children--
			q.childrenMetric.Add(-1)
			q.used -= memory
			q.bytesMetric.Decrease(memory)
			q.mu.Unlock()
		})
	}, nil
}

func (q *Budget) reserve(n uint64) bool {
	return q.reserveLeaving(n, 0)
}

func (q *Budget) reserveLeaving(n, remaining uint64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.fitsLocked(n, remaining) {
		return false
	}
	q.used += n
	q.bytesMetric.Increase(n)
	return true
}
func (q *Budget) release(n uint64) {
	q.mu.Lock()
	q.releaseLocked(n)
	q.mu.Unlock()
}

func (q *Budget) releaseLocked(n uint64) {
	q.used -= n
	q.bytesMetric.Decrease(n)
}

// Idle JOIN memory counts against the physical cap, but cannot deny a claim
// or reduce the headroom available to any caller under the original budget.
func (q *Budget) fitsLocked(n, remaining uint64) bool {
	available := q.maximum - q.used
	if n <= available && remaining <= available-n {
		return true
	}
	available += uint64(len(q.idleJoinOutput))
	if n > available || remaining > available-n {
		return false
	}
	q.dropIdleJoinOutputLocked()
	return true
}

func (q *Budget) dropIdleJoinOutputLocked() {
	q.releaseLocked(uint64(len(q.idleJoinOutput)))
	q.idleJoinOwner, q.idleJoinOutput = nil, nil
}

// takeJoinOutput moves the exact owner's matching buffer under an already
// charged frame turn. Only the selected writer can access it from here on.
func (q *Budget) takeJoinOutput(owner *Session, size int) []byte {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.idleJoinOwner != owner || len(q.idleJoinOutput) != size {
		return nil
	}
	output := q.idleJoinOutput
	q.dropIdleJoinOutputLocked()
	return output
}

// finishJoinOutput consumes the frame charge. The cleared envelope may keep that
// exact charge as the budget's one evictable idle block. A larger envelope
// from the same writer can replace its smaller idle block after a write.
func (q *Budget) finishJoinOutput(owner *Session, size uint64, output []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.idleJoinOwner == owner && len(output) > len(q.idleJoinOutput) {
		q.dropIdleJoinOutputLocked()
	}
	if q.idleJoinOutput == nil {
		q.idleJoinOwner, q.idleJoinOutput = owner, output
		return
	}
	q.releaseLocked(size)
}

func (q *Budget) dropJoinOutput(owner *Session) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.idleJoinOwner == owner {
		q.dropIdleJoinOutputLocked()
	}
}

func (q *Budget) HoldControl() (func(), error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.channels >= 1024 || !q.fitsLocked(16<<10, 0) {
		return nil, errors.New("route control capacity unavailable")
	}
	q.channels++
	q.channelsMetric.Add(1)
	q.used += 16 << 10
	q.bytesMetric.Add(16 << 10)
	var once sync.Once
	return func() {
		once.Do(func() {
			q.mu.Lock()
			q.channels--
			q.channelsMetric.Add(-1)
			q.used -= 16 << 10
			q.bytesMetric.Add(-(16 << 10))
			q.mu.Unlock()
		})
	}, nil
}
func (q *Budget) child() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.children >= 1024 {
		return false
	}
	q.children++
	q.childrenMetric.Add(1)
	return true
}
func (q *Budget) releaseChild() {
	q.mu.Lock()
	q.children--
	q.childrenMetric.Add(-1)
	q.mu.Unlock()
}
