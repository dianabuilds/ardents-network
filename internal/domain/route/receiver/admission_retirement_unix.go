//go:build linux || darwin

package receiver

import (
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/introduction"
	"github.com/dianabuilds/ardents-network/internal/domain/route/join/pairing"
)

// admissionRetirement retains capacity even when receiving Admission refuses
// after reservation or spend. Admission can request rollback synchronously;
// the Route owner completes it only after its physical borrowers have joined.
type admissionRetirement struct {
	mu                sync.Mutex
	joined            bool
	returns           []*reservationReturn
	current, retiring paidCoverage
	returnErr         error
	registry          *introduction.Registry
	registration      *introduction.Capacity
	joinQueues        *framing.Budget
	join              *pairing.Capacity
	forwarding        *framing.ForwardingReceive
	issuerTerminal    func() error
}

// HoldIssuerReservation keeps the separately owned, original termination
// share until CLOSE joins. Work returns once payload I/O is joined, while
// Admission still receives only its original one-shot release callback.
func (c Channel) HoldIssuerReservation(work, terminal func() error) (func() error, error) {
	returnBoth := func() (err error) {
		if work != nil {
			err = work()
		}
		if terminal != nil {
			err = errors.Join(err, terminal())
		}
		return err
	}
	if !c.Hello.Purpose.AdmissionService() || c.capacity == nil || work == nil || terminal == nil {
		release, err := c.HoldReservation(returnBoth)
		return release, errors.Join(err, errors.New("route Issuer termination capacity unavailable"))
	}
	c.capacity.mu.Lock()
	if c.capacity.issuerTerminal != nil {
		c.capacity.mu.Unlock()
		release, err := c.HoldReservation(returnBoth)
		return release, errors.Join(err, errors.New("route Issuer termination capacity already held"))
	}
	c.capacity.issuerTerminal = terminal
	c.capacity.mu.Unlock()
	return c.HoldReservation(work)
}

type reservationReturn struct {
	owner     *admissionRetirement
	release   func() error
	requested bool
	once      sync.Once
	err       error
}

// RefuseReservation keeps a request refusal local while identifying a failed
// return of capacity that the request never transferred to its channel.
func RefuseReservation(cause, returnErr error) error {
	if returnErr == nil {
		return cause
	}
	return errors.Join(cause, &reservationReturnFailure{returnErr})
}

type reservationReturnFailure struct{ error }

func (e *reservationReturnFailure) Unwrap() error { return e.error }

func (r *Receiver) recordReservationReturn(err error) {
	var failed *reservationReturnFailure
	if errors.As(err, &failed) {
		r.record(failed.error)
	}
}

// HoldReservation gives receiving Admission an exactly-once release callback
// while retaining its physical capacity with this authenticated Route channel.
// Composition must use it for every Hosting reservation returned to Accept.
func (c Channel) HoldReservation(release func() error) (func() error, error) {
	if c.capacity == nil || release == nil {
		return release, errors.New("route capacity lifetime absent")
	}
	r := &reservationReturn{owner: c.capacity, release: release}
	c.capacity.mu.Lock()
	defer c.capacity.mu.Unlock()
	c.capacity.returns = append(c.capacity.returns, r)
	if c.Hello.Purpose.AdmissionService() && c.capacity.issuerTerminal == nil {
		return r.request, errors.New("route Issuer termination capacity unavailable")
	}
	if c.Hello.Purpose == ardp.PurposeDataJoin {
		if c.capacity.join != nil {
			return r.request, errors.New("route JOIN capacity already held")
		}
		position, err := pairing.ReserveCapacity(c.capacity.joinQueues)
		if err != nil {
			return r.request, err
		}
		c.capacity.join = position
		r.release = func() error { position.Release(); return release() }
	}
	if c.Hello.Purpose == ardp.PurposeIntroduction && c.capacity.registry != nil {
		if c.capacity.registration != nil {
			return r.request, errors.New("route registration capacity already held")
		}
		position, err := c.capacity.registry.Reserve(time.Now())
		if err != nil {
			return r.request, err
		}
		c.capacity.registration = position
		r.release = func() error { position.Release(); return release() }
	}
	return r.request, nil
}

// paidCoverage owns only the physical traffic of a paid interval. Lane
// storage, JOIN position and lookup membership belong to the whole channel.
type paidCoverage struct {
	work, addition func() error
}

func (p paidCoverage) release() (err error) {
	if p.addition != nil {
		err = p.addition()
	}
	if p.work != nil {
		err = errors.Join(err, p.work())
	}
	return err
}

// HoldForwardReservation separates lifetime registration from the first
// paid generation. Admission rollback still waits for physical channel join.
func (c Channel) HoldForwardReservation(detach, release func() error) (func() error, error) {
	if c.capacity == nil || release == nil || detach == nil || (c.Hello.Purpose != ardp.PurposeForwarding && c.Hello.Purpose != ardp.PurposeDataJoin) {
		return func() error { return (paidCoverage{work: release, addition: detach}).release() }, errors.New("invalid paid channel reservation")
	}
	undo, err := c.HoldReservation(detach)
	if err != nil {
		return func() error { return errors.Join(undo(), release()) }, err
	}
	c.capacity.mu.Lock()
	defer c.capacity.mu.Unlock()
	if c.capacity.current.work != nil || c.capacity.joined {
		return func() error { return errors.Join(undo(), release()) }, errors.New("paid channel is already held or retired")
	}
	c.capacity.current.work = release
	return undo, nil
}

// CheckRefillCapacity runs before reservation or spend. Only the serialized
// receiver may stage one new generation after joining its predecessor.
func (c Channel) CheckRefillCapacity() error {
	if c.capacity == nil {
		return errors.New("route refill capacity lifetime absent")
	}
	c.capacity.mu.Lock()
	defer c.capacity.mu.Unlock()
	return c.checkPaymentLocked()
}

func (c Channel) checkPaymentLocked() error {
	o := c.capacity
	if o.joined || o.returnErr != nil || o.retiring.work != nil || o.retiring.addition != nil || len(o.returns) == 0 ||
		!(c.Hello.Purpose == ardp.PurposeForwarding || c.Hello.Purpose == ardp.PurposeDataJoin && o.join != nil) {
		return errors.New("route refill requires live coverage and a free successor position")
	}
	return nil
}

// HoldRefillReservation takes an accepted independent time generation or a
// byte addition against the existing termination. No output has used it yet.
func (c Channel) HoldRefillReservation(release func() error, replacesTime bool) error {
	if c.capacity == nil || release == nil {
		return errors.New("missing refill reservation")
	}
	o := c.capacity
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := c.checkPaymentLocked(); err != nil {
		return err
	}
	if o.current.work == nil {
		return errors.New("missing paid predecessor")
	}
	if replacesTime {
		o.retiring, o.current = o.current, paidCoverage{work: release}
	} else {
		o.retiring.addition, o.current.addition = o.current.addition, release
	}
	return nil
}

// A new, distinct request has been read in full by the same sole reader.
// The previous control worker completed its serialized physical reply before
// this worker could start. Thus earlier writes and the last overlapping read
// have joined. An in-flight repeat never reaches this point.
func (o *admissionRetirement) joinPrevious() error {
	o.mu.Lock()
	prior, err := o.retiring, o.returnErr
	o.mu.Unlock()
	if err != nil {
		return err
	}
	err = prior.release()
	o.mu.Lock()
	o.retiring = paidCoverage{}
	o.returnErr = err
	o.mu.Unlock()
	return err
}

func (r *reservationReturn) request() error {
	r.owner.mu.Lock()
	r.requested = true
	joined := r.owner.joined
	r.owner.mu.Unlock()
	if joined {
		r.once.Do(func() { r.err = r.release() })
		return r.err
	}
	return nil
}

func (o *admissionRetirement) finish() error {
	defer o.forwarding.Release()
	o.mu.Lock()
	o.joined = true
	var pending []*reservationReturn
	// Additional reservations borrow the original termination coverage.
	// Return them first, after physical join, before their original owner.
	for i := len(o.returns) - 1; i >= 0; i-- {
		r := o.returns[i]
		if r.requested {
			pending = append(pending, r)
		}
	}
	retiring, current := o.retiring, o.current
	o.retiring, o.current = paidCoverage{}, paidCoverage{}
	err := o.returnErr
	o.mu.Unlock()
	err = errors.Join(err, retiring.release(), current.release())
	o.mu.Lock()
	o.returnErr = err
	o.mu.Unlock()
	for _, r := range pending {
		err = errors.Join(err, r.request())
	}
	return err
}
