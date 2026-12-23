package pairing

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// Each side has one synchronous frame pump. Its actual incoming frame and
// encoded outgoing frame, including the fixed RESULT, fit this reservation.
const joinFrameMemory = 2 * (ardp.HeaderSize + ardp.MaximumJoinBytes)

// Capacity holds one side's bounded frame memory and child position.
// Reserve it before irreversible admission spend; release only after Serve
// (or refused admission physical cleanup) has joined. Do not copy it.
type Capacity struct {
	returnMemory func()
	reserved     time.Time
	once         sync.Once
}

// ReserveCapacity claims memory from the receiving principal's shared budget.
func ReserveCapacity(queues *framing.Budget) (*Capacity, error) {
	if queues == nil {
		return nil, errors.New("route JOIN capacity unavailable")
	}
	release, err := queues.HoldChild(joinFrameMemory)
	if err != nil {
		return nil, errors.Join(errors.New("route JOIN capacity unavailable"), err)
	}
	return &Capacity{returnMemory: release, reserved: time.Now()}, nil
}

// Release returns the held position exactly once after physical join.
// A nil or unreserved capacity owns no resource.
func (c *Capacity) Release() {
	if c != nil && c.returnMemory != nil {
		c.once.Do(c.returnMemory)
	}
}

// Pairing belongs to one exact receiving duty. Each pair owns both physical
// sides until their readers and writers have returned. No Admission rule or
// shared Grant moves into this owner.
type Pairing struct {
	mu        sync.Mutex
	entries   map[[32]byte]*joinPair
	record    func(error)
	authority *role.Authority
}

type joinPair struct {
	owner                    *Pairing
	secret, context, profile [32]byte
	sides                    [2]*joinSide
	setup                    time.Time
	matched, stopped, joined chan struct{}
	sealed                   bool
	err                      error
	interruptErr             error
	interruptOnce            sync.Once
	refills                  sync.WaitGroup
	refillErr                error
}

type joinSide struct {
	resultSetup
	ctx          context.Context
	conn         net.Conn
	hello        ardp.Hello
	request      ardp.JoinRequest
	check        func() error
	refill       Refill
	outputMu     sync.Mutex
	outputReady  *sync.Cond
	nextOutput   uint64
	servedOutput atomic.Uint64
	interruptIO  func() error
	pair         *joinPair
	limit, used  uint64
	credit       uint32
	eof          bool

	sharedAuthority bool

	closeOnce    sync.Once
	closeErr     error
	physicalErr  error
	activeKind   uint8              // guarded by pair.owner.mu while paired
	terminalOut  bool               // the relay owns this side's selected final write
	cancelRefill context.CancelFunc // guarded by pair.owner.mu while paired
}

// Refill admits fresh work on this side's original authenticated channel.
// The receiver owns the spend and keeps its reservation through physical join.
type Refill func(ctx context.Context, remaining uint64, token []byte) (uint64, error)

// NewPairing binds retained physical failures to the receiving owner.
// record may be nil; otherwise it must tolerate concurrent calls and must not
// call back into this Pairing. Construction acquires no resources or authority.
func NewPairing(record func(error)) *Pairing {
	return &Pairing{record: record}
}

// NewReceivingPairing binds the original receiving duty. Sides served
// through this authority can share the fresh observation for one output.
func NewReceivingPairing(authority role.Authority, record func(error)) *Pairing {
	return &Pairing{record: record, authority: &authority}
}

// Serve owns conn after valid preparation until both sides' physical work joins.
// The caller supplies the original admitted allowance and currentness check;
// Pairing neither verifies nor releases an Admission Grant. Capacity remains
// held by the caller until this method returns. The zero Pairing is usable
// without physical-failure recording; it must not be copied after use.
// interruptIO, when supplied, belongs to the exact admitted lower lane; it
// interrupts that owner without resetting an already stopped frame deadline.
func (o *Pairing) Serve(ctx context.Context, conn net.Conn, hello ardp.Hello, limit uint64, check func() error, capacity *Capacity, interruptIO func() error, refill Refill) (result error) {
	if o == nil || ctx == nil || conn == nil || capacity == nil || capacity.returnMemory == nil || hello.Purpose != ardp.PurposeDataJoin || limit < role.AdmissionWireBytes+3*ardp.HeaderSize+4096+16384+1 {
		return errors.New("route JOIN preparation absent")
	}
	s := &joinSide{ctx: ctx, conn: conn, hello: hello, check: check, refill: refill, interruptIO: interruptIO, limit: limit, used: role.AdmissionWireBytes}
	return o.serve(s, capacity)
}

// The caller determines the expected handshake before reading any request bytes.
func (o *Pairing) serve(s *joinSide, capacity *Capacity) (result error) {
	ctx, conn, hello := s.ctx, s.conn, s.hello
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(interrupted)
		o.mu.Lock()
		pair := s.pair
		terminalOut := s.terminalOut
		o.mu.Unlock()
		if terminalOut {
			// The side's original context still fences its own effects. The
			// final writer retains its result and the relay joins both owners.
			// This holder may retire as soon as it receives its terminal.
			return
		}
		if pair != nil {
			pair.stop(ctx.Err())
		} else {
			s.interrupt()
		}
	})
	defer func() {
		if !stop() {
			<-interrupted
		}
		s.interrupt()
		result = errors.Join(result, s.closeErr)
		if s.pair == nil {
			physical := errors.Join(s.physicalErr, s.closeErr)
			result = errors.Join(result, s.physicalErr)
			if o.record != nil {
				o.record(physical)
			}
		}
		clear(s.request.Secret[:])
		clear(s.request.Context[:])
	}()
	setup := framing.MinDeadline(hello.Deadline, capacity.reserved.Add(30*time.Second))
	if err := s.deadline(setup, false); err != nil {
		return err
	}
	f, err := ardp.ReadFrame(conn)
	if err != nil {
		return err
	}
	if s.limited() {
		// Account the complete physical frame even if its offer is refused.
		s.used += uint64(ardp.HeaderSize + len(f.Body))
	}
	if f.Kind != ardp.KindOperation || f.Lane != 1 {
		clear(f.Body)
		return errors.New("route JOIN requires one local lane")
	}
	s.request, err = s.decodeRequest(f.Body)
	clear(f.Body)
	f.Body = nil
	if err != nil {
		return err
	}
	if !s.limited() {
		s.used += ardp.HeaderSize + 4096
	}
	if err := s.current(); err != nil {
		return err
	}
	setup = framing.MinDeadline(setup, s.request.Deadline)
	if !time.Now().Before(s.request.Deadline) || s.request.Deadline.After(hello.Deadline) {
		return errors.Join(errors.New("route JOIN setup deadline invalid"), s.refuse(setup))
	}
	o.mu.Lock()
	if err := ctx.Err(); err != nil {
		o.mu.Unlock()
		return err
	}
	if !time.Now().Before(setup) {
		o.mu.Unlock()
		return context.DeadlineExceeded
	}
	if o.entries == nil {
		o.entries = make(map[[32]byte]*joinPair)
	}
	p := o.entries[s.request.Secret]
	if p != nil {
		other := p.sides[2-s.request.Side]
		if p.sealed || other == nil || !other.compatible(s.resultSetup) || p.context != s.request.Context || p.profile != hello.ProfileDigest || p.sides[s.request.Side-1] != nil || !time.Now().Before(p.setup) {
			o.mu.Unlock()
			return errors.Join(errors.New("route JOIN counterpart unavailable"), s.refuse(setup))
		}
	} else {
		p = &joinPair{owner: o, secret: s.request.Secret, context: s.request.Context, profile: hello.ProfileDigest, setup: setup, matched: make(chan struct{}), stopped: make(chan struct{}), joined: make(chan struct{})}
		o.entries[p.secret] = p
	}
	s.pair = p
	p.sides[s.request.Side-1] = s
	paired := p.sides[0] != nil && p.sides[1] != nil
	if paired {
		p.setup = framing.MinDeadline(p.setup, setup)
		close(p.matched)
	}
	o.mu.Unlock()
	if !paired {
		go p.run()
	}
	<-p.joined
	return p.err
}

func (s *joinSide) current() error {
	if err := s.currentCaller(); err != nil {
		return err
	}
	if s.check != nil {
		if err := s.check(); err != nil {
			return err
		}
	}
	return s.currentCaller()
}

func (s *joinSide) currentCaller() error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if !time.Now().Before(s.hello.Deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func (s *joinSide) interrupt() {
	s.closeOnce.Do(func() { s.closeErr = errors.Join(s.interruptPhysical(), s.conn.Close()) })
}

// Receiving composition supplies the exact admitted lower lane's interruption.
// Its owner distinguishes stopped framing from an actual deadline effect. Raw
// transports retain their own deadline operation and every resulting failure.
func (s *joinSide) interruptPhysical() error {
	if s.interruptIO != nil {
		return s.interruptIO()
	}
	return s.conn.SetDeadline(time.Now())
}

func (p *joinPair) stop(cause error) {
	p.owner.mu.Lock()
	p.sealLocked(cause)
	sides := p.sides
	p.owner.mu.Unlock()
	p.interruptOnce.Do(func() {
		// Interrupt every borrower before waiting for either side to finish.
		// Repeated/late callbacks join this same operation; they cannot mutate
		// the terminal result after the pair publishes physical completion.
		for _, s := range sides {
			if s != nil {
				if err := s.interruptPhysical(); err != nil {
					p.owner.mu.Lock()
					p.err = errors.Join(p.err, err)
					p.interruptErr = errors.Join(p.interruptErr, err)
					p.owner.mu.Unlock()
				}
			}
		}
		// Both original sides are already interrupted. Their independent lower
		// closes must progress together within their existing cleanup bounds;
		// a held first Close cannot consume the opposite owner's horizon.
		// The pair retains all resources and errors until BOTH actually join.
		var joins sync.WaitGroup
		for _, s := range sides {
			if s != nil {
				joins.Go(s.interrupt)
			}
		}
		joins.Wait()
	})
}

func (p *joinPair) sealLocked(cause error) {
	if p.sealed {
		return
	}
	p.sealed = true
	p.err = cause
	for _, side := range p.sides {
		if side != nil {
			side.sealLimits()
			if side.cancelRefill != nil {
				side.cancelRefill()
			}
		}
	}
	close(p.stopped)
}

func (p *joinPair) run() {
	defer func() {
		p.stop(nil)
		p.owner.mu.Lock()
		physical := p.interruptErr
		for _, s := range p.sides {
			if s != nil {
				s.releaseResults()
				physical = errors.Join(physical, s.physicalErr, s.closeErr)
			}
		}
		p.err = errors.Join(p.err, physical)
		delete(p.owner.entries, p.secret)
		clear(p.secret[:])
		clear(p.context[:])
		clear(p.profile[:])
		p.owner.mu.Unlock()
		if p.owner.record != nil {
			p.owner.record(physical)
		}
		close(p.joined)
	}()
	p.owner.mu.Lock()
	setup := p.setup
	p.owner.mu.Unlock()
	timer := time.NewTimer(time.Until(setup))
	defer timer.Stop()
	select {
	case <-p.matched:
	case <-p.stopped:
		return
	case <-timer.C:
		p.stop(context.DeadlineExceeded)
		return
	}
	p.owner.mu.Lock()
	sides, setup := p.sides, p.setup
	if !sides[0].limited() {
		sides[0].credit = sides[1].request.ReceiveCredit
		sides[1].credit = sides[0].request.ReceiveCredit
	}
	p.owner.mu.Unlock()
	p.runResults(sides, setup, timer)
}

func (p *joinPair) runCreditResults(sides [2]*joinSide, setup time.Time, timer *time.Timer) {
	completed := make(chan error, 2)
	for _, s := range sides {
		go func() {
			err := s.deadline(setup, false)
			if err == nil {
				err = s.current()
			}
			if err == nil {
				body, encodeErr := ardp.EncodeJoinResult(s.request.Nonce, ardp.JoinResult{
					SendCredit: s.credit, ReceiveCredit: s.request.ReceiveCredit,
				})
				err = encodeErr
				if err == nil {
					err = s.writeFrame(ardp.Frame{Kind: ardp.KindResult, Lane: 1, Body: body})
				}
				clear(body)
			}
			if err == nil {
				err = s.current()
			}
			completed <- err
		}()
	}
	for remaining := 2; remaining > 0; {
		select {
		case err := <-completed:
			remaining--
			if err != nil {
				p.stop(err)
			}
		case <-p.stopped:
			p.stop(nil)
			for ; remaining > 0; remaining-- {
				<-completed
			}
		case <-timer.C:
			p.stop(context.DeadlineExceeded)
		}
	}
	timer.Stop()
	p.owner.mu.Lock()
	sealed := p.sealed
	p.owner.mu.Unlock()
	if sealed {
		return
	}
	for _, s := range sides {
		if err := s.deadline(s.hello.Deadline, false); err != nil {
			p.stop(err)
			return
		}
	}
	// No data reader exists until both actual result writes have returned.
	p.relay(sides)
}
