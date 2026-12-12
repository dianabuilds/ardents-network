package receiving

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/spending"
)

// Observation is supplied by the external authority owner for this exact duty.
type Observation struct {
	Profile       admission.AuthorityFacts
	Receiver      Receiver
	Now, NotAfter time.Time
}

// Owner owns receiver-local spending and verification admission, not physical
// capacity. Closing it joins synchronous admissions but never releases an
// already transferred work reservation.
type Owner struct {
	mu        sync.Mutex
	serial    chan struct{}
	denied    chan struct{}
	users     sync.WaitGroup
	closeOnce sync.Once
	receiver  Receiver
	ledger    *spending.Ledger
	observe   func() (Observation, error)
	gate      VerificationGate
	floor     time.Time
	closed    bool
	closeErr  error
}

func Open(root string, receiver Receiver, observe func() (Observation, error)) (*Owner, error) {
	return openReceiving(root, receiver, observe, spending.Open)
}

// OpenRetained reopens complete original receiving history without creating or
// repairing it. It grants no new root fact, duty, token or physical reservation.
func OpenRetained(root string, receiver Receiver, observe func() (Observation, error)) (*Owner, error) {
	return openReceiving(root, receiver, observe, spending.OpenRetained)
}

func openReceiving(root string, receiver Receiver, observe func() (Observation, error), openSpend func(string, spending.Binding) (*spending.Ledger, error)) (*Owner, error) {
	if observe == nil {
		return nil, errors.New("receiver observer absent")
	}
	o := &Owner{receiver: receiver, observe: observe, serial: make(chan struct{}, 1), denied: make(chan struct{})}
	observation, err := o.current()
	if err != nil {
		return nil, err
	}
	ledger, err := openSpend(root, spending.Binding{NetworkID: receiver.NetworkID, ProfileDigest: receiver.ProfileDigest, ReceiverNodeID: receiver.NodeID, ReceiverDutyGeneration: receiver.DutyGeneration, ShortCohorts: observation.Profile.PermissionSignerKey != [32]byte{}})
	if err != nil {
		return nil, err
	}
	o.ledger = ledger
	return o, nil
}

func (o *Owner) current() (Observation, error) {
	o.mu.Lock()
	closed := o.closed
	o.mu.Unlock()
	if closed {
		return Observation{}, errors.New("receiver closed")
	}
	v, err := o.observe()
	valid := err == nil && v.Receiver == o.receiver && v.Profile.ValidateAt(v.Now) == nil && v.Now.Before(v.NotAfter) &&
		v.Profile.NetworkID == o.receiver.NetworkID && v.Profile.Digest == o.receiver.ProfileDigest && v.Profile.StateGeneration == o.receiver.StateGeneration && v.Profile.StateDigest == o.receiver.StateDigest
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || !valid || v.Now.Before(o.floor) {
		return Observation{}, errors.Join(errors.New("receiver authority unavailable"), err)
	}
	o.floor = v.Now
	if v.Profile.NotAfter.Before(v.NotAfter) {
		v.NotAfter = v.Profile.NotAfter
	}
	return v, nil
}

// begin retains original custody before waiting. The separate serialization
// token orders observations, time floors and irreversible spending without
// holding the local denial mutex over a neighboring owner's I/O. Queued callers
// can leave on cancellation or denial. Close seals admission before joining all
// original users, including callbacks which cannot be interrupted here.
func (o *Owner) begin(ctx context.Context) (func(), error) {
	if cause := context.Cause(o.SpendFailure()); cause != nil {
		return nil, cause
	}
	o.mu.Lock()
	if o.closed || ctx.Err() != nil {
		o.mu.Unlock()
		return nil, errors.Join(errors.New("receiver unavailable"), ctx.Err())
	}
	o.users.Add(1)
	o.mu.Unlock()
	select {
	case o.serial <- struct{}{}:
	case <-ctx.Done():
		o.users.Done()
		return nil, ctx.Err()
	case <-o.denied:
		o.users.Done()
		return nil, errors.New("receiver closed")
	}
	end := func() { <-o.serial; o.users.Done() }
	o.mu.Lock()
	closed := o.closed
	o.mu.Unlock()
	if closed || ctx.Err() != nil {
		end()
		return nil, errors.Join(errors.New("receiver unavailable"), ctx.Err())
	}
	return end, nil
}

// checkAttempt admits the next local step against synchronous retirement.
// A successful check claims that step for this original user; its foreign I/O
// runs without mu and must recheck before any following effect or transfer.
func (o *Owner) checkAttempt(ctx context.Context, prior Grant) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || ctx.Err() != nil || prior.state != nil && prior.state.ended.Load() {
		return errors.Join(errors.New("admission attempt retired"), ctx.Err())
	}
	return nil
}

// Grant transfers the successful capacity reservation to the work owner.
// Copies share one idempotent release. A successor needs a separate redemption.
type Grant struct{ state *grantState }
type grantState struct {
	owner        *Owner
	allowance    Allowance
	hasSuccessor bool // Read and set only by admissions holding owner.serial.
	ended        atomic.Bool
	once         sync.Once
	release      func() error
	err          error
}

func (g Grant) Allowance() Allowance {
	if g.state == nil {
		return Allowance{}
	}
	return g.state.allowance
}
func (g Grant) Release() error {
	if g.state == nil {
		return nil
	}
	s := g.state
	s.once.Do(func() {
		s.ended.Store(true)
		if s.release != nil {
			s.err = s.release()
		}
	})
	return s.err
}

// SpendFailure carries the terminal journal signal for this original duty.
func (o *Owner) SpendFailure() context.Context {
	if o == nil {
		return context.Background()
	}
	return o.ledger.Failure()
}

// Accept verifies a token before capacity or spending effects.
func (o *Owner) Accept(ctx context.Context, class admission.Class, raw []byte, deadline time.Time, reserve func() (func() error, error)) (Grant, error) {
	return o.admit(ctx, class, raw, deadline, Grant{}, 0, ForwardRenewal{}, reserve)
}

// Refill advances one live Grant once and retains its deadline. The physical
// work owner still holds the predecessor reservation until its work joins.
func (o *Owner) Refill(ctx context.Context, prior Grant, remaining uint64, raw []byte, reserve func() (func() error, error)) (Grant, error) {
	return o.Renew(ctx, prior, remaining, raw, ForwardRenewal{Until: prior.Allowance().Deadline(), RefillBytes: true}, reserve)
}

// Renew spends a fresh Forward right on the live grant. Route serializes this
// invocation with the original channel's accounting and owns its reply replay.
// The caller reserves the requested successor before spend and joins its work
// before returning either reservation.
func (o *Owner) Renew(ctx context.Context, prior Grant, remaining uint64, raw []byte, request ForwardRenewal, reserve func() (func() error, error)) (Grant, error) {
	if prior.state == nil || prior.state.owner != o {
		if o != nil {
			o.ledger.InvalidateFreshRoot()
		}
		return Grant{}, errors.New("foreign admission grant")
	}
	return o.admit(ctx, admission.ForwardClass, raw, request.Until, prior, remaining, request, reserve)
}
func (o *Owner) admit(ctx context.Context, class admission.Class, raw []byte, deadline time.Time, prior Grant, remaining uint64, request ForwardRenewal, reserve func() (func() error, error)) (Grant, error) {
	if o != nil {
		o.ledger.InvalidateFreshRoot()
	}
	if o == nil || ctx == nil || reserve == nil {
		return Grant{}, errors.New("receiver unavailable")
	}
	end, err := o.begin(ctx)
	if err != nil {
		return Grant{}, err
	}
	defer end()
	if prior.state != nil && prior.state.hasSuccessor {
		return Grant{}, errors.New("admission grant already has a successor")
	}
	// The preceding serialized attempt may have lost the journal while this
	// request was queued. Neither a new channel nor a refill can reserve then.
	if cause := context.Cause(o.SpendFailure()); cause != nil {
		return Grant{}, cause
	}
	initial, err := o.current()
	if err != nil {
		return Grant{}, err
	}
	if err := ctx.Err(); err != nil {
		return Grant{}, err
	}
	finish, err := o.gate.Begin(initial.Now)
	if err != nil {
		return Grant{}, err
	}
	defer finish()
	if err := o.checkAttempt(ctx, prior); err != nil {
		return Grant{}, err
	}
	allowance, err := NewAllowance(class, initial.Now, deadline, initial.NotAfter)
	if prior.state != nil {
		if prior.state.ended.Load() {
			return Grant{}, errors.New("grant released")
		}
		if request.Until.After(prior.Allowance().Deadline()) && initial.Profile.PermissionSignerKey == [32]byte{} {
			return Grant{}, errors.New("forward lease extension requires delegated admission")
		}
		allowance, err = prior.state.allowance.successor(initial.Now, initial.NotAfter, remaining, request)
	}
	if err != nil {
		return Grant{}, err
	}
	window, err := VerifyToken(initial.Profile, o.receiver, class, raw, initial.Now)
	if err != nil {
		return Grant{}, err
	}
	currentTime := initial.Now
	recheck := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		v, err := o.current()
		if err != nil || ctx.Err() != nil || v.Profile != initial.Profile || !redeemableWindow(initial.Profile, window, v.Now) || !v.Now.Before(allowance.Deadline()) || allowance.Deadline().After(v.NotAfter) || (prior.state != nil && (prior.state.ended.Load() || !v.Now.Before(prior.Allowance().Deadline()))) {
			return errors.Join(errors.New("admission changed during commit"), err, ctx.Err())
		}
		currentTime = v.Now
		return nil
	}
	approval, err := Redeem(Redemption{Class: class, Token: raw, Deadline: allowance.Deadline()}, o.ledger, func() time.Time { return currentTime },
		func() (Approval, error) {
			if err := o.checkAttempt(ctx, prior); err != nil {
				return Approval{}, err
			}
			release, err := reserve()
			if err == nil {
				err = recheck()
			}
			return Approval{Window: window, Release: release, recheck: recheck}, err
		}, nil)
	if err != nil {
		return Grant{}, err
	}
	// Final local transfer is ordered against Close. A spend admitted before
	// denial may finish its original I/O, but can never publish a late Grant.
	o.mu.Lock()
	if o.closed || ctx.Err() != nil || (prior.state != nil && prior.state.ended.Load()) {
		o.mu.Unlock()
		var releaseErr error
		if approval.Release != nil {
			releaseErr = approval.Release()
		}
		return Grant{}, errors.Join(errors.New("admission retired before transfer"), ctx.Err(), releaseErr)
	}
	defer o.mu.Unlock()
	if prior.state != nil {
		prior.state.hasSuccessor = true
	}
	return Grant{&grantState{owner: o, allowance: allowance, release: approval.Release}}, nil
}

// TakeFreshRoot transfers the opaque durable creation fact before receiving
// attempts. It cannot be reconstructed from an empty retained spend journal.
func (o *Owner) TakeFreshRoot() (*spending.FreshRoot, error) {
	if o == nil || o.ledger == nil {
		return nil, errors.New("receiver unavailable")
	}
	end, err := o.begin(context.Background())
	if err != nil {
		return nil, err
	}
	defer end()
	if _, err := o.current(); err != nil {
		o.ledger.InvalidateFreshRoot()
		return nil, err
	}
	fact, err := o.ledger.TakeFreshRoot()
	o.mu.Lock()
	closed := o.closed
	o.mu.Unlock()
	if closed {
		o.ledger.InvalidateFreshRoot()
		return nil, errors.New("receiver closed")
	}
	return fact, err
}

func (o *Owner) Close() error {
	if o == nil {
		return nil
	}
	o.closeOnce.Do(func() {
		o.mu.Lock()
		o.closed = true
		close(o.denied)
		o.mu.Unlock()
		o.ledger.InvalidateFreshRoot()
		o.users.Wait()
		o.closeErr = o.ledger.Close()
	})
	return o.closeErr
}
