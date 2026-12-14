package join

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
)

// joinClaim is the acquisition's exact borrowed-generation contract. Production
// claims are issued only by Prefix; tests may supply refusal/retirement controls,
// never a successful role opening or authority observation.
type joinClaim interface {
	CheckLocal() error
	CheckOriginal() error
	WaitRetirement(context.Context)
	CheckRecipient(network.RetainedDuty, time.Time) error
	OpenChannel(context.Context, context.Context, network.RetainedDuty, time.Time, time.Time, time.Time) (*prefix.JoinChannel, uint8, error)
	Publish(context.Context, context.Context, context.Context, func(func() error) error) error
	ReturnJoined()
}

// Acquisition retains the original physical Source opening, and for a
// Publisher also the exact Responder. It cannot resolve a replacement. Local
// acquisition is not Network or Service authority; Join rechecks real owners
// before and after every admission and handoff boundary.
type Acquisition struct {
	self              *Acquisition
	borrows           joinClaim
	caller, ctx       context.Context
	cancel            context.CancelFunc
	mu                sync.Mutex
	closed, attempted bool
	opening           chan struct{}
	watchDone         chan struct{}
	stream            *Joined
	completion        func(error) // immutable original owner's joined notification
	once              sync.Once
	setupRetirement   error // stored before opening closes; guarded by mu
	setupCleanup      error
	result            error
	cleanup           error
	done              chan struct{}
}

// AcquireSourceJoin retains one exact Source for a single JOIN attempt.
func AcquireSourceJoin(ctx context.Context, p *prefix.Prefix) (*Acquisition, error) {
	return acquireJoin(ctx, p, false)
}

// AcquireResponderJoin retains the Responder and its immutable original Source.
// prefix.Prefix resolves that binding; the caller cannot supply a replacement Source.
func AcquireResponderJoin(ctx context.Context, p *prefix.Prefix) (*Acquisition, error) {
	return acquireJoin(ctx, p, true)
}

// AcquireScopedResponderJoin consumes an exact handle from the original
// retained role scope. The resulting acquisition never follows a later prefix.
func AcquireScopedResponderJoin(ctx context.Context, h *prefix.ResponderHandle) (*Acquisition, error) {
	if h == nil {
		return nil, errors.New("scoped Responder handle absent")
	}
	return startAcquisition(ctx, func(stop func(), join func() error) (joinClaim, error) {
		return h.BorrowJoin(ctx, stop, join)
	})
}

// AcquireScopedSourceJoin retains the one exact original Source generation.
func AcquireScopedSourceJoin(ctx context.Context, h *prefix.SourceHandle) (*Acquisition, error) {
	if h == nil {
		return nil, errors.New("scoped Source handle absent")
	}
	return startAcquisition(ctx, func(stop func(), join func() error) (joinClaim, error) {
		return h.BorrowJoin(ctx, stop, join)
	})
}

func acquireJoin(ctx context.Context, p *prefix.Prefix, responder bool) (*Acquisition, error) {
	if p == nil {
		return nil, errors.New("route JOIN original roles unavailable")
	}
	return startAcquisition(ctx, func(stop func(), join func() error) (joinClaim, error) {
		if responder {
			return p.BorrowResponderJoin(ctx, stop, join)
		}
		return p.BorrowSourceJoin(ctx, stop, join)
	})
}

// startAcquisition binds the original caller before obtaining its exact claim.
// Source and Responder use the same acquisition lifetime and physical join.
func startAcquisition(ctx context.Context, borrow func(func(), func() error) (joinClaim, error)) (*Acquisition, error) {
	if ctx == nil || ctx.Err() != nil || borrow == nil {
		return nil, errors.New("route JOIN original roles unavailable")
	}
	child, cancel := context.WithCancel(ctx)
	if err := errors.Join(ctx.Err(), child.Err()); err != nil {
		cancel()
		return nil, err
	}
	a := &Acquisition{caller: ctx, ctx: child, cancel: cancel, watchDone: make(chan struct{}), done: make(chan struct{})}
	a.self = a
	claim, err := borrow(a.stop, func() error {
		// Prefix joins this original borrower but owns no JOIN work outcome.
		// Its cleanup accounting receives only the physically joined failures;
		// a.Close still retains the complete original result for JOIN callers.
		_ = a.Close()
		cleanup, complete := a.CleanupResult()
		if !complete {
			return errors.New("original JOIN borrower cleanup did not join")
		}
		return cleanup
	})
	if err != nil {
		cancel()
		return nil, err
	}
	a.borrows = claim
	go func() {
		defer close(a.watchDone)
		claim.WaitRetirement(child)
		cancel()
	}()
	return a, nil
}

func (a *Acquisition) current() error {
	if err := a.checkLocal(); err != nil {
		return err
	}
	if err := a.originalCurrent(); err != nil {
		return err
	}
	return a.checkLocal()
}

// checkLocal grants no authority. It fences full observations with the exact
// acquisition, original callers and borrowed physical generations.
func (a *Acquisition) checkLocal() error {
	if a == nil || a.self != a || a.caller == nil || a.ctx == nil || a.borrows == nil {
		return errors.New("route JOIN acquisition absent")
	}
	if err := errors.Join(a.caller.Err(), a.ctx.Err()); err != nil {
		return err
	}
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		// stop seals the original acquisition before it interrupts its lane
		// and cancels this context. A reader may observe that seal in the
		// interval between those effects; retain the same local cancellation
		// without waiting under a caller's locks or hiding an original cause.
		return errors.Join(net.ErrClosed, context.Canceled, a.caller.Err(), a.ctx.Err())
	}
	if err := a.borrows.CheckLocal(); err != nil {
		return err
	}
	return errors.Join(a.caller.Err(), a.ctx.Err())
}

// Terminal cleanup still obeys the original caller and physical generations
// after local admission seals.
func (a *Acquisition) originalCurrent() error {
	if a == nil || a.self != a || a.borrows == nil {
		return errors.New("route JOIN original acquisition absent")
	}
	if err := a.borrows.CheckOriginal(); err != nil {
		return err
	}
	return a.caller.Err()
}

func (a *Acquisition) stop() {
	a.mu.Lock()
	a.closed = true
	stream := a.stream
	a.mu.Unlock()
	if stream != nil {
		stream.seal()
	}
	a.cancel()
}

// Publication and synchronous prefix.Prefix.Seal share the original role locks. An
// acquisition lock alone cannot prevent a prefix from sealing before a delayed
// stream is assigned. No observation or physical I/O runs inside this commit.
func (a *Acquisition) publish(ctx context.Context, stream *Joined) error {
	if a == nil || a.self != a {
		return errors.New("route JOIN original acquisition absent")
	}
	return a.borrows.Publish(ctx, a.caller, a.ctx, func(checkOriginal func() error) error {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.closed || ctx.Err() != nil || a.caller.Err() != nil || a.ctx.Err() != nil {
			return errors.Join(net.ErrClosed, ctx.Err(), a.caller.Err(), a.ctx.Err())
		}
		if err := checkOriginal(); err != nil {
			return err
		}
		a.stream = stream
		return nil
	})
}

// Close seals the acquisition synchronously, interrupts opening/stream I/O,
// joins them, then returns both original borrows. Repeated calls retain one
// terminal result. prefix.Prefix retirement uses this same join, never a timeout.
func (a *Acquisition) Close() error {
	if a == nil {
		return nil
	}
	if a.self != a {
		return errors.New("route JOIN original acquisition absent")
	}
	a.once.Do(func() {
		a.stop()
		a.mu.Lock()
		opening := a.opening
		a.mu.Unlock()
		if opening != nil {
			<-opening
		}
		<-a.watchDone
		a.mu.Lock()
		a.result = a.setupRetirement
		a.cleanup = a.setupCleanup
		a.mu.Unlock()
		if a.stream != nil {
			a.result = errors.Join(a.result, a.stream.closePhysical())
			a.cleanup = errors.Join(a.cleanup, a.stream.cleanup)
		}
		a.borrows.ReturnJoined()
		a.mu.Lock()
		completion := a.completion
		a.mu.Unlock()
		if completion != nil {
			completion(a.result)
		}
		if a.done != nil {
			close(a.done)
		}
	})
	return a.result
}

// CleanupResult retains the actual joined physical failures independently of
// the attempt's refusal/EOF. Completion requires original borrower return and
// all actors, never just cancellation or a waiting timeout.
func (a *Acquisition) CleanupResult() (error, bool) {
	if a == nil || a.self != a || a.done == nil {
		return nil, false
	}
	select {
	case <-a.done:
		return a.cleanup, true
	default:
		return nil, false
	}
}
