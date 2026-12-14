package prefix

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/bootstrap"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	rolequic "github.com/dianabuilds/ardents-network/internal/domain/route/transport/quic"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

// Config retains the selected leg and absolute bounds. Present performs
// genuine Stock presentation. Release returns the local Hosting reservation
// only after this owner has joined the complete physical tree.
type Config struct {
	Leg            selection.Leg
	Current        func() (network.RuntimeView, error)
	Observer       *NetworkObserver
	NetworkWitness state.RuntimeWitness
	Present        role.Presentation
	// PresentParentRefill optionally presents on this exact live Prefix.
	// Initial opens and terminal roles continue to use Present.
	PresentParentRefill func(context.Context, ardp.Hello, *Prefix) ([]byte, error)
	// PresentTransfer funds only a parent or JOIN side of an already joined stream.
	PresentTransfer func(context.Context, ardp.Hello, *Prefix) ([]byte, error)
	Deadline        time.Time
	ForwardInterval time.Duration
	Release         func() error
	HoldRefill      func(context.Context, uint64) (RefillHold, error)
}

// NetworkObserver binds the same observation operation, including its
// original caller checks, to sibling legs prepared by one owner.
type NetworkObserver struct {
	current func() (network.RuntimeView, error)
}

func NewNetworkObserver(current func() (network.RuntimeView, error)) *NetworkObserver {
	return &NetworkObserver{current: current}
}

// Prefix is a bounded Entry/Interior transport. It carries no Service data or
// fake terminal workload. Its accepted result means both exact roles admitted
// fresh authenticated channels; Close retains one joined terminal result.
type Prefix struct {
	fundingTurn                   chan struct{} // lifetimeMu initializes the shared original-parent funding turn.
	self                          *Prefix
	bootstrap                     bool
	queues                        *framing.Budget
	entry, interior               *framing.Session
	entryHello, interiorHello     ardp.Hello
	entryBinding, interiorBinding [32]byte
	refills                       map[*prefixRefill]struct{}
	activeRefill, pendingRefill   RefillHold
	child                         *framing.Lane
	ctx                           context.Context
	caller                        context.Context
	cancel                        context.CancelFunc
	done                          chan struct{}
	closing                       chan struct{}
	once                          sync.Once
	sealOnce                      sync.Once
	err                           error
	cleanupErr                    error
	cleanupJoined                 atomic.Bool
	release                       func() error
	config                        Config
	lifetimeMu                    sync.Mutex
	borrows                       map[*Borrow]struct{}
	setups                        map[*prefixOpening]struct{}
	openings                      sync.WaitGroup
	activity                      chan struct{}
	source                        *Prefix
	responders                    map[*Prefix]struct{}
	stopSource                    func() bool
	sourceStopped                 chan struct{}
	openingConn                   net.Conn
	openingErr                    error
	observation                   *prefixObservation
}

// prefixObservation schedules background supervision after the last complete
// check of this same physical leg. It retains no authority or observation value:
// every effect still invokes its full observer independently.
type prefixObservation struct {
	mu sync.Mutex
	at time.Time
}

func (o *prefixObservation) check(observe func() error) error {
	if err := observe(); err != nil {
		return err
	}
	o.completed()
	return nil
}

func (o *prefixObservation) completed() {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.at = time.Now()
	o.mu.Unlock()
}

func (o *prefixObservation) delay() time.Duration {
	if o == nil {
		return 0
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return time.Until(o.at.Add(100 * time.Millisecond))
}

// A failed opening can be retried only if its original physical retirement was
// clean. Preserve that provenance without changing either error's identity.
type prefixOpeningFailure struct {
	operation, terminal, physical error
}

func (e *prefixOpeningFailure) Error() string   { return errors.Join(e.operation, e.terminal).Error() }
func (e *prefixOpeningFailure) Unwrap() []error { return []error{e.operation, e.terminal} }

func Open(ctx context.Context, config Config) (_ *Prefix, result error) {
	return openPrefix(ctx, ctx, config, nil, false)
}

// OpenDuringSetup fences a cancellable opening before transferring the new
// physical Prefix into the exact original caller's lifetime.
func OpenDuringSetup(caller, setup context.Context, config Config) (*Prefix, error) {
	return openPrefix(caller, setup, config, nil, false)
}

// OpenResponder retains the actual Source generation before any physical
// opening. The resulting Responder cannot acquire JOIN using another Source.
func OpenResponder(ctx context.Context, source *Prefix, config Config) (*Prefix, error) {
	if source == nil || source.bootstrap || source.config.Leg.EntryMember.RoleDomain != 1 || config.Leg.EntryMember.RoleDomain != 3 {
		return nil, errors.New("route Responder original Source unavailable")
	}
	return openPrefix(ctx, ctx, config, source, false)
}

func openPrefix(ctx, setup context.Context, config Config, source *Prefix, bootstrapMode bool) (_ *Prefix, result error) {
	if config.Observer != nil {
		config.Current = config.Observer.current
	}
	lifetime := admission.ForwardClass.Lifetime()
	if bootstrapMode {
		lifetime = bootstrap.Lifetime
	}
	if ctx == nil || setup == nil || config.Current == nil || !bootstrapMode && config.Present == nil || config.Release == nil || config.Deadline.IsZero() || config.Deadline != config.Deadline.UTC().Truncate(time.Second) ||
		!time.Now().Before(config.Deadline) || config.Deadline.After(config.Leg.NotAfter) || config.Deadline.After(time.Now().Add(lifetime)) || bootstrapMode && (source != nil || config.Leg.EntryMember.RoleDomain != 1 || config.Present != nil) {
		return nil, errors.New("route prefix composition or deadline invalid")
	}
	if err := errors.Join(ctx.Err(), setup.Err()); err != nil {
		return nil, err
	}
	childContext, cancel := context.WithDeadline(ctx, config.Deadline)
	setupDone := make(chan struct{})
	stopSetupContext := context.AfterFunc(setup, func() { defer close(setupDone); cancel() })
	var stopOpeningOnce sync.Once
	stopOpening := func() {
		stopOpeningOnce.Do(func() {
			if !stopSetupContext() {
				<-setupDone
			}
		})
	}
	defer stopOpening()
	if source != nil {
		opening, err := source.beginOpening(cancel)
		if err != nil {
			cancel()
			return nil, err
		}
		defer opening.finish()
		observe := config.Current
		shared := config.Observer != nil && config.Observer == source.config.Observer &&
			config.NetworkWitness.SameOriginal(source.config.NetworkWitness)
		config.Current = func() (network.RuntimeView, error) {
			if err := errors.Join(source.caller.Err(), source.ctx.Err()); err != nil {
				return network.RuntimeView{}, err
			}
			view, err := observe()
			if err != nil {
				return network.RuntimeView{}, errors.Join(err, source.caller.Err(), source.ctx.Err())
			}
			// The same original observer can check both legs before this
			// effect. Separately bound observers still each observe.
			if shared {
				err = errors.Join(source.originalCurrent(&view),
					source.config.NetworkWitness.CheckCommit(source.config.Leg.Profile),
					config.NetworkWitness.CheckCommit(config.Leg.Profile))
			} else {
				err = source.originalCurrent(nil)
			}
			if err != nil {
				return network.RuntimeView{}, err
			}
			return view, nil
		}
	}
	observation := &prefixObservation{}
	observe := func() error {
		if err := errors.Join(ctx.Err(), childContext.Err()); err != nil {
			return err
		}
		v, err := config.Current()
		if err != nil {
			return err
		}
		// An observation may finish after the original caller was revoked.
		// Derived cancellation callbacks need not have run at this boundary.
		return errors.Join(config.Leg.Check(v, time.Now()), ctx.Err(), childContext.Err())
	}
	check := func() error { return observation.check(observe) }
	if err := check(); err != nil {
		cancel()
		return nil, err
	}
	p := &Prefix{bootstrap: bootstrapMode, ctx: childContext, caller: ctx, cancel: cancel, done: make(chan struct{}), closing: make(chan struct{}), release: config.Release, config: config, activity: make(chan struct{}, 1), source: source, observation: observation}
	p.self = p
	if source != nil {
		p.sourceStopped = make(chan struct{})
		p.stopSource = context.AfterFunc(source.ctx, func() { defer close(p.sourceStopped); cancel() })
	}
	// The local reservation transfers at this point, including failed setup.
	defer func() {
		if result != nil {
			if terminal := p.closeOpening(); terminal != nil {
				result = &prefixOpeningFailure{operation: result, terminal: terminal, physical: p.cleanupErr}
			}
		}
	}()
	if d := config.ForwardInterval; d != 0 && (bootstrapMode || config.PresentTransfer == nil || config.HoldRefill == nil || d < 2*time.Second || d%time.Second != 0 || d > admission.ForwardClass.Lifetime()) {
		return nil, errors.New("unsupported Forward payment interval")
	}
	queueBytes, allowance := uint64(4<<20), admission.ForwardClass.ByteLimit()-role.AdmissionWireBytes
	if bootstrapMode {
		queueBytes, allowance = 256<<10, bootstrap.LaneBytes-(3*ardp.HeaderSize+209+1+5)
	}
	queues := framing.NewBudget(queueBytes)
	p.queues = queues
	entryControl, err := queues.HoldControl()
	if err != nil {
		return nil, err
	}
	interiorControl, err := queues.HoldControl()
	if err != nil {
		entryControl()
		return nil, err
	}
	var entryReceive, interiorReceive *framing.ForwardingReceive
	p.release = func() error {
		entryReceive.Release()
		interiorReceive.Release()
		entryControl()
		interiorControl()
		return config.Release()
	}
	if !bootstrapMode {
		entryReceive, err = queues.ReserveForwardingReceive()
		if err != nil {
			return nil, err
		}
		interiorReceive, err = queues.ReserveForwardingReceive()
		if err != nil {
			return nil, err
		}
		allowance = admission.ForwardClass.ByteLimit() - role.ForwardingAdmissionWireBytes
	}
	a := role.Authority{Current: config.Current, Duty: config.Leg.Entry, Profile: config.Leg.Profile}
	m, err := a.Member()
	if err != nil {
		return nil, err
	}
	request := transport.ClosedRoleCarrierRequest{CarrierProfile: transport.CarrierProfile(m.CarrierProfile), Endpoint: m.Endpoint, ExpectedServer: m.PublicKey, Deadline: framing.MinDeadline(config.Deadline, time.Now().Add(10*time.Second))}
	if err := transport.ValidateRoleRequest(childContext, request); err != nil {
		return nil, err
	}
	var conn net.Conn
	switch request.CarrierProfile {
	case transport.ClosedCarrierTCP:
		conn, err = roletls.OpenEndpoint(childContext, request)
	case transport.ClosedCarrierQUIC:
		conn, err = rolequic.OpenEndpoint(childContext, request)
	default:
		err = errors.New("closed role carrier profile is unsupported")
	}
	if err != nil {
		return nil, err
	}
	conn = transport.Retain(conn)
	p.openingConn = conn
	// Cancellation interrupts setup even before a session reader exists.
	// On refusal the deferred cleanup joins the interrupter before closing
	// openingConn, so an owned Close cannot race the interrupter's deadline.
	stopSetup := interruptPrefixOpening(childContext, conn)
	defer func() { p.openingErr = stopSetup() }()
	if err := conn.SetDeadline(framing.MinDeadline(config.Deadline, time.Now().Add(10*time.Second))); err != nil {
		return nil, err
	}
	h, err := a.FreshHello(config.Deadline, ardp.PurposeForwarding, false)
	h.FirstUntil = p.firstPayment(h.Deadline)
	if err == nil {
		err = presentForwardingParent(childContext, ctx, conn, a, h, config.Present, entryReceive)
	}
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(config.Deadline); err != nil {
		return nil, err
	}
	// Transfer interruption to the Entry reader before starting it. Both
	// setup and Entry still use the same cancellable child context.
	if err := errors.Join(stopSetup(), setup.Err(), ctx.Err(), childContext.Err()); err != nil {
		return nil, err
	}
	if config.PresentTransfer != nil {
		p.entryBinding, err = role.Binding(conn, h)
		if err != nil {
			return nil, err
		}
	}
	p.entry = framing.Prepare(childContext, conn, config.Deadline, allowance-h.PaymentBytes(), check, false, queues, framing.Handlers{RenewableForward: !h.FirstUntil.IsZero(), FirstUntil: h.FirstUntil})
	if entryReceive != nil {
		if err := p.entry.UseForwardingReceive(entryReceive); err != nil {
			return nil, err
		}
	}
	p.entry.Start()
	p.entryHello = h
	p.openingConn = nil
	opened := ardp.Open{RecipientNodeID: config.Leg.InteriorMember.NodeID, RecipientDutyGeneration: config.Leg.InteriorMember.DutyGeneration, Purpose: 7, Deadline: config.Deadline}
	p.child, err = p.entry.Open(childContext, ctx, ardp.EncodeOpen(opened, false))
	if err != nil {
		return nil, err
	}
	a = role.Authority{Current: config.Current, Duty: config.Leg.Interior, Profile: config.Leg.Profile}
	m, err = a.Member()
	if err != nil {
		return nil, err
	}
	secured, err := roletls.OpenRole(childContext, p.child, m.PublicKey, framing.MinDeadline(config.Deadline, time.Now().Add(10*time.Second)))
	if err != nil {
		return nil, err
	}
	h, err = a.FreshHello(config.Deadline, ardp.PurposeForwarding, false)
	h.FirstUntil = p.entryHello.FirstUntil
	if err == nil {
		err = presentForwardingParent(childContext, ctx, secured, a, h, config.Present, interiorReceive)
	}
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	if err := childContext.Err(); err != nil {
		return nil, err
	}
	if err := secured.SetDeadline(config.Deadline); err != nil {
		return nil, err
	}
	if config.PresentTransfer != nil {
		p.interiorBinding, err = role.Binding(secured, h)
		if err != nil {
			return nil, err
		}
	}
	p.interior = framing.Prepare(childContext, transport.Retain(secured), config.Deadline, allowance-h.PaymentBytes(), check, false, queues, framing.Handlers{RenewableForward: !h.FirstUntil.IsZero(), FirstUntil: h.FirstUntil})
	if interiorReceive != nil {
		if err := p.interior.UseForwardingReceive(interiorReceive); err != nil {
			return nil, err
		}
	}
	p.interior.Start()
	p.interiorHello = h
	if err := check(); err != nil {
		return nil, err
	}
	if err := childContext.Err(); err != nil {
		return nil, err
	}
	// The setup caller must relinquish cancellation before publication;
	// the original operation owns the transferred prefix's lifetime.
	stopOpening()
	if err := errors.Join(setup.Err(), ctx.Err(), childContext.Err()); err != nil {
		return nil, err
	}
	if source != nil {
		source.lifetimeMu.Lock()
		defer source.lifetimeMu.Unlock()
		if err := errors.Join(source.localCurrent(), ctx.Err(), childContext.Err()); err != nil {
			return nil, err
		}
		if source.responders == nil {
			source.responders = make(map[*Prefix]struct{})
		}
		source.responders[p] = struct{}{}
	}
	go p.watch(check, nil)
	return p, nil
}

func (p *Prefix) watch(check func() error, idleEvents <-chan time.Time) {
	defer close(p.done)
	idle := time.NewTimer(120 * time.Second)
	defer idle.Stop()
	if idleEvents == nil {
		idleEvents = idle.C
	}
	// A fresh observation may itself outlast the polling interval. Do not
	// queue an overdue observation immediately behind it and monopolize the
	// original observer needed by effect/post-I/O checks. Those checks remain
	// independent; this timer provides periodic physical-lifetime supervision.
	observation := time.NewTimer(100 * time.Millisecond)
	defer observation.Stop()
	for {
		select {
		case <-p.activity:
			idle.Reset(120 * time.Second)
		case <-idleEvents:
			p.lifetimeMu.Lock()
			busy := len(p.setups) != 0 || len(p.refills) != 0
			for borrow := range p.borrows {
				busy = busy || borrow.active()
			}
			if busy {
				p.lifetimeMu.Unlock()
				idle.Reset(120 * time.Second)
				continue
			}
			// Idle expiration revokes readiness; the composing owner then
			// joins this generation, including its dependent Responder,
			// before returning capacity. Keep original parents live for
			// bounded terminal output and retain actual cleanup failures.
			p.sealLocked()
			p.lifetimeMu.Unlock()
			p.once.Do(func() { p.err = p.closeOpening() })
			return
		case <-p.ctx.Done():
			select {
			case <-p.closing:
				return
			default:
			}
			p.interior.Retire(p.ctx.Err())
			p.entry.Retire(p.ctx.Err())
			return
		case <-p.entry.Done():
			// Close already sealed this generation and owns ordered parent
			// retirement. Its first reader joining must not cancel the
			// other original parent before that owner's clean Retire.
			select {
			case <-p.closing:
				return
			default:
			}
			p.cancel()
			return
		case <-p.interior.Done():
			select {
			case <-p.closing:
				return
			default:
			}
			p.cancel()
			return
		case <-observation.C:
			// Entry/Interior effect checks use this same complete leg observer.
			// A recent completion satisfies only periodic supervision; it never
			// bypasses another effect's checks or extends an operation deadline.
			if delay := p.observation.delay(); delay > 0 {
				observation.Reset(delay)
				continue
			}
			if err := check(); err != nil {
				p.entry.Retire(err)
				p.cancel()
				return
			}
			observation.Reset(100 * time.Millisecond)
		}
	}
}

func (p *Prefix) closeOpening() error {
	p.lifetimeMu.Lock()
	for refill := range p.refills {
		refill.cancel()
	}
	responders := make([]*Prefix, 0, len(p.responders))
	for responder := range p.responders {
		responders = append(responders, responder)
		responder.Seal()
	}
	borrows := make([]*Borrow, 0, len(p.borrows))
	for borrow := range p.borrows {
		borrows = append(borrows, borrow)
		borrow.interrupt()
	}
	for opening := range p.setups {
		opening.cancel()
	}
	p.lifetimeMu.Unlock()
	// Terminal borrowers need their still-live framing parents to emit their
	// bounded CLOSE and join. Seal/cancel every terminal acquisition first;
	// only retire the parents after those original borrowers have joined.
	p.openings.Wait()
	joined := p.openingErr
	physical := p.openingErr
	// A Source retains its published dependents as well as setup reservations.
	// Their original authority remains live until their terminal I/O joins.
	for _, responder := range responders {
		joined = errors.Join(joined, responder.Close())
		cleanup, complete := responder.CleanupResult()
		if !complete {
			cleanup = errors.Join(cleanup, errors.New("original Responder physical cleanup did not join"))
		}
		physical = errors.Join(physical, cleanup)
	}
	if p.openingConn != nil {
		cleanup := p.openingConn.Close()
		joined = errors.Join(joined, cleanup)
		physical = errors.Join(physical, cleanup)
	}
	for _, borrow := range borrows {
		cleanup := borrow.join()
		joined = errors.Join(joined, cleanup)
		physical = errors.Join(physical, cleanup)
	}
	// Retire the inner reader before interrupting its lower framing owner, so
	// our own lower closure cannot become an unexplained inner transport EOF.
	if p.interior != nil {
		if p.interiorHello != (ardp.Hello{}) && p.interior.Live() && p.ctx.Err() == nil && p.caller.Err() == nil {
			// A healthy explicit/idle close completes the original inner role
			// before its lower Carrier is interrupted. Revocation retains the
			// immediate physical retirement path below.
			joined = errors.Join(joined, p.interior.FinishRole())
		}
		p.interior.Retire(nil)
	}
	if p.entry != nil {
		p.entry.Retire(nil)
	}
	p.cancel()
	if p.stopSource != nil && !p.stopSource() {
		<-p.sourceStopped
	}
	if p.interior != nil {
		if err := p.interior.Close(); err != nil {
			joined = errors.Join(joined, fmt.Errorf("prefix Interior: %w", err))
		}
		physical = errors.Join(physical, p.interior.PhysicalFailure())
	}
	if p.entry != nil {
		if err := p.entry.Close(); err != nil {
			joined = errors.Join(joined, fmt.Errorf("prefix Entry: %w", err))
		}
		physical = errors.Join(physical, p.entry.PhysicalFailure())
	}
	if p.release != nil {
		for _, held := range []RefillHold{p.pendingRefill, p.activeRefill} {
			if held != nil {
				cleanup := held.ReturnThroughOriginal()
				joined = errors.Join(joined, cleanup)
				physical = errors.Join(physical, cleanup)
			}
		}
		p.pendingRefill, p.activeRefill = nil, nil
		cleanup := p.release()
		joined = errors.Join(joined, cleanup)
		physical = errors.Join(physical, cleanup)
	}
	if p.source != nil {
		p.source.lifetimeMu.Lock()
		delete(p.source.responders, p)
		p.source.lifetimeMu.Unlock()
	}
	p.cleanupErr = physical
	p.cleanupJoined.Store(true)
	return joined
}

// CleanupResult observes this exact Prefix only after original physical users,
// callbacks, framing and resource returns have joined. Done alone is retired
// readiness, not this receipt. Close retains its full work/authority outcome;
// this separate result cannot turn cancellation into a physical cleanup failure
// or supply accepting authority for another Prefix or operation.
func (p *Prefix) CleanupResult() (error, bool) {
	if p == nil || p.self != p || !p.cleanupJoined.Load() {
		return nil, false
	}
	select {
	case <-p.done:
		return p.cleanupErr, true
	default:
		return nil, false
	}
}

// Done closes when retained readiness retires. It is not a completed physical
// join: the work owner must call Close before releasing its other roots.
func (p *Prefix) Done() <-chan struct{} { return p.done }

// Seal synchronously denies new children and signals every current terminal
// borrower before a composing owner starts joining any sibling prefix.
func (p *Prefix) Seal() {
	if p == nil {
		return
	}
	p.lifetimeMu.Lock()
	defer p.lifetimeMu.Unlock()
	p.sealLocked()
}

func (p *Prefix) sealLocked() {
	p.sealOnce.Do(func() {
		close(p.closing)
		for refill := range p.refills {
			refill.cancel()
		}
		for opening := range p.setups {
			opening.cancel()
		}
		for borrow := range p.borrows {
			borrow.interrupt()
		}
	})
}

func (p *Prefix) Close() error {
	if p == nil {
		return nil
	}
	p.once.Do(func() {
		p.Seal()
		// Explicit Close can join both framing owners before their callbacks
		// record a cancellation already observed by this Prefix lifetime.
		var callerErr error
		if p.caller != nil && p.ctx.Err() != nil {
			callerErr = p.caller.Err()
		}
		p.err = p.closeOpening()
		if p.err == nil {
			p.err = callerErr
		}
	})
	<-p.done
	return p.err
}

// OpeningRetirement extracts only the physical retirement of a failed opening.
// Ordinary setup refusal with clean retirement grants no terminal failure.
func OpeningRetirement(err error) error {
	if failed, ok := errors.AsType[*prefixOpeningFailure](err); ok {
		return failed.physical
	}
	return nil
}
