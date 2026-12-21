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

// The caller holds mu for admission. The returned release takes mu itself.
func (s *Session) reserveOutputLocked(l *Lane, f ardp.Frame, terminal bool) (*frameTurn, func(), error) {
	t := &frameTurn{lane: l, control: f.Kind != ardp.KindBytes}
	bytes := uint64(ardp.HeaderSize + len(f.Body))
	if err := s.checkOutputLocked(l, f, terminal); err != nil {
		return nil, nil, err
	}
	if l.queueBound != nil && !(terminal && f.Kind == ardp.KindClose && l.queueTermination) {
		if !l.queueBound.reserve(bytes) {
			return nil, nil, errors.New("route child output queue exhausted")
		}
		t.bounded = true
	}
	// The exclusive nested writer uses the enclosing frame space
	// already reserved with its JOIN. Keep the local scheduling bound.
	prepaid := !t.control && l != nil && l.siblingOutput == 0 && (s.joins.nestedLane(l) || s.joins.setupLane(l))
	if t.control {
		if bytes > (16<<10)-s.controlQueued {
			if t.bounded {
				l.queueBound.release(bytes)
			}
			return nil, nil, errors.New("route control queue exhausted")
		}
		s.controlQueued += bytes
	} else {
		if bytes > (4<<20)-s.queued-s.outbound || !prepaid && !s.queues.reserve(bytes) {
			if t.bounded {
				l.queueBound.release(bytes)
			}
			return nil, nil, errors.New("route output queue exhausted")
		}
		s.outbound += bytes
	}
	l.queuedOutput += bytes
	frameMeasurement := measurement.Track(runtimeevent.RouteOutputFrames)
	frameMeasurement.Add(1)
	t.queuedMetric = measurement.Track(runtimeevent.RouteQueuedFrames)
	t.queuedMetric.Add(1)
	s.writes.Add(1)
	l.writes.Add(1)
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
			s.completedOutput++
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
			if t.selected && s.completedJoinOutput != nil {
				s.queues.finishJoinOutput(s, bytes, s.completedJoinOutput)
				s.completedJoinOutput = nil
			} else if !prepaid {
				s.queues.release(bytes)
			}
		}
		s.scheduleLocked()
		s.mu.Unlock()
		l.writes.Done()
		s.writes.Done()
	}
	return t, finish, nil
}

func (s *Session) checkOutputLocked(l *Lane, f ardp.Frame, terminal bool) error {
	if s.stopped || s.finishingRole || s.ctx.Err() != nil || l.peerClosed ||
		(!terminal && l.closed) ||
		(l.creditSealed && (f.Kind == ardp.KindCredit || f.Kind == ardp.KindForwardingCredit)) {
		return &frameRetirement{lane: l, kind: f.Kind}
	}
	if end := l.frameDeadline(f, terminal); !time.Now().Before(end) {
		return &frameExpiry{end: end}
	}
	return nil
}

func (s *Session) admitOutput(t *frameTurn, f ardp.Frame, terminal bool) error {
	if s.check == nil {
		return s.awaitOutput(t, f, terminal)
	}
	s.mu.Lock()
	before := s.completedOutput
	err := s.checkOutputLocked(t.lane, f, terminal)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	// While the first observation is in progress this frame cannot claim the
	// shared turn. Once prepared, it stays eligible under the normal scheduler.
	if err := s.observeOutput(); err != nil {
		return err
	}
	if err := s.awaitOutput(t, f, terminal); err != nil {
		return err
	}
	s.mu.Lock()
	intervened := s.completedOutput != before
	err = s.checkOutputLocked(t.lane, f, terminal)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	// An intervening writer requires a fresh observation at the selected
	// admission. Keep this frame next while it reobserves. No bytes, credit
	// or allowance have been admitted at this point.
	if intervened {
		return s.observeOutput()
	}
	return nil
}

func (s *Session) observeOutput() error {
	err := s.check()
	if err != nil {
		s.Retire(err)
	}
	return err
}

func (s *Session) awaitOutput(t *frameTurn, f ardp.Frame, terminal bool) error {
	defer measurement.Begin(runtimeevent.RouteOutputWait).End()
	l := t.lane
	s.mu.Lock()
	if err := s.checkOutputLocked(l, f, terminal); err != nil {
		s.mu.Unlock()
		return err
	}
	s.output = append(s.output, t)
	s.scheduleLocked()
	if t.selected {
		s.mu.Unlock()
		return nil
	}
	t.ready = make(chan struct{})
	var waiter *laneWaiter
	var timer laneTimer
	defer func() {
		timer.stop()
		s.mu.Lock()
		l.forgetLocked(waiter)
		s.mu.Unlock()
	}()
	for {
		if t.selected {
			s.mu.Unlock()
			return nil
		}
		if err := s.checkOutputLocked(l, f, terminal); err != nil {
			s.mu.Unlock()
			return err
		}
		end := l.frameDeadline(f, terminal)
		if waiter == nil {
			waiter = l.notifyLocked()
		}
		s.mu.Unlock()
		timer.reset(end)
		select {
		case <-t.ready:
		case <-waiter.ch:
		case <-s.ctx.Done():
		case <-timer.timer.C:
		}
		s.mu.Lock()
	}
}

// Keep the same bounded queue reservation and join ownership while another
// lane uses the writer. Caller holds mu. Return unlocked in all cases.
func (s *Session) yieldBootstrapLocked(t *frameTurn, f ardp.Frame, until time.Time) error {
	l := t.lane
	t.selected, t.ready = false, nil
	t.queuedMetric = measurement.Track(runtimeevent.RouteQueuedFrames)
	t.queuedMetric.Add(1)
	s.writing = false
	s.scheduleLocked()
	waiter := l.notifyLocked()
	var timer laneTimer
	defer func() { timer.stop(); l.forgetLocked(waiter); s.mu.Unlock() }()
	for {
		if err := s.checkOutputLocked(l, f, false); err != nil {
			return err
		}
		if !time.Now().Before(until) {
			return nil
		}
		timer.reset(MinDeadline(until, l.frameDeadline(f, false)))
		s.mu.Unlock()
		select {
		case <-waiter.ch:
		case <-s.ctx.Done():
		case <-timer.timer.C:
		}
		s.mu.Lock()
	}
}
