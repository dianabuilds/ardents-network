package instance

import (
	"context"
	"crypto/ed25519"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/dianabuilds/ardents-network/internal/domain/publication"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/route/introduction"
)

// Binding retains the original Instance and independently owned Publication
// reservation. It exports neither private material nor a general signing API.
type Binding struct {
	root           *Root
	pair           [32]byte
	generation     *durable.Generation
	credential     publication.Credential
	private        ed25519.PrivateKey
	certificateDER []byte // immutable PureEd25519 Service certificate; cached under root.mu (audit DD-7)
	consumed       bool
	consumption    chan struct{} // One original floor/write operation and its result.
	consumeErr     error
	closed         bool
	closing        chan struct{}
	closeErr       error
	receipt        introduction.Receipt
	record         []byte
	recipients     [2]*Recipient
	revision       uint64
	lifetime       *PublicationLifetime
	observations   sync.WaitGroup // Admission and retirement share root.mu.

	// observeMu serializes admission to physical rounds. Each participant
	// retains its original observations borrow until its local check returns.
	observeMu          sync.Mutex
	observing          bool
	pendingObservation *observationRound
	observeRoundCount  atomic.Uint64 // diagnostic: complete physical rounds run (audit DD-1 oracle)
	// observePhysical is the native custody + durable generation round. It is a
	// field so the coalescing oracle can hold a round open deterministically
	// (rework §4.1); Bind installs the genuine original observation.
	observePhysical func(context.Context, rootLease) error
}

// The first caller queued during a read supplies the next round's context.
// All queued callers join even if canceled. The worker closes done
// only after the complete observation.
type observationRound struct {
	ctx     context.Context
	done    chan struct{}
	waiters int
	err     error
}

// Bind reconciles through the actual durable owner, never a supplied scalar
// floor. A previously spent Credential is durably redacted before refusal.
func (root *Root) Bind(ctx context.Context, history *durable.Root) (*Binding, error) {
	return root.reconcileGeneration(ctx, history, true)
}

// CheckGeneration reconciles the Instance and releases the reservation.
// Bind reserves again when publication starts.
func (root *Root) CheckGeneration(ctx context.Context, history *durable.Root) error {
	_, err := root.reconcileGeneration(ctx, history, false)
	return err
}

func (root *Root) reconcileGeneration(ctx context.Context, history *durable.Root, retainBinding bool) (*Binding, error) {
	if root == nil || history == nil || ctx == nil {
		return nil, ErrUnavailable
	}
	root.mu.Lock()
	if err := root.check(ctx); err != nil {
		root.mu.Unlock()
		return nil, err
	}
	if root.binding != nil || root.bindingOpening {
		root.mu.Unlock()
		return nil, ErrUnavailable
	}
	if root.state.phase == Consumed {
		root.mu.Unlock()
		return nil, ErrSuccessorRequired
	}
	if root.state.phase != Accepted {
		root.mu.Unlock()
		return nil, ErrUnavailable
	}
	credential, err := publication.VerifyServiceResponse(root.state.response, root.state.request)
	if err != nil || root.state.validate() != nil {
		root.mu.Unlock()
		return nil, ErrUnavailable
	}
	previous := root.state.previous
	pair := history.Pair(root.path)
	if previous != nil && root.state.pair != pair {
		root.mu.Unlock()
		return nil, ErrUnavailable
	}
	root.bindingOpening = true
	root.bindingUsers.Add(1)
	root.mu.Unlock()
	defer func() {
		root.mu.Lock()
		root.bindingOpening = false
		root.mu.Unlock()
		root.bindingUsers.Done()
	}()
	var generation *durable.Generation
	if previous != nil {
		prior, verifyErr := previous.verify()
		if verifyErr != nil {
			return nil, verifyErr
		}
		generation, err = history.Reserve(ctx, credential, prior)
	} else {
		generation, err = history.Reserve(ctx, credential)
	}
	root.mu.Lock()
	if currentErr := root.check(ctx); currentErr != nil {
		root.mu.Unlock()
		return nil, errors.Join(currentErr, err, generation.Close())
	}
	current, currentErr := publication.VerifyServiceResponse(root.state.response, root.state.request)
	if root.state.phase != Accepted || root.binding != nil || currentErr != nil || current.Digest() != credential.Digest() {
		root.mu.Unlock()
		return nil, errors.Join(ErrUnavailable, err, currentErr, generation.Close())
	}
	if err != nil {
		if errors.Is(err, durable.ErrConsumed) {
			next := root.state.clone()
			next.phase = Consumed
			next.previous = nil
			next.pair = [32]byte{} // No proof that this Instance burned the observed floor.
			next.redact()
			if writeErr := root.writeState(ctx, next); writeErr != nil {
				next.erase()
				root.mu.Unlock()
				return nil, writeErr
			}
			root.replace(next)
			root.mu.Unlock()
			return nil, ErrSuccessorRequired
		}
		root.mu.Unlock()
		return nil, err
	}
	if err = root.check(ctx); err != nil {
		root.mu.Unlock()
		return nil, errors.Join(err, generation.Close())
	}
	if !retainBinding {
		root.mu.Unlock()
		return nil, generation.Close()
	}
	binding := &Binding{root: root, pair: pair, generation: generation, credential: credential}
	binding.observePhysical = func(ctx context.Context, lease rootLease) error {
		if err := root.checkOriginal(ctx, lease); err != nil {
			return err
		}
		return generation.Check(ctx)
	}
	root.binding = binding
	root.mu.Unlock()
	return binding, nil
}

// observe reobserves original native custody and the separately owned durable
// reservation outside Instance state. The original borrow keeps both alive
// until the observation returns; the final local gate refuses concurrent revoke.
// Concurrent admitted callers share one fresh physical round (rework §4.1): the
// batch is closed before any native read, no positive result is retained, and
// each caller still runs its own before/after checkLocal fences.
func (binding *Binding) observe(ctx context.Context) error {
	if binding == nil || binding.root == nil || ctx == nil {
		return ErrUnavailable
	}
	root := binding.root
	root.mu.Lock()
	if err := binding.checkLocal(ctx); err != nil {
		root.mu.Unlock()
		return err
	}
	binding.observations.Add(1)
	lease := root.lease
	root.mu.Unlock()
	defer binding.observations.Done()
	roundErr := binding.observeCustody(ctx, lease)
	root.mu.Lock()
	defer root.mu.Unlock()
	// The shared round honors the first admitted caller's context; every caller
	// still applies its own cancellation and local gate, so a canceled caller is
	// refused even when it shared a round with a live caller.
	return errors.Join(roundErr, ctx.Err(), binding.checkLocal(ctx))
}

// observeCustody serves the uncontended caller directly. A burst shares one
// worker for successive sealed groups until there are no more waiters.
func (binding *Binding) observeCustody(ctx context.Context, lease rootLease) error {
	binding.observeMu.Lock()
	if binding.observing {
		round := binding.pendingObservation
		if round == nil {
			round = &observationRound{ctx: ctx, done: make(chan struct{})}
			binding.pendingObservation = round
		}
		round.waiters++
		binding.observeMu.Unlock()
		<-round.done
		return round.err
	}
	binding.observing = true
	binding.observeMu.Unlock()
	err := binding.readCustody(ctx, lease)
	if next := binding.nextObservation(); next != nil {
		binding.observations.Go(func() { binding.readPendingCustody(next, lease) })
	}
	return err
}

func (binding *Binding) readCustody(ctx context.Context, lease rootLease) error {
	binding.observeRoundCount.Add(1)
	return binding.observePhysical(ctx, lease)
}

// Detach the entire pending group before its first custody check. Every
// subsequent arrival needs another complete read.
func (binding *Binding) nextObservation() *observationRound {
	binding.observeMu.Lock()
	defer binding.observeMu.Unlock()
	next := binding.pendingObservation
	binding.pendingObservation = nil
	binding.observing = next != nil
	return next
}

func (binding *Binding) readPendingCustody(round *observationRound, lease rootLease) {
	for round != nil {
		round.err = binding.readCustody(round.ctx, lease)
		next := binding.nextObservation()
		close(round.done)
		round = next
	}
}

// checkLocal follows observe and compares only original local state. It cannot
// replace physical custody or durable floor observations.
func (binding *Binding) checkLocal(ctx context.Context) error {
	root := binding.root
	if ctx == nil || binding.closed || root.closed || root.failure != nil || root.binding != binding ||
		root.state.phase != Accepted && root.state.phase != Consumed || binding.generation == nil {
		return errors.Join(ErrUnavailable, root.failure)
	}
	return binding.generation.CheckCommit(ctx)
}

// Close denies this binding before releasing its original history reservation.
// Root Close joins this same result before erasing state and releasing custody.
func (binding *Binding) Close() error {
	if binding == nil || binding.root == nil {
		return nil
	}
	root := binding.root
	root.mu.Lock()
	if root.binding != binding {
		root.mu.Unlock()
		return ErrUnavailable
	}
	if binding.closing != nil {
		done := binding.closing
		root.mu.Unlock()
		<-done
		root.mu.Lock()
		defer root.mu.Unlock()
		return binding.closeErr
	}
	binding.closed = true
	binding.closing = make(chan struct{})
	lifetime := binding.lifetime
	if lifetime != nil {
		lifetime.cancel()
	}
	root.mu.Unlock()
	if lifetime != nil {
		<-lifetime.done
	}
	// Admission closed under root.mu. A pending worker always starts while
	// its first observer still owns a borrow in the same group.
	binding.observations.Wait()
	root.mu.Lock()
	recipients := binding.recipients
	root.mu.Unlock()
	for _, recipient := range recipients {
		if recipient != nil {
			_ = recipient.Close()
		}
	}
	root.mu.Lock()
	clear(binding.private)
	binding.private = nil
	root.mu.Unlock()
	err := binding.generation.Close()
	if lifetime != nil {
		err = errors.Join(err, lifetime.closeErr)
	}
	root.mu.Lock()
	defer root.mu.Unlock()
	binding.closeErr = err
	close(binding.closing)
	return binding.closeErr
}
