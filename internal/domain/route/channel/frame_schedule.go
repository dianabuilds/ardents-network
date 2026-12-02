package channel

import (
	"errors"
	"net"
	"os"
	"slices"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// frameTurn accounts queued output before it can contend for the physical
// writer. Data uses the principal budget; control uses the channel's separately
// reserved 16 KiB. A lane contributes at most one serialized payload frame.
type frameTurn struct {
	queuedMetric      measurement.Gauge
	lane              *Lane
	control, selected bool
	bounded           bool
	ready             chan struct{}
}

// frameExpiry records a deadline refusal before physical output starts. It
// cannot be constructed from a Carrier error or a failed started write.
type frameExpiry struct{ end time.Time }

func (e *frameExpiry) Error() string { return os.ErrDeadlineExceeded.Error() }
func (e *frameExpiry) Unwrap() error { return os.ErrDeadlineExceeded }

// PreOutputDeadline is a detached diagnostic of this original refusal. It
// grants no authority, physical-output witness or successful retirement.
func (e *frameExpiry) PreOutputDeadline() time.Time { return e.end }

// frameRetirement records refusal before physical output by this exact lane's
// scheduler. An equal Carrier error or a started write cannot mint it.
type frameRetirement struct {
	lane *Lane
	kind uint8
}

func (e *frameRetirement) Error() string { return net.ErrClosed.Error() }
func (e *frameRetirement) Unwrap() error { return net.ErrClosed }

// scheduleLocked serves new control first, then one round-robin data frame
// before another control. A credit waiter never enters this queue.
func (s *Session) scheduleLocked() {
	if s.stopped || len(s.output) == 0 || s.writing {
		return
	}
	control, data, wrap := -1, -1, -1
	for i, t := range s.output {
		if t.control {
			if control < 0 {
				control = i
			}
			continue
		}
		if wrap < 0 || t.lane.id < s.output[wrap].lane.id {
			wrap = i
		}
		if t.lane.id > s.lastData && (data < 0 || t.lane.id < s.output[data].lane.id) {
			data = i
		}
	}
	if data < 0 {
		data = wrap
	}
	chosen := data
	if control >= 0 && (!s.lastControl || data < 0) {
		chosen = control
	}
	if chosen < 0 {
		return
	}
	t := s.output[chosen]
	s.output = slices.Delete(s.output, chosen, chosen+1)
	t.selected = true
	t.queuedMetric.Add(-1)
	t.queuedMetric = measurement.Gauge{}
	s.lastControl = t.control
	if !t.control {
		s.lastData = t.lane.id
	}
	s.writing = true
	if t.ready != nil {
		close(t.ready)
	}
}

func (s *Session) turn(l *Lane, f ardp.Frame, terminal bool, bytes uint64) (func(), error) {
	defer measurement.Begin(runtimeevent.RouteOutputWait).End()

	t := &frameTurn{lane: l, control: f.Kind != ardp.KindBytes}
	s.mu.Lock()
	if s.stopped || s.finishingRole || l.peerClosed || (!terminal && l.closed) {
		s.mu.Unlock()
		return nil, &frameRetirement{lane: l, kind: f.Kind}
	}
	end := l.frameDeadline(f, terminal)
	if !time.Now().Before(end) {
		s.mu.Unlock()
		return nil, &frameExpiry{end: end}
	}
	if l.queueBound != nil && !(terminal && f.Kind == ardp.KindClose && l.queueTermination) {
		if !l.queueBound.reserve(bytes) {
			s.mu.Unlock()
			return nil, errors.New("route child output queue exhausted")
		}
		t.bounded = true
	}
	if t.control {
		if bytes > (16<<10)-s.controlQueued {
			if t.bounded {
				l.queueBound.release(bytes)
			}
			s.mu.Unlock()
			return nil, errors.New("route control queue exhausted")
		}
		s.controlQueued += bytes
	} else {
		if bytes > (4<<20)-s.queued-s.outbound || !s.queues.reserve(bytes) {
			if t.bounded {
				l.queueBound.release(bytes)
			}
			s.mu.Unlock()
			return nil, errors.New("route output queue exhausted")
		}
		s.outbound += bytes
	}
	l.queuedOutput += bytes
	frameMeasurement := measurement.Track(runtimeevent.RouteOutputFrames)
	frameMeasurement.Add(1)
	t.queuedMetric = measurement.Track(runtimeevent.RouteQueuedFrames)
	t.queuedMetric.Add(1)
	s.output = append(s.output, t)
	s.writes.Add(1)
	l.writes.Add(1)
	s.scheduleLocked()
	selected := t.selected
	if !selected {
		// A queued frame is notified by the next owner of the session lock.
		t.ready = make(chan struct{})
	}
	s.mu.Unlock()
	finish := func() {
		s.mu.Lock()
		l.queuedOutput -= bytes
		frameMeasurement.Add(-1)
		t.queuedMetric.Add(-1)
		t.queuedMetric = measurement.Gauge{}
		if t.bounded {
			l.queueBound.release(bytes)
		}
		if t.selected {
			s.writing = false
		} else {
			for i, queued := range s.output {
				if queued == t {
					s.output = slices.Delete(s.output, i, i+1)
					break
				}
			}
		}
		if t.control {
			s.controlQueued -= bytes
		} else {
			s.outbound -= bytes
			s.queues.release(bytes)
		}
		s.scheduleLocked()
		s.mu.Unlock()
		l.writes.Done()
		s.writes.Done()
	}
	if selected {
		return finish, nil
	}
	var waiter *laneWaiter
	var timer laneTimer
	defer func() {
		timer.stop()
		if waiter != nil {
			s.mu.Lock()
			l.forgetLocked(waiter)
			s.mu.Unlock()
		}
	}()
	for {
		s.mu.Lock()
		if t.selected {
			s.mu.Unlock()
			return finish, nil
		}
		end := l.frameDeadline(f, terminal)
		stopped := s.stopped || l.peerClosed || (!terminal && l.closed)
		if !stopped && waiter == nil {
			waiter = l.notifyLocked()
		}
		s.mu.Unlock()
		if stopped {
			finish()
			return nil, &frameRetirement{lane: l, kind: f.Kind}
		}
		if !time.Now().Before(end) {
			finish()
			return nil, &frameExpiry{end: end}
		}
		timer.reset(end)
		select {
		case <-t.ready:
		case <-waiter.ch:
		case <-s.ctx.Done():
		case <-timer.timer.C:
		}
	}
}
