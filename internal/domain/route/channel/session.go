package channel

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

const Window = uint32(64 << 10)

// Session owns one physical framing boundary and all of its borrowers. The
// owner cancels admission before interrupting I/O; Close waits for the reader
// and every child handler, retaining physical and protocol cleanup failures.
type Session struct {
	forwardingReceive       *ForwardingReceive
	forwardingLane          *Lane
	forwardingBuffer        []byte
	conn                    net.Conn
	ctx                     context.Context
	cancel                  context.CancelFunc
	end                     time.Time // original OPEN ceiling for new children
	paidEnd                 atomic.Pointer[time.Time]
	expiry                  *time.Timer // guarded by mu; only for sequenced Forward parents
	mu                      sync.Mutex
	deadlineMu              sync.Mutex // Physical deadline effects, never state admission.
	deadlines               sync.WaitGroup
	lanes                   map[uint32]*Lane
	next, last              uint32
	live                    uint32
	reservedControls        uint32
	queued, used, limit     uint64
	selectedOutputCharge    uint64 // selected BYTES charge pending the physical deadline gate
	paidOutputHeld          uint64
	paidOutputChanged       chan struct{} // allocated only when a selected paid frame cannot start
	paidOutputPath          paidOutputPath
	stopped                 bool
	started                 bool
	finishingRole           bool
	failure                 error
	writing                 bool   // protected by mu; one frame owns the output turn
	completedOutput         uint64 // advance when an output turn joins
	opening                 chan struct{}
	active                  *Lane
	activeKind              uint8
	activeControl           bool
	activeEnd               time.Time
	activeDeadline          *outputDeadline
	nodeCarrier             bool
	pending                 bool
	dedicated               bool
	joinReceiveLane         *Lane
	joinBatchBuffer         []byte
	joinBatchActive         bool
	completedJoinOutput     []byte // cleared envelope held by the selected turn until release
	queues                  *Budget
	readerDone              chan struct{}
	readerOnce              sync.Once
	children                sync.WaitGroup
	writes                  sync.WaitGroup
	finishes                sync.WaitGroup
	physicalOnce, closeOnce sync.Once
	physicalErr, closeErr   error
	closeOutcome            error
	writeErr                error
	output                  []*frameTurn
	outbound, controlQueued uint64
	lastData                uint32
	lastControl             bool
	open                    func(context.Context, *Lane, []byte) error
	prepareOpen             func(*Lane, []byte) error
	check                   func() error
	parentControl           func(context.Context, ardp.Frame, uint64, uint64) error
	chargeOutput            func(uint64) error
	repeatReceipt           ardp.ForwardReceipt // at most one extra reply for an actual retransmission
	lastForward             ardp.ForwardReceipt // last acknowledged successor on this physical channel
	exchange                *parentExchange
}

// Start transfers the sole reader only after its owning handshake has
// committed. A refused preparation joins without starting physical input.
func (s *Session) Start() {
	s.readerOnce.Do(func() {
		s.mu.Lock()
		stopped := s.stopped
		s.started = true
		s.mu.Unlock()
		if stopped {
			close(s.readerDone)
			return
		}
		go s.read()
	})
}

// Handlers are fixed before the reader is transferred. Composition
// supplies decisions; the framing owner supplies the accounted input witness.
type Handlers struct {
	// PrepareOpen reserves finite child capacity before the sole reader can
	// retain pipelined handshake bytes. It runs outside the framing lock and
	// must not perform transport or wait for the child handler.
	PrepareOpen   func(*Lane, []byte) error
	Open          func(context.Context, *Lane, []byte) error
	ParentControl func(context.Context, ardp.Frame, uint64, uint64) error
	// Output admits each complete physical frame before debit or emission.
	// It runs under the framing lock and must perform no I/O or reenter it.
	Output func(uint64) error
	// RenewableForward keeps the original OPEN ceiling while allowing an
	// authenticated, separately paid Forward parent to advance its own time.
	RenewableForward bool
	FirstUntil       time.Time
}

// Prepare leaves reading stopped so a dedicated accepted lane can be
// installed atomically before any peer data arrives at the framing owner.
func Prepare(ctx context.Context, conn net.Conn, end time.Time, limit uint64, check func() error, pending bool, queues *Budget, handlers Handlers) *Session {
	var child context.Context
	var cancel context.CancelFunc
	if handlers.RenewableForward {
		child, cancel = context.WithCancel(ctx)
	} else {
		child, cancel = context.WithDeadline(ctx, end)
	}
	s := &Session{conn: conn, ctx: child, cancel: cancel, end: end, lanes: make(map[uint32]*Lane), next: 1,
		limit:         limit,
		opening:       make(chan struct{}, 1),
		readerDone:    make(chan struct{}),
		check:         check,
		pending:       pending,
		queues:        queues,
		open:          handlers.Open,
		prepareOpen:   handlers.PrepareOpen,
		parentControl: handlers.ParentControl,
		chargeOutput:  handlers.Output,
	}
	if handlers.RenewableForward {
		if !handlers.FirstUntil.IsZero() {
			end = MinDeadline(end, handlers.FirstUntil)
		}
		s.paidEnd.Store(&end)
		s.mu.Lock()
		s.expiry = time.AfterFunc(time.Until(end), s.expireForward)
		s.mu.Unlock()
	}
	return s
}

// PrepareNodeCarrier prepares the authenticated shared transport. Its reserve
// covers traffic without an admitted role. Actual role sessions retain their
// own irrevocable admission, byte allowance and refill accounting.
func PrepareNodeCarrier(ctx context.Context, conn net.Conn, end time.Time, check func() error, pending bool, queues *Budget, handlers Handlers) *Session {
	s := Prepare(ctx, conn, end, 32<<20, check, pending, queues, handlers)
	s.nodeCarrier = true
	return s
}

// sessionChargeLocked leaves retired, restricted and unadmitted traffic on
// the transport reserve. Credit, queue and role checks use the full frame size.
func (s *Session) sessionChargeLocked(l *Lane, kind uint8, cost uint64) uint64 {
	if s.nodeCarrier && l != nil && l.roleAccounted && (!l.closed || kind == ardp.KindClose && !l.peerClosed) && time.Now().Before(l.end) {
		return 0
	}
	return cost
}

func (s *Session) debitLocked(l *Lane, charge uint64) {
	s.used += charge
	if s.nodeCarrier && l != nil && !l.roleAccounted {
		l.carrierSetup += charge
	}
}

func (s *Session) HoldControl() (func(), error) { return s.queues.HoldControl() }

// finishInputBorrowLocked returns a physical reader's original ring loan.
// A retired forwarding child can now relinquish its window to a sibling.
func (s *Session) finishInputBorrowLocked(l *Lane) {
	if l != nil {
		l.input.reading = false
		s.detachFinishedLaneLocked(l)
	}
}

func (s *Session) read() {
	defer close(s.readerDone)
	interruptDone := make(chan struct{})
	stop := context.AfterFunc(s.ctx, func() { defer close(interruptDone); s.Retire(s.ctx.Err()) })
	defer func() {
		if !stop() {
			<-interruptDone
		}
	}()
	var header [ardp.HeaderSize]byte
	var borrowed *Lane
	var payload func(uint32, int) []byte
	if s.forwardingReceive != nil || s.joinReceiveLane != nil {
		payload = func(id uint32, size int) []byte {
			s.mu.Lock()
			defer s.mu.Unlock()
			lane := s.lanes[id]
			if s.stopped || lane == nil || lane.closed || lane.eof {
				return nil
			}
			body := lane.input.borrowTail(size)
			if body != nil {
				borrowed = lane
			}
			return body
		}
	}
	for {
		f, err := ardp.ReadFrameInto(s.conn, &header, s.joinReceiveLane != nil, payload)
		if err != nil {
			if s.dedicated && err == io.EOF {
				// A raw TLS/Carrier EOF is not the inner JOIN terminal. Keep
				// already accepted bytes and their reservation until consumed.
				err = io.ErrUnexpectedEOF
			}
			s.mu.Lock()
			s.finishInputBorrowLocked(borrowed)
			stopped := s.stopped
			if !stopped && s.finishingRole && err == io.EOF {
				// Orderly local role completion still needs the exact lower
				// peer CLOSE. Keep that reader alive rather than aborting its
				// Carrier as soon as the reverse direction reaches EOF.
				s.failure = err
				s.mu.Unlock()
				return
			}
			s.mu.Unlock()
			if !stopped {
				s.Retire(transport.RetainedPeerReadCause(s.conn, err))
			}
			return
		}
		if s.check != nil {
			if err := s.check(); err != nil {
				s.mu.Lock()
				s.finishInputBorrowLocked(borrowed)
				s.mu.Unlock()
				s.Retire(err)
				return
			}
		}
		s.mu.Lock()
		direct := borrowed
		borrowed = nil
		s.finishInputBorrowLocked(direct)
		if s.stopped {
			s.mu.Unlock()
			return
		}
		if paid := s.paidEnd.Load(); paid != nil && !time.Now().Before(*paid) {
			s.mu.Unlock()
			s.Retire(context.DeadlineExceeded)
			return
		}
		cost := uint64(ardp.HeaderSize + len(f.Body))
		repeat := false
		if f.Kind == ardp.KindForwardReceipt && s.repeatReceipt.Sequence != 0 && s.repeatReceipt == s.lastForward {
			got, err := ardp.DecodeForwardReceipt(f)
			repeat = err == nil && got == s.repeatReceipt
		}
		refillAccepted := !repeat && f.Lane == 0 && (f.Kind == ardp.KindAccept || f.Kind == ardp.KindForwardReceipt) && s.exchange != nil && s.exchange.reply != nil && s.exchange.charged
		if refillAccepted {
			if s.exchange.timeOnly {
				// All earlier output reached this peer before the request.
				// Its receipt may include additional crossed input but
				// cannot grant more than remained at our request.
				s.exchange.remaining = s.limit - s.exchange.witness
			}
			acceptErr := s.exchange.checkReceipt(f)
			refillBytes := s.exchange.remaining
			refused := errors.Is(acceptErr, ErrForwardRefused)
			if acceptErr != nil && !refused || s.exchange.caller == nil || s.exchange.caller.Err() != nil ||
				!refused && !s.exchange.timeOnly && (s.exchange.witness > s.used || s.exchange.witness > math.MaxUint64-refillBytes || cost > refillBytes || s.used-s.exchange.witness+s.outputHeldLocked() > refillBytes-cost) {
				s.mu.Unlock()
				s.Retire(errors.Join(errors.New("route refill acknowledgement refused"), acceptErr))
				return
			}
			// Replacement precedes the ACK debit; concurrent debits remain used.
			if !refused && s.exchange.expected.Until.After(s.exchange.originalEnd) {
				if s.paidEnd.Load() == nil || !s.confirmedForwardEnd().Equal(s.exchange.originalEnd) || !time.Now().Before(s.exchange.originalEnd) {
					s.mu.Unlock()
					s.Retire(context.DeadlineExceeded)
					return
				}
				next := s.exchange.expected.Until
				s.paidEnd.Store(&next)
				s.expiry.Reset(time.Until(next))
			}
			if !refused && !s.exchange.timeOnly {
				s.limit = s.exchange.witness + refillBytes
				s.signalPaidOutputLocked()
			}
			if s.exchange.expected.Sequence != 0 {
				// checkReceipt verified these effects against this request.
				s.lastForward, _ = ardp.DecodeForwardReceipt(f)
				if s.repeatReceipt.Sequence == s.lastForward.Sequence {
					s.repeatReceipt = s.lastForward
				}
			}
		}
		l := s.lanes[f.Lane]
		charge := s.sessionChargeLocked(l, f.Kind, cost)
		if charge > s.availableLocked() {
			s.mu.Unlock()
			s.Retire(errors.New("route byte allowance exhausted"))
			return
		}
		s.debitLocked(l, charge)
		if repeat {
			s.repeatReceipt = ardp.ForwardReceipt{}
			s.mu.Unlock()
			continue
		}
		if s.dedicated && f.Lane != 1 && !refillAccepted {
			s.mu.Unlock()
			s.Retire(errors.New("unexpected dedicated JOIN lane"))
			return
		}
		if f.Lane == 0 {
			if refillAccepted {
				reply := s.exchange.reply
				s.exchange.reply = nil
				reply <- f
				s.mu.Unlock()
				continue
			}
			remaining := s.limit - s.used - s.selectedOutputCharge
			if f.Kind == ardp.KindForwardRenew && s.parentControl != nil && s.exchange != nil && s.exchange.request == sha256.Sum256(f.Body) {
				// Coalesce an exact in-flight duplicate. Both wire frames have
				// been charged; only the first may install a successor.
				s.exchange.repeat = true
				clear(f.Body)
				s.mu.Unlock()
				continue
			}
			if s.parentControl != nil && s.exchange == nil && ((f.Kind == ardp.KindAdmit && len(f.Body) == 355 && f.Body[0] == 2) || f.Kind == ardp.KindForwardRenew) && remaining != 0 {
				s.exchange = &parentExchange{charged: true, witness: s.used}
				if f.Kind == ardp.KindForwardRenew {
					s.exchange.request = sha256.Sum256(f.Body)
					// A selected BYTES still belongs to the existing limit.
					// Its deadline gate will debit or return it independently.
					if request, err := ardp.DecodeForwardRequest(f); err == nil && !request.RefillBytes {
						remaining = s.limit - s.used
					}
				}
				witness := s.used
				s.children.Add(1)
				s.mu.Unlock()
				go func() {
					defer s.children.Done()
					defer clear(f.Body)
					for {
						err := s.parentControl(s.ctx, f, witness, remaining)
						if err != nil {
							s.Retire(err)
						}
						s.mu.Lock()
						if err != nil || s.stopped || !s.exchange.repeat {
							s.exchange = nil
							s.mu.Unlock()
							return
						}
						s.exchange.repeat = false
						s.mu.Unlock()
					}
				}()
				continue
			}
			s.mu.Unlock()
			s.Retire(errors.New("unexpected Route parent control"))
			return
		}
		if f.Kind == ardp.KindOpen {
			if s.open == nil || l != nil || f.Lane%2 != 1 || f.Lane <= s.last {
				s.mu.Unlock()
				s.Retire(errors.New("route child unavailable"))
				return
			}
			l, err = s.newChildLocked(f.Lane, f.Body)
			if err != nil && err != errSharedChildCapacity {
				s.mu.Unlock()
				s.Retire(err)
				return
			}
			s.last = f.Lane
			if err == errSharedChildCapacity {
				s.mu.Unlock()
				s.refuseChild(f.Lane, f.Body)
				continue
			}
			if s.nodeCarrier {
				l.carrierSetup = cost // The OPEN was debited before this lane existed.
			}
			l.trafficUsed = cost
			body := append([]byte(nil), f.Body...)
			s.children.Add(1)
			s.mu.Unlock()
			var prepared error
			if s.prepareOpen != nil {
				prepared = s.prepareOpen(l, body)
				if prepared != nil {
					l.Seal()
				}
			}
			go func() {
				defer s.children.Done()
				defer l.FinishDiscardInput()
				err := prepared
				if err == nil {
					err = s.announceForwardingCredit(l)
				}
				if err == nil {
					err = s.open(l.ctx, l, body)
				}
				status := byte(0)
				if err != nil {
					status = 1
				}
				if closeErr := l.closeStatus(status); closeErr != nil && !localCapacityRefusal(closeErr) {
					s.Retire(errors.Join(err, closeErr))
				}
			}()
			continue
		}
		if l == nil {
			if f.Lane%2 == 1 && ((s.open != nil && f.Lane <= s.last) || (s.open == nil && f.Lane < s.next)) {
				s.mu.Unlock()
				continue
			}
			s.mu.Unlock()
			s.Retire(errors.New("unknown Route lane"))
			return
		}
		// A retired lane retains its identifier. Late input cannot acquire a
		// queue reservation or poison live siblings.
		// Retain an exact peer terminal even during local Close: it can still
		// discharge our queued terminal before physical output starts. Other
		// late traffic cannot revive the lane or acquire input capacity.
		firstPeerClose := f.Kind == ardp.KindClose && l.localClosed && !l.peerClosed
		if ((l.closed && !firstPeerClose) || !time.Now().Before(l.end)) && !(s.dedicated && f.Kind == ardp.KindClose) {
			l.stopLocked(os.ErrDeadlineExceeded)
			s.mu.Unlock()
			continue
		}
		if l.trafficLimit != 0 && f.Kind != ardp.KindClose {
			if cost > l.trafficLimit-l.trafficUsed {
				l.stopLocked(errors.New("route child byte allowance exhausted"))
				s.mu.Unlock()
				continue
			}
			l.trafficUsed += cost
		}
		var deadline *outputDeadline
		switch f.Kind {
		case ardp.KindBytes:
			if l.handshake && l.handshakeBytes+l.handshakeOutput+uint32(len(f.Body)) > 4096 {
				err = errors.New("route pending TLS allowance exhausted")
			} else if l.eof || l.pendingCredit+l.queuedCredit > l.receive || uint32(len(f.Body)) > l.receive-l.pendingCredit-l.queuedCredit || l.input.size()+len(f.Body) > int(l.receiveWindow) || s.queued+s.outbound+uint64(len(f.Body)) > 4<<20 {
				err = errors.New("route receive credit exhausted")
			} else if l.queueBound != nil && !l.queueBound.reserve(uint64(len(f.Body))) {
				// Exhausting this child group's smaller queue denies only this
				// child. Its reserved terminal capacity still permits CLOSE.
				l.stopLocked(errors.New("route child queue exhausted"))
			} else if l.input.storage == nil && !s.queues.reserve(uint64(len(f.Body))) {
				if l.queueBound != nil {
					l.queueBound.release(uint64(len(f.Body)))
				}
				err = errors.New("route receive credit exhausted")
			} else {
				l.receive -= uint32(len(f.Body))
				l.receiveCreditMetric.Decrease(uint64(len(f.Body)))
				if l.handshake {
					l.handshakeBytes += uint32(len(f.Body))
				}
				if direct == l {
					l.input.count += len(f.Body)
				} else {
					l.input.append(f.Body)
				}
				s.queued += uint64(len(f.Body))
				l.signalLocked()
			}
		case ardp.KindCredit:
			n := binary.BigEndian.Uint32(f.Body)
			if n > l.sendWindow-l.credit {
				err = errors.New("route credit overflow")
			} else {
				l.credit += n
				l.sendCreditMetric.Increase(uint64(n))
				l.signalLocked()
			}
		case ardp.KindForwardingCredit:
			if !l.forwardingChild || l.sendWindow != Window || !l.openEmitted && s.open == nil {
				err = errors.New("unexpected forwarding credit")
			} else {
				l.sendWindow = ardp.ForwardingWindow
				extra := ardp.ForwardingWindow - Window
				l.credit += extra
				l.sendCreditMetric.Increase(uint64(extra))
				l.signalLocked()
			}
		case ardp.KindEOF:
			if l.eof {
				err = errors.New("duplicate Route EOF")
			} else {
				l.eof = true
				l.signalLocked()
			}
		case ardp.KindClose:
			l.peerClosed = true
			l.peerRefused = f.Body[0] != 0
			l.signalLocked() // Local retirement may already have sealed the lane.
			cause := error(nil)
			if f.Body[0] != 0 {
				cause = errors.New("route peer refused lane")
				if s.dedicated {
					// This sole lane is the whole JOIN channel, so its refusal
					// also remains the channel's joined terminal outcome.
					err = cause
				}
			}
			l.stopLocked(cause)
			deadline = l.interruptOutputLocked()
		default:
			err = errors.New("unexpected Route child frame")
		}
		s.mu.Unlock()
		if _, interrupt := s.applyOutputDeadline(deadline); interrupt != nil {
			err = errors.Join(err, interrupt)
		}
		if err != nil {
			s.Retire(err)
			return
		}
		if s.dedicated && f.Kind == ardp.KindClose {
			// The authenticated inner terminal ends this reader. The stream
			// owner still joins writers and drains or releases retained input.
			return
		}
	}
}

func (s *Session) newLaneLocked(id uint32) *Lane {
	l := &Lane{sendCreditMetric: measurement.Track(runtimeevent.RouteSendCredit), receiveCreditMetric: measurement.Track(runtimeevent.RouteReceiveCredit), s: s, id: id, end: s.end, readEnd: s.end, writeEnd: s.end, sendWindow: Window, receiveWindow: Window, credit: Window, receive: Window}
	l.sendCreditMetric.Increase(uint64(Window))
	l.receiveCreditMetric.Increase(uint64(Window))
	l.ctx, l.cancel = context.WithCancelCause(s.ctx)
	l.hardEnd = s.end
	l.handshake = s.pending
	if s.pending {
		l.end = MinDeadline(s.end, time.Now().Add(10*time.Second))
		l.readEnd = l.end
		l.writeEnd = l.end
	}
	s.lanes[id] = l
	s.live++
	return l
}
