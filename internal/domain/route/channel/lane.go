package channel

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// Lane fields belong to the session lock; outbound serialization has a separate
// lock so credit waiters never hold the physical writer or a sibling lane.
type Lane struct {
	relay        relayInput
	editionLimit int // isolated S forwarding relay body bound
	paidOperationState
	sendCreditMetric, receiveCreditMetric measurement.Gauge
	s                                     *Session
	id                                    uint32
	end, readEnd, writeEnd, cleanupEnd    time.Time
	openEnd                               time.Time
	input                                 laneInput
	sendWindow, receiveWindow             uint32
	credit, receive                       uint32
	forwardingChild                       bool
	// Consumed bytes remain unavailable to the peer until their CREDIT starts
	// physical output. The lane's credit writer owns at most one grant outside
	// the pending counter, including while a physical return is in progress.
	pendingCredit, queuedCredit       uint32
	creditDone                        chan struct{}
	creditKick, creditDeferred        bool
	creditSealed                      bool
	creditErr                         error
	forwardingCreditDue               bool
	eof, closed, peerClosed           bool
	cause                             error
	waiters                           []*laneWaiter
	writeMu                           sync.Mutex
	writes                            sync.WaitGroup
	closeOnce                         sync.Once
	closeErr                          error
	hardEnd                           time.Time
	handshake                         bool
	handshakeBytes, uncredited        uint32
	handshakeOutput                   uint32
	openEmitted                       bool
	outputEOF                         bool
	finished                          bool
	reservedControl                   bool
	afterFinish                       func()
	queueBound                        *Budget
	queuedOutput                      uint64
	queueTermination                  bool
	trafficLimit, trafficUsed         uint64
	carrierSetup                      uint64
	roleAccounted                     bool
	chargeOutput                      func(uint64, bool) (time.Time, error)
	localClosed, peerRefused          bool
	physicalAttempts, payloadAttempts uint64
	physicalWriteFailed               bool
	physicalErr                       error
	cleanupJoined                     bool
	controlOutput                     uint32 // original selected nested control writers; guarded by s.mu
	siblingOutput                     uint32 // enclosing Entry records of an ordinary sibling terminal; guarded by s.mu
	joinRequestOutput                 bool   // one unpublished holder JOIN request; guarded by s.mu
	wholeWrites                       bool   // isolated JOIN role records stay one frame; guarded by s.mu
	deadlines                         sync.WaitGroup
	refill                            *parentExchange
	joinFunding                       <-chan struct{}  // original attempt identity, guarded by s.mu
	paidOutput                        *paidFrameBudget // selected upper writer's exact nested output
	ctx                               context.Context
	caller                            context.Context
	cancel                            context.CancelCauseFunc
}

// laneWaiter is one reusable notification endpoint for a wait operation. The
// owner registers it under the session lock before releasing the lock to wait,
// so every later signal notifies it; the buffered token coalesces signals while
// the owner rechecks its predicate. It is never closed and is forgotten when the
// operation returns. This replaces a fresh broadcast channel per signal (RD-4).
type laneWaiter struct{ ch chan struct{} }

func (l *Lane) notifyLocked() *laneWaiter {
	w := &laneWaiter{ch: make(chan struct{}, 1)}
	l.waiters = append(l.waiters, w)
	return w
}

func (l *Lane) forgetLocked(w *laneWaiter) {
	for i, cur := range l.waiters {
		if cur == w {
			last := len(l.waiters) - 1
			l.waiters[i] = l.waiters[last]
			l.waiters[last] = nil
			l.waiters = l.waiters[:last]
			return
		}
	}
}

// signalLocked wakes every registered waiter without allocating. The state
// change remains owned by the session lock; each waiter rechecks its predicate
// after waking, so coalesced or spurious tokens cannot invent progress.
func (l *Lane) signalLocked() {
	for _, w := range l.waiters {
		select {
		case w.ch <- struct{}{}:
		default:
		}
	}
}

// Seal synchronously denies new effects without performing I/O. The work
// owner subsequently closes and joins this same stream before returning it.
func (l *Lane) Seal() {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	l.localClosed = true
	l.stopLocked(nil)
}

func (l *Lane) stopLocked(cause error) {
	if !l.closed {
		l.closed = true
		// A borrowed control lane (AcceptParent) carries the caller context
		// without owning a cancel; sealing it must refuse, not panic.
		if l.cancel != nil {
			l.cancel(cause)
		}
		l.cause = cause
		l.signalLocked()
	}
}

// laneTimer reuses one timer across a wait operation's iterations instead of
// allocating a timer per wait (RD-4). Go 1.23+ timer channels are unbuffered, so
// Reset never delivers a stale fire left by a prior iteration's selected wake.
type laneTimer struct{ timer *time.Timer }

func (t *laneTimer) reset(end time.Time) {
	d := time.Until(end)
	if t.timer == nil {
		t.timer = time.NewTimer(d)
	} else {
		t.timer.Reset(d)
	}
}

func (t *laneTimer) stop() {
	if t.timer != nil {
		t.timer.Stop()
	}
}

func waitLane(changed <-chan struct{}, end time.Time, timer *laneTimer) error {
	return waitLaneOrFunding(changed, nil, end, timer)
}

func waitLaneOrFunding(changed, funded <-chan struct{}, end time.Time, timer *laneTimer) error {
	return waitLaneProgress(changed, funded, nil, end, timer)
}

func waitLaneProgress(changed, funded, paid <-chan struct{}, end time.Time, timer *laneTimer) error {
	if !time.Now().Before(end) {
		return os.ErrDeadlineExceeded
	}
	timer.reset(end)
	select {
	case <-changed:
		return nil
	case <-funded:
		return nil
	case <-paid:
		return nil
	case <-timer.timer.C:
		return os.ErrDeadlineExceeded
	}
}

func (l *Lane) Read(p []byte) (int, error) {
	return l.read(p, nil, nil, false)
}

// ReadFunding reports one traffic attempt owned and joined by the original JOIN.
// Err is available after Done closes.
type ReadFunding interface {
	Done() <-chan struct{}
	Err() error
}

// ReadFunded drains accepted JOIN input independently of refill work. CREDIT
// stays pending if it needs a refill. An empty read starts or joins funding
// and waits for either accepted input or funding completion.
func (l *Lane) ReadFunded(p []byte, trafficReady func() bool, fund func() (ReadFunding, error)) (int, error) {
	return l.read(p, trafficReady, fund, false)
}

func (l *Lane) read(p []byte, trafficReady func() bool, fund func() (ReadFunding, error), whole bool) (int, error) {
	if l.relay.enabled() != whole {
		return 0, errors.New("route relay input mode differs")
	}
	if len(p) == 0 {
		return 0, nil
	}
	var waiter *laneWaiter
	var timer laneTimer
	var funding ReadFunding
	var checkedFunding bool
	defer func() {
		timer.stop()
		if waiter != nil {
			l.s.mu.Lock()
			l.forgetLocked(waiter)
			l.s.mu.Unlock()
		}
	}()
	for {
		l.s.mu.Lock()
		if !time.Now().Before(l.readEnd) {
			if l.readEnd.Equal(l.end) {
				l.stopLocked(os.ErrDeadlineExceeded)
			}
			l.s.mu.Unlock()
			return 0, os.ErrDeadlineExceeded
		}
		// A paid successor can open while its predecessor still holds the
		// single funded window. A reader can claim it after that predecessor
		// joins. The existing frame writer gates the actual credit effect.
		if l.s.borrowForwardingWindowLocked(l) {
			l.forwardingCreditDue = true
			l.kickReadCreditLocked(trafficReady, fund)
		}
		if l.input.size() > 0 {
			width := l.relay.take(l.input.size(), min(len(p), int(Window)))
			if width == 0 {
				l.s.mu.Unlock()
				return 0, errors.New("route relay boundary unavailable")
			}
			n := l.input.read(p[:width])
			l.releaseQueuedLocked(uint64(n))
			l.s.detachFinishedLaneLocked(l)
			// Retained payload is released only by consumption or joined owner
			// cleanup. CLOSE and outbound CREDIT never refund its reservation.
			l.receive += uint32(n)
			l.receiveCreditMetric.Increase(uint64(n))
			uncredited := min(uint32(n), l.uncredited)
			l.uncredited -= uncredited
			if !l.closed && !l.handshake {
				l.pendingCredit += uint32(n) - uncredited
			}
			l.kickReadCreditLocked(trafficReady, fund)
			l.s.mu.Unlock()
			return n, nil
		}
		if l.closed {
			cause := l.cause
			if cause == nil {
				cause = l.creditErr
			}
			// A raw transport EOF can follow a complete header without
			// even the first byte of its body. Only a lane terminal is clean.
			if whole && cause == io.EOF {
				cause = io.ErrUnexpectedEOF
			}
			l.s.mu.Unlock()
			if cause == nil {
				cause = io.EOF
			}
			return 0, cause
		}
		if l.eof {
			l.s.mu.Unlock()
			return 0, io.EOF
		}
		if fund != nil && funding == nil && (!checkedFunding || l.creditDeferred) {
			l.creditDeferred = false
			l.s.mu.Unlock()
			var err error
			funding, err = fund()
			if err != nil {
				return 0, err
			}
			checkedFunding = true
			if funding == nil {
				l.s.mu.Lock()
				l.kickReadCreditLocked(trafficReady, fund)
				l.s.mu.Unlock()
			}
			continue
		}
		var funded <-chan struct{}
		if funding != nil {
			funded = funding.Done()
			select {
			case <-funded:
				l.s.mu.Unlock()
				if _, err := fundingState(funding, false); err != nil {
					return 0, err
				}
				funding = nil
				l.s.mu.Lock()
				l.creditDeferred = false
				l.kickReadCreditLocked(trafficReady, fund)
				l.s.mu.Unlock()
				continue
			default:
			}
		}
		if waiter == nil {
			waiter = l.notifyLocked()
		}
		end := l.readEnd
		l.s.mu.Unlock()
		if err := waitLaneOrFunding(waiter.ch, funded, end, &timer); err != nil {
			// The selected original read timer has elapsed even if a later
			// wall reading moves backwards. Retain that exact cause for
			// downstream borrowers; a shorter caller read deadline is local.
			l.s.mu.Lock()
			if end.Equal(l.end) && end.Equal(l.readEnd) {
				l.stopLocked(os.ErrDeadlineExceeded)
			}
			l.s.mu.Unlock()
			return 0, err
		}
	}
}

// RecordWriteLimit projects immutable framing capacity, not live credit or
// authority. Subtract this lane's frame header from its original parent's TLS
// payload bound so nested records do not create extra small BYTES frames.
func (l *Lane) RecordWriteLimit() int {
	if l == nil || l.s == nil {
		return 0
	}
	if l.s.joinReceiveLane == l {
		return ardp.MaximumJoinBytes
	}
	limit := min(ardp.MaximumBodySize, transport.TLSWriteLimit(l.s.conn)-ardp.HeaderSize)
	if l.editionLimit > 0 && l.editionLimit < limit {
		limit = l.editionLimit
	}
	return limit
}

func (l *Lane) Write(p []byte) (int, error) {
	return l.writePayload(p, nil, nil)
}

// grantedInputLocked excludes credit the physical writer has yet to emit.
func (l *Lane) grantedInputLocked() uint32 {
	if l.eof {
		return 0
	}
	return l.receive - l.pendingCredit - l.queuedCredit
}

// WriteFunded starts or joins the original refill before each payload frame.
// Only a frame which cannot be paid from current allowances waits for it.
func (l *Lane) WriteFunded(p []byte, fund func() (ReadFunding, error)) (int, error) {
	return l.writePayload(p, nil, fund)
}

// Each forwarding direction borrows one buffer through its last physical write.
var forwardCopyBuffers = sync.Pool{New: func() any { b := make([]byte, ardp.HeaderSize+ardp.MaximumBodySize); return &b }}

// CleanPeerClose reports an authenticated clean CLOSE already decoded for
// this lane. It authorizes no output and does not replace joined retirement.
func (l *Lane) CleanPeerClose() bool {
	if l == nil || l.s == nil {
		return false
	}
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	return l.peerClosed && !l.peerRefused
}

// RelayFrom copies opaque bytes through the existing frame writer.
// A framed relay claims its original staging charge before borrowing.
// Stream forwarding retains the original credit and short-read behavior.
func (l *Lane) RelayFrom(source io.Reader) error {
	if handled, err := l.relayBodies(source); handled {
		return err
	}
	staging := forwardCopyBuffers.Get().(*[]byte)
	defer forwardCopyBuffers.Put(staging)
	buffer := *staging
	width := min(len(buffer)-ardp.HeaderSize, l.RecordWriteLimit())
	if width <= 0 {
		return errors.New("forwarding lane record capacity unavailable")
	}
	input := buffer[ardp.HeaderSize : ardp.HeaderSize+width]
	for {
		n, readErr := source.Read(input)
		if n > 0 {
			if _, err := l.writePayload(input[:n], buffer[:ardp.HeaderSize+n], nil); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (l *Lane) writePayload(p, buffer []byte, fund func() (ReadFunding, error)) (int, error) {
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	// Relays write opaque bytes directly, without an inner TLS writer to
	// project the enclosing record capacity. Apply that same physical bound
	// here so a full BYTES frame does not split again in the parent TLS.
	limit := l.RecordWriteLimit()
	if len(p) != 0 && limit <= 0 {
		return 0, errors.New("nested lane record capacity unavailable")
	}
	var waiter *laneWaiter
	var timer laneTimer
	defer func() {
		timer.stop()
		if waiter != nil {
			l.s.mu.Lock()
			l.forgetLocked(waiter)
			l.s.mu.Unlock()
		}
	}()
	n := 0
	for len(p) > 0 {
		l.s.mu.Lock()
		if l.closed || l.outputEOF || l.s.stopped {
			peerEOF := l.peerClosed && !l.peerRefused && !l.localClosed && !l.s.stopped && l.s.failure == nil && !l.physicalWriteFailed
			cause := l.cause
			l.s.mu.Unlock()
			if peerEOF {
				return n, io.EOF
			}
			if fund != nil && cause != nil {
				return n, cause
			}
			return n, net.ErrClosed
		}
		if !time.Now().Before(l.writeEnd) {
			l.s.mu.Unlock()
			return n, os.ErrDeadlineExceeded
		}
		credit, end := l.credit, l.writeEnd
		width := min(len(p), limit)
		nested := l.s.joins.nestedLane(l)
		checkOuter := nested && l.paidOutput != nil && l.paidOutput.next != nil
		waitCredit := credit == 0 || ((l.paidOutput != nil || nested || l.s.joins.setupLane(l) || l.wholeWrites) && int(credit) < width)
		var enclosing []byte
		if !waitCredit && buffer == nil && nested {
			enclosing = l.s.joins.enclosingOutput(l)
		}
		if waitCredit && waiter == nil {
			waiter = l.notifyLocked()
		}
		l.s.mu.Unlock()
		var funding ReadFunding
		if fund != nil {
			var err error
			funding, err = fund()
			if err != nil {
				return n, err
			}
		}
		funded, err := fundingState(funding, false)
		if err != nil {
			return n, err
		}
		if waitCredit {
			if err := waitLaneOrFunding(waiter.ch, funded, end, &timer); err != nil {
				return n, err
			}
			continue
		}
		if checkOuter {
			if err := l.waitEnclosingCredit(width); err != nil {
				return n, err
			}
		}
		count := min(width, int(credit))
		var wire []byte
		if buffer != nil {
			// A partial grant can split a read across turns. Subsequent headers
			// reuse bytes whose preceding physical write has already returned.
			wire = buffer[n : n+ardp.HeaderSize+count]
		} else if enclosing != nil {
			wire = enclosing[:ardp.HeaderSize+count]
			copy(wire[ardp.HeaderSize:], p[:count])
		}
		err = l.s.writeFrame(l, ardp.Frame{Kind: ardp.KindBytes, Lane: l.id, Body: p[:count]}, false, wire, fund != nil, funding)
		if enclosing != nil {
			clear(wire)
		}
		if err == errFundingChanged {
			// The turn has returned. Rejoin funding outside Session.mu.
			continue
		}
		if blocked, ok := err.(*paidFrameBlocked); ok {
			// The turn was returned before any debit or TLS output. An ACK
			// can now take the original writer or advance a lower parent.
			// Recheck the attempt because the frame may have become blocked
			// while waiting for credit or the selected physical turn.
			next, err := fund()
			if err != nil {
				return n, err
			}
			done, err := fundingState(next, !blocked.held && blocked.grant == 0)
			if err != nil {
				return n, err
			}
			if done == nil && blocked.grant != 0 {
				// Even a local shortage ends the temporary input protection.
				// Recheck the original paid balance before requiring a right.
				continue
			}
			if done == nil && !blocked.held {
				select {
				case <-blocked.changed:
					continue
				default:
					return n, errors.New("route byte allowance exhausted")
				}
			}
			l.s.mu.Lock()
			// A multi-byte input frees unused header coverage. Do not miss
			// its signal between returning the turn and registering a waiter.
			retry := l.closed || l.outputEOF || l.s.stopped ||
				(blocked.grant != 0 && blocked.grant != l.grantedInputLocked())
			end := l.writeEnd
			if !retry && waiter == nil {
				waiter = l.notifyLocked()
			}
			l.s.mu.Unlock()
			if retry {
				continue
			}
			if err := waitLaneProgress(waiter.ch, done, blocked.changed, end, &timer); err != nil {
				return n, err
			}
			continue
		}
		if err != nil {
			return n, err
		}
		n += count
		p = p[count:]
	}
	return n, nil
}

func (l *Lane) closeStatus(status byte) error {
	return l.closeAfterJoin(status, nil, nil)
}

// CloseInterrupted joins the same physical close as Close. An operation that
// interrupts its own lane supplies the cause to a reader still waiting for input.
func (l *Lane) CloseInterrupted(cause error) error {
	return l.closeAfterJoin(0, nil, cause)
}

// CloseAfterJoin publishes the existing clean CLOSE after the receiving work
// owner has returned its reservation. The lane seals and joins its original
// output before calling returned; only terminal output can follow. The owning
// handler must still return its reservation if another close won first.
func (l *Lane) CloseAfterJoin(returned func() error) error {
	return l.closeAfterJoin(0, returned, nil)
}

func (l *Lane) closeAfterJoin(status byte, returned func() error, cause error) error {
	l.closeOnce.Do(func() {
		defer func() {
			l.deadlines.Wait()
			l.s.mu.Lock()
			l.cleanupJoined = true
			l.s.mu.Unlock()
		}()
		l.s.mu.Lock()
		l.localClosed = true
		emitted := l.openEmitted || l.s.open != nil || l.s.dedicated
		// A preceding peer EOF or failed CREDIT already determined the empty
		// read. A previously stopped lane retains its original cause as well.
		if l.eof || l.creditErr != nil {
			cause = nil
		}
		l.stopLocked(cause)
		deadline := l.interruptOutputLocked()
		l.s.mu.Unlock()
		_, interrupt := l.s.applyOutputDeadline(deadline)
		if interrupt != nil {
			// A failed deadline operation cannot leave an original writer alive
			// until its old bound or disappear from the joined physical result.
			l.s.Retire(interrupt)
			l.closeErr = interrupt
		}
		// Joining the lane writer precedes its terminal frame. A write already
		// in physical output retains its failure through parent retirement.
		l.writeMu.Lock()
		defer l.writeMu.Unlock()
		// Consumption CREDIT does not hold writeMu. All accepted lane output,
		// including queued credit, must relinquish its turn before close returns.
		l.writes.Wait()
		l.deadlines.Wait()
		l.s.mu.Lock()
		creditErr := l.creditErr
		l.s.mu.Unlock()
		if returned != nil && returned() != nil {
			status = 1
		}
		callerExpired := l.caller != nil && (l.caller.Err() == context.DeadlineExceeded || context.Cause(l.caller) == os.ErrDeadlineExceeded)
		sessionExpired := l.s.ctx.Err() == context.DeadlineExceeded
		l.s.mu.Lock()
		// The parent or peer can retire while this Close joins an accepted
		// writer. Its original snapshot cannot authorize another frame.
		peer, stopped := l.peerClosed, l.s.stopped
		originalEnd := l.end
		now := time.Now()
		expired := l.cause == os.ErrDeadlineExceeded || !now.Before(originalEnd) || callerExpired || sessionExpired
		if expired && l.cause == nil {
			l.cause = os.ErrDeadlineExceeded
		}
		if returned != nil && status == 0 && !expired {
			// The original writers have joined and Work has returned. Only
			// CLOSE can use this interval; frameDeadline also caps it at s.end.
			l.cleanupEnd = MinDeadline(originalEnd, now.Add(time.Second))
		}
		l.s.mu.Unlock()
		// Expiry already denies this exact lane at both peers. No new frame
		// may start beyond its immutable bound; absence of a terminal write
		// is not a physical failure of the still-live framing parent.
		if emitted && !peer && !stopped && !expired {
			l.closeErr = l.s.write(l, ardp.Frame{Kind: ardp.KindClose, Lane: l.id, Body: []byte{status}}, true)
			// Parent retirement can win after the snapshot or while CLOSE is
			// queued. Only this exact unemitted CLOSE refusal is unnecessary
			// cleanup; the parent retains its original and physical failures.
			if refusal, ok := l.closeErr.(*frameRetirement); ok && refusal.lane == l && refusal.kind == ardp.KindClose {
				l.closeErr = nil
			}
			// The original bound may expire while CLOSE waits for its turn.
			// This explicit pre-output refusal is the same no-frame retirement
			// as expiry above. A shorter cleanup limit or actual I/O failure
			// remains a failed close and is never classified here.
			if refusal, ok := l.closeErr.(*frameExpiry); ok && refusal.end.Equal(originalEnd) {
				l.closeErr = nil
			}
		}
		if l.closeErr != nil && !localCapacityRefusal(l.closeErr) {
			l.s.Retire(l.closeErr)
		}
		if creditErr != nil {
			l.closeErr = errors.Join(l.closeErr, creditErr)
		}
	})
	return l.closeErr
}

// The first retirement bounds selected CREDIT and directional EOF while they
// join. Ordinary Close shares that bound. Payload is interrupted immediately.
// Called under mu.
func (l *Lane) interruptOutputLocked() *outputDeadline {
	if l.cleanupEnd.IsZero() {
		l.cleanupEnd = MinDeadline(l.end, time.Now().Add(time.Second))
	}
	if l.s.stopped || l.s.ctx.Err() != nil || l.s.active != l || l.s.activeKind == ardp.KindClose {
		// Original cancellation already denies new effects, even before the
		// reader's retirement callback marks stopped. The parent owner interrupts
		// its physical connection. Do not reset a closed socket's deadline
		// while joining the original writer;
		// its actual late write/close failure remains with the framing owner.
		return nil
	}
	end := time.Now()
	if l.s.activeKind == ardp.KindCredit || l.s.activeControl {
		l.s.activeEnd = MinDeadline(l.s.activeEnd, l.cleanupEnd)
		end = l.s.activeEnd
	}
	l.s.activeDeadline.cutoff = MinDeadline(l.s.activeDeadline.cutoff, end)
	l.s.activeDeadline.end = MinDeadline(l.s.activeDeadline.end, end)
	l.s.activeDeadline.control = l.s.activeControl || l.s.activeKind == ardp.KindCredit
	return l.retainOutputDeadlineLocked()
}

// Carry only the earlier bound of an already selected control to its exact
// lower writer. A payload deadline update still cannot interrupt that control,
// but its owning retirement must reach the real physical output at every layer.
func (l *Lane) boundControlOutput(end time.Time) error {
	l.s.mu.Lock()
	l.writeEnd = MinDeadline(l.end, end)
	l.signalLocked()
	deadline := l.boundSelectedOutputLocked(end)
	l.s.mu.Unlock()
	_, err := l.s.applyOutputDeadline(deadline)
	return err
}

// Retain just the currently selected turn. Its owner applies the physical
// deadline outside the lock, independent of any future use of this lane.
func (l *Lane) boundSelectedOutputLocked(end time.Time) *outputDeadline {
	if l.s.stopped || l.s.ctx.Err() != nil || l.s.active != l {
		return nil
	}
	l.s.activeEnd = MinDeadline(l.s.activeEnd, end)
	l.s.activeDeadline.cutoff = MinDeadline(l.s.activeDeadline.cutoff, end)
	l.s.activeDeadline.end = MinDeadline(l.s.activeDeadline.end, end)
	l.s.activeDeadline.control = l.s.activeControl || l.s.activeKind == ardp.KindCredit
	return l.retainOutputDeadlineLocked()
}

// A nested lane decides whether its own deadline effect reached physical I/O.
// Its refusal remains the caller's work error; its actual physical failures
// stay with that exact lower cleanup owner instead of being invented here.
func (l *Lane) retainDeadlineFailureLocked(err error) {
	if err == nil || lowerFramingLane(l.s.conn) != nil {
		return
	}
	l.physicalWriteFailed = true
	l.physicalErr = errors.Join(l.physicalErr, err)
	l.s.writeErr = errors.Join(l.s.writeErr, err)
}
func (l *Lane) Close() error { return l.closeStatus(0) }

// CloseRefused joins the same original lane with the existing refusal terminal.
// It cannot provide the peer's clean-CLOSE witness or release another lane.
func (l *Lane) CloseRefused() error { return l.closeStatus(1) }

// CleanupResult retains only this lane's actual owned output/deadline failures
// after Close has joined its original writers. A peer or authority refusal
// remains in Close's full result, not physical failure of a borrowing session.
func (l *Lane) CleanupResult() (error, bool) {
	if l == nil || l.s == nil {
		return nil, false
	}
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	if !l.cleanupJoined {
		return nil, false
	}
	return l.physicalErr, true
}

func (l *Lane) LocalAddr() net.Addr  { return l.s.conn.LocalAddr() }
func (l *Lane) RemoteAddr() net.Addr { return l.s.conn.RemoteAddr() }
func (l *Lane) SetDeadline(t time.Time) error {
	return errors.Join(l.SetReadDeadline(t), l.SetWriteDeadline(t))
}

// InterruptIO denies this lane's read/write progress and interrupts its actual
// selected payload writer. Parent retirement already interrupts the physical
// stream; this operation then performs no new deadline effect. The parent still
// owns writer/reader join and retains every actual physical failure.
func (l *Lane) InterruptIO() error {
	l.s.mu.Lock()
	l.readEnd, l.writeEnd = time.Now(), time.Now()
	l.signalLocked()
	deadline := l.interruptOutputLocked()
	l.s.mu.Unlock()
	_, err := l.s.applyOutputDeadline(deadline)
	return err
}
func (l *Lane) SetReadDeadline(t time.Time) error {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	if t.IsZero() || t.After(l.end) {
		t = l.end
	}
	if l.readEnd != t {
		l.readEnd = t
		l.signalLocked()
	}
	return nil
}
func (l *Lane) SetWriteDeadline(t time.Time) error {
	l.s.mu.Lock()
	if l.s.stopped || l.s.ctx.Err() != nil {
		l.s.mu.Unlock()
		return net.ErrClosed
	}
	if t.IsZero() || t.After(l.end) {
		t = l.end
	}
	if l.writeEnd != t {
		l.writeEnd = t
		l.signalLocked()
	}
	// Receive-credit output follows the original lane/control lifetime, rather
	// than this data-write deadline. TLS half-close must not interrupt its
	// already started frame. Actual lane/parent retirement still bounds it.
	if l.s.active == l && l.s.activeKind != ardp.KindCredit && !l.s.activeControl {
		l.s.activeDeadline.end = MinDeadline(t, l.s.activeEnd)
		if !l.s.activeDeadline.cutoff.IsZero() {
			l.s.activeDeadline.end = MinDeadline(l.s.activeDeadline.end, l.s.activeDeadline.cutoff)
		}
		deadline := l.retainOutputDeadlineLocked()
		l.s.mu.Unlock()
		_, err := l.s.applyOutputDeadline(deadline)
		return err
	}
	l.s.mu.Unlock()
	return nil
}

var _ net.Conn = (*Lane)(nil)

// RetainUntilFinish transfers one physical reservation's return to this lane.
// The work owner must join its readers/writers before calling Finish; receiving
// handlers finish after their terminal write. Refusal leaves return ownership
// with the caller. The callback runs outside the framing lock.
func (l *Lane) RetainUntilFinish(release func()) error {
	if release == nil {
		return errors.New("route physical return absent")
	}
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	if l.finished || l.afterFinish != nil {
		return errors.New("route physical return unavailable")
	}
	l.afterFinish = release
	return nil
}

// Finish belongs to the work owner after its readers/writers have joined.
// Identifier floors stay in the session; retained input keeps its accounting.
func (l *Lane) Finish() { l.finish(false) }

// FinishDiscardInput returns the completed child's unused input. Its work
// owner calls this after joining the final consumer. The sole physical reader
// may still hold a body buffer, so the funded window waits for that loan.
func (l *Lane) FinishDiscardInput() { l.finish(true) }

func (l *Lane) finish(discardInput bool) {
	l.s.mu.Lock()
	l.creditSealed = true
	l.signalLocked()
	creditDone := l.creditDone
	l.s.mu.Unlock()
	if creditDone != nil {
		<-creditDone
	}
	l.s.mu.Lock()
	l.s.joins.openingFinished(l, false)
	if l.finished {
		l.s.mu.Unlock()
		return
	}
	if discardInput {
		l.stopLocked(nil)
		l.releaseQueuedLocked(uint64(l.input.size()))
		l.input.buffer = nil
		l.input.count = 0
	}
	if l.queueTermination {
		l.queueBound.release(ardp.HeaderSize + 1)
		l.queueTermination = false
	}
	l.s.finishChildLocked(l)
	l.s.detachFinishedLaneLocked(l)
	release := l.afterFinish
	l.afterFinish = nil
	if release != nil {
		l.s.finishes.Add(1)
	}
	l.s.mu.Unlock()
	if release != nil {
		defer l.s.finishes.Done()
		release()
	}
}

func (l *Lane) releaseQueuedLocked(size uint64) {
	l.s.queued -= size
	if l.input.storage == nil {
		l.s.queues.release(size)
	}
	if l.queueBound != nil {
		l.queueBound.release(size)
	}
}

func (l *Lane) frameDeadline(f ardp.Frame, terminal bool) time.Time {
	if terminal {
		return MinDeadline(l.cleanupEnd, l.s.end)
	}
	if f.Kind == ardp.KindCredit || f.Kind == ardp.KindForwardingCredit {
		return l.s.joins.creditDeadline(l)
	}
	if f.Kind == ardp.KindOpen {
		return MinDeadline(l.openEnd, l.writeEnd)
	}
	return l.writeEnd
}

// Deadline returns the current physical bound, including pending-handshake and
// child-group shortening. It supplies no Network or admission authority.
func (l *Lane) Deadline() time.Time {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	return l.end
}

func (l *Lane) Bound(end time.Time) error {
	return l.bound(end, false)
}

// A retiring nested role may encounter its lower lane after the lower owner
// already stopped. Preserve that owner's actual failure at this refusal; a
// live or independently closed lane keeps the ordinary horizon rules.
func (l *Lane) boundRoleRetirement(end time.Time) error {
	return l.bound(end, true)
}

func (l *Lane) bound(end time.Time, roleRetirement bool) error {
	l.s.mu.Lock()
	if roleRetirement && l.closed && l.s.stopped && !end.After(l.hardEnd) && time.Now().Before(end) {
		cause := errors.Join(l.cause, l.s.failure)
		if cause != nil {
			l.s.mu.Unlock()
			return cause
		}
	}
	if l.closed || end.After(l.hardEnd) || !time.Now().Before(end) {
		l.s.mu.Unlock()
		return errors.New("route child horizon invalid")
	}
	l.hardEnd = end
	l.end = MinDeadline(l.end, end)
	l.readEnd = MinDeadline(l.readEnd, l.end)
	l.writeEnd = MinDeadline(l.writeEnd, l.end)
	l.signalLocked()
	if l.s.active == l && l.s.activeEnd.After(l.end) && !l.s.stopped && l.s.ctx.Err() == nil {
		// This shortens the original lane horizon, unlike a temporary payload
		// write deadline. An already started CREDIT must obey the new original
		// bound too, while retaining its physical result until joined Close.
		l.s.activeEnd = l.end
		l.s.activeDeadline.cutoff = MinDeadline(l.s.activeDeadline.cutoff, l.end)
		l.s.activeDeadline.end = MinDeadline(l.s.activeDeadline.end, l.end)
		l.s.activeDeadline.control = l.s.activeControl || l.s.activeKind == ardp.KindCredit
		deadline := l.retainOutputDeadlineLocked()
		l.s.mu.Unlock()
		_, err := l.s.applyOutputDeadline(deadline)
		return err
	}
	l.s.mu.Unlock()
	return nil
}

func (l *Lane) BeginRole() error {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	if l.closed || !l.handshake || !time.Now().Before(l.end) {
		return errors.New("route pending child unavailable")
	}
	l.handshake = false
	l.uncredited = uint32(l.input.size())
	return nil
}

// Admit transfers an ordinary Carrier lane to its verified local role. The
// forwarding sender accounts at its admitted parent, the receiver at its
// independently admitted inner role. Neither peer can signal this transition.
func (l *Lane) Admit(end time.Time) error { return l.activate(end, true) }

// ActivateBootstrap keeps the complete restricted exchange on its original
// physical reserve as well as its own smaller bootstrap budget.
func (l *Lane) ActivateBootstrap(end time.Time) error { return l.activate(end, false) }

func (l *Lane) activate(end time.Time, admittedRole bool) error {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	if l.closed || l.handshake || !time.Now().Before(l.end) || !time.Now().Before(end) || end.After(l.hardEnd) || (admittedRole && l.trafficLimit != 0) {
		return errors.New("route admitted child unavailable")
	}
	if admittedRole && l.s.nodeCarrier && !l.roleAccounted {
		l.s.used -= l.carrierSetup
		l.carrierSetup = 0
		l.roleAccounted = true
	}
	l.end = end
	l.readEnd = end
	l.writeEnd = end
	l.signalLocked()
	return nil
}

func (l *Lane) CloseWrite() error {
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	l.s.mu.Lock()
	if l.peerClosed && !l.peerRefused && !l.localClosed && !l.s.stopped && l.s.failure == nil && l.s.ctx.Err() == nil && !l.physicalWriteFailed {
		// The exact peer has terminated both directions. No further EOF may
		// be emitted on that lane; this discharges only directional cleanup,
		// while Close still joins and retains any late physical failure.
		l.s.mu.Unlock()
		return nil
	}
	if l.closed || l.outputEOF {
		l.s.mu.Unlock()
		return net.ErrClosed
	}
	l.outputEOF = true
	l.s.mu.Unlock()
	return l.s.write(l, ardp.Frame{Kind: ardp.KindEOF, Lane: l.id}, false)
}
