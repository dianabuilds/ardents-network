package runtime

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route"
	"github.com/dianabuilds/ardents-network/internal/domain/route/introduction"
)

// maximumInitialDeliveries bounds retained initial deliveries and the ready
// candidate queue rebuilt from them.
const maximumInitialDeliveries = 2640

// initialDelivery retains the exact initial binding/private opening through
// real wire completion, then until its original capsule deadline. It grants no
// Service TLS or Application stream. Replacement delivery retains the same
// setup lifetime but dispatches only to its independently matched original stream.
// The original delivery caller can cancel setup; its callback is relinquished
// only after matching RESULT/CLOSE and final original authority checks.
type initialDelivery struct {
	publisher      *Publisher
	delivery       *introduction.Delivery
	opening        *IntroductionOpening
	ctx            context.Context
	cancel         context.CancelFunc
	stopCaller     func() bool
	callerDone     chan struct{}
	callerOnce     sync.Once
	closeOnce      sync.Once
	nonce          [32]byte
	readySlot      int  // Publisher.mu; valid only while the slot points back to this delivery.
	wireJoined     bool // Publisher.mu owns publication of this retained state.
	serviceClaimed bool // The same mutex admits exactly one initial Service setup.
}

func (p *Publisher) newInitialDelivery(delivery *introduction.Delivery) *initialDelivery {
	p.initialUsers.Add(1) // The original inspect flight is already retained.
	ctx, cancel := context.WithDeadline(p.ctx, delivery.Capsule().Header().Expiry)
	state := &initialDelivery{publisher: p, delivery: delivery, ctx: ctx, cancel: cancel, callerDone: make(chan struct{})}
	state.stopCaller = context.AfterFunc(delivery.Context(), func() { defer close(state.callerDone); cancel() })
	return state
}

func (state *initialDelivery) joinCaller() {
	state.callerOnce.Do(func() {
		if !state.stopCaller() {
			<-state.callerDone
		}
	})
}

// observe checks actual owners outside generation/state locks. It must run
// after each network flight; copied transcripts alone cannot publish a state.
func (state *initialDelivery) observe() error {
	if state.opening == nil {
		return errors.New("publisher initial binding absent")
	}
	if _, err := state.opening.Binding(state.ctx); err != nil {
		return err
	}
	p := state.publisher
	p.mu.Lock()
	var deliveryErr error
	if !state.wireJoined {
		deliveryErr = state.delivery.Context().Err()
	}
	p.mu.Unlock()
	known := append([]route.Member(nil), p.config.Exclusions...)
	intro := p.config.Duty
	known = append(known, route.Member{NodeID: intro.NodeID, PublicKey: intro.PublicKey, FamilyID: intro.FamilyID})
	if state.opening.stream != nil {
		return errors.Join(deliveryErr, p.responderScope.Check())
	}
	return errors.Join(deliveryErr, state.opening.responder.CheckRendezvous(state.opening.rendezvous, known))
}

func (state *initialDelivery) retain() error {
	if err := state.observe(); err != nil {
		return err
	}
	p := state.publisher
	nonce := state.delivery.Capsule().Header().DeliveryNonce
	return state.commitResponder(func(checkOriginal func() error) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		if err := state.checkLocal(checkOriginal); err != nil {
			return err
		}
		if nonce == [32]byte{} || p.initialDeliveries[nonce] != nil || len(p.initialDeliveries) >= maximumInitialDeliveries {
			return errors.New("publisher initial delivery already retained or full")
		}
		state.nonce = nonce
		p.initialDeliveries[nonce] = state
		p.initialMetric.Add(1)
		return nil
	})
}

// publishJoined follows the actual matching terminal CLOSE. The callback stop
// is joined before the delivery borrower is returned: our own Close must not
// revoke the independently retained initial scope or a sibling prefix.
func (state *initialDelivery) publishJoined() error {
	state.joinCaller()
	if err := state.observe(); err != nil {
		return err
	}
	p := state.publisher
	return state.commitResponder(func(checkOriginal func() error) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.initialDeliveries[state.nonce] != state {
			return errors.New("publisher initial binding retention changed")
		}
		if err := state.checkLocal(checkOriginal); err != nil {
			return err
		}
		state.wireJoined = true
		p.queueInitial(state)
		return nil
	})
}

// Caller owns Publisher.mu. Replacement deliveries go directly to the
// original Stream after the same wire and authority checks.
func (p *Publisher) queueInitial(state *initialDelivery) {
	if !p.readyForInitialAuthentication(state) {
		return
	}
	state.readySlot = len(p.readyInitial)
	p.readyInitial = append(p.readyInitial, state)
	p.readyMetric.Add(1)
	if len(p.readyInitial) > 2*maximumInitialDeliveries {
		p.compactReadyInitial()
	}
	select {
	case p.initialWake <- struct{}{}:
	default:
	}
}

func (p *Publisher) readyForInitialAuthentication(state *initialDelivery) bool {
	return p.initialDeliveries[state.nonce] == state && state.wireJoined && !state.serviceClaimed &&
		state.opening.stream == nil && state.ctx.Err() == nil
}

// releaseReadySlot debits an occupied slot exactly once, whether expiry,
// compaction or authentication gets there first. Caller owns Publisher.mu.
func (p *Publisher) releaseReadySlot(i int) {
	if p.readyInitial[i] != nil {
		p.readyInitial[i] = nil
		p.readyMetric.Add(-1)
	}
}

// claimInitial rechecks eligibility in join order. Keep indices stable until
// compaction so closing another delivery needs no scan. Caller owns Publisher.mu.
func (p *Publisher) claimInitial() *initialDelivery {
	for p.readyHead < len(p.readyInitial) {
		i := p.readyHead
		p.readyHead++
		candidate := p.readyInitial[i]
		if candidate == nil {
			continue
		}
		p.releaseReadySlot(i)
		if p.readyForInitialAuthentication(candidate) {
			candidate.serviceClaimed = true
			p.flights.Add(1)
			return candidate
		}
	}
	return nil
}

// compactReadyInitial moves occupied slots without charging them again.
// Caller owns Publisher.mu.
func (p *Publisher) compactReadyInitial() {
	ready := p.readyInitial[:0]
	for i, state := range p.readyInitial {
		if state == nil {
			continue
		}
		if !p.readyForInitialAuthentication(state) {
			p.releaseReadySlot(i)
			continue
		}
		state.readySlot = len(ready)
		ready = append(ready, state)
	}
	clear(p.readyInitial[len(ready):])
	p.readyInitial = ready
	p.readyHead = 0
}

func (state *initialDelivery) commitResponder(action func(func() error) error) error {
	if state.opening.stream != nil {
		return state.publisher.responderScope.Commit(action)
	}
	return state.opening.responder.Commit(action)
}

// Caller owns the Publisher lock and both physical generation locks. No
// observation, storage, wire I/O or join occurs in this local transition.
func (state *initialDelivery) checkLocal(checkOriginal func() error) error {
	p := state.publisher
	if !p.acceptingPair(state.opening.pair, time.Now()) {
		return errors.New("publisher initial pair retired")
	}
	select {
	case <-state.opening.pair.registration.Done():
		return errors.New("publisher original initial Registration retired")
	default:
	}
	// Before actual RESULT/CLOSE completion the delivery caller can revoke
	// setup. Afterwards its owned Close must not revoke the independently
	// retained scope. Original pair, Instance, Execution and capsule bounds
	// remain checked above and below; wireJoined is set only by publishJoined.
	var deliveryErr error
	if !state.wireJoined {
		deliveryErr = state.delivery.Context().Err()
	}
	return errors.Join(state.ctx.Err(), deliveryErr, p.ctx.Err(), p.lifetime.Context().Err(),
		checkOriginal(), state.opening.binding.Check(state.ctx, p.config.Operation))
}

func (state *initialDelivery) close() {
	state.closeOnce.Do(func() {
		defer state.publisher.initialUsers.Done()
		state.cancel()
		state.joinCaller()
		if state.opening != nil {
			state.opening.Close()
		}
		state.delivery.Close()
		p := state.publisher
		p.mu.Lock()
		if p.initialDeliveries[state.nonce] == state {
			if i := state.readySlot; i < len(p.readyInitial) && p.readyInitial[i] == state {
				p.releaseReadySlot(i)
			}
			delete(p.initialDeliveries, state.nonce)
			p.initialMetric.Add(-1)
		}
		p.mu.Unlock()
	})
}
