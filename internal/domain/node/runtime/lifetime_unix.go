//go:build linux || darwin

package runtime

import (
	"context"
	"crypto/tls"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	nodeadmission "github.com/dianabuilds/ardents-network/internal/domain/node/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

// nodeLifetime is the one original role-lifetime mechanism shared by Forwarding,
// Issuer, Descriptor, Introduction and JOIN: the admission/denial latch, the
// independent supervisor, physical retirement and retained completion. Each role
// embeds it and supplies its genuine per-role behavior through nodeRole. The
// shared mechanism owns no role policy: acquisition ordering, the full effect
// observation, the failed-observation notice policy and the role-owner cleanup
// remain with each role and must not be homogenized.
type nodeLifetime struct {
	refillReservations       map[receiver.Channel]*hosting.Reservation // mu; original paired or forwarding channels only.
	failure                  failureRecord
	mu                       sync.Mutex
	caller, ctx              context.Context
	cancel                   context.CancelFunc
	authority                role.Authority
	roleName                 string
	participationRoot        string
	spendRoot, hostingRoot   string
	retirementStarted        time.Time
	serving                  context.Context
	endServing               context.CancelFunc
	first, result            error
	cleanupResult            error
	retired                  error
	firstOwner, cleanupOwner string
	done                     chan struct{}
	producer                 *duty.NodeProducer
	budget                   *hosting.Budget
	receiving                *receiving.Owner
	role                     *receiver.Receiver
	hooks                    nodeRole
}

// nodeRole carries the genuine per-role behavior the shared skeleton calls back.
// current is the full role effect observation; failedObservation is the role's
// notice policy (bare cause for Forwarding/Issuer, retired notice for the other
// roles); denyOwner notifies the role owner of denial; cleanupRole releases the
// role owner after Route join; supervise is the role's independent watchdog.
type nodeRole interface {
	current() (network.RuntimeView, error)
	admit(context.Context, receiver.Channel, []byte) (receiving.Grant, error)
	failedObservation(error, string) error
	denyOwner(cause error)
	cleanupRole(roleResult error) (func(func(string, error)), error)
	credentialClose() error
	certificate() tls.Certificate
	listenerConfig() receiver.ReceiverConfig
	supervise()
}

// newNodeLifetime constructs the shared state after the role has validated its
// configuration and caller. The retirement notice carries the role name; the
// authority is the original command-owned observer and is never rebound here.
func newNodeLifetime(ctx context.Context, authority role.Authority, roleName, participationRoot, spendRoot, hostingRoot string) nodeLifetime {
	child, cancel := context.WithCancel(ctx)
	// Denial cancels listening at the latch. Work cancellation follows the
	// role-specific owner notification and physical cleanup runs independently.
	serving, endServing := context.WithCancel(ctx)
	return nodeLifetime{
		failure:           failureRecord{started: time.Now()},
		caller:            ctx,
		serving:           serving,
		endServing:        endServing,
		ctx:               child,
		cancel:            cancel,
		authority:         authority,
		roleName:          roleName,
		participationRoot: participationRoot,
		spendRoot:         spendRoot,
		hostingRoot:       hostingRoot,
		retired:           errors.New("original " + roleName + " admission retired"),
		done:              make(chan struct{}),
	}
}

// admission rechecks the original caller and the denial latch without holding
// the state lock across foreign observation. A derived context's propagation may
// lag, so the original caller itself is checked first.
func (l *nodeLifetime) admission() error {
	l.mu.Lock()
	denied := !l.retirementStarted.IsZero()
	l.mu.Unlock()
	if err := l.caller.Err(); err != nil {
		l.deny(err, "caller")
		return l.retired
	}
	if denied || l.ctx.Err() != nil {
		return l.retired
	}
	return nil
}

// observeState checks freshness independently of the participation check.
func observeState(authority role.Authority) (network.RuntimeView, error) {
	started := time.Now()
	view, err := authority.Current()
	if err == nil && time.Since(started) > time.Second {
		return network.RuntimeView{}, errors.New("original Node authority observation expired")
	}
	return view, err
}

// currentBase checks original admission, participation and signed State.
func (l *nodeLifetime) currentBase() (network.RuntimeView, error) {
	if err := l.admission(); err != nil {
		return network.RuntimeView{}, err
	}
	if err := l.producer.Check(); err != nil {
		return network.RuntimeView{}, l.hooks.failedObservation(err, "participation")
	}
	view, err := observeState(l.authority)
	if err == nil && view.ProfileBinding() != l.authority.Profile {
		err = errors.New("original " + l.roleName + " profile changed")
	}
	if err == nil {
		err = view.MatchDuty(l.authority.Duty, time.Now())
	}
	if err != nil {
		return network.RuntimeView{}, l.hooks.failedObservation(err, "network")
	}
	if err := l.admission(); err != nil {
		return network.RuntimeView{}, err
	}
	return view, nil
}

// retiredObservation is the notice policy shared by Introduction, Descriptor and
// JOIN: dependents receive the original retirement notice, never a foreign
// operational cause mislabeled as their own physical Close failure. Node retains
// that cause. A bare caller/cancellation error is lent the retirement notice.
func (l *nodeLifetime) retiredObservation(err error, owner string) error {
	if err == l.retired || l.caller.Err() != nil && err == l.caller.Err() || l.ctx.Err() != nil && err == l.ctx.Err() {
		l.deny(l.caller.Err(), "caller")
		return l.retired
	}
	l.deny(err, owner)
	return l.retired
}

// retirement observes the original admission lifetime without waiting for cleanup.
func (l *nodeLifetime) retirement() (context.Context, time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.serving, l.retirementStarted
}

// Publish denial once, before notifying another owner or joining physical users.
func (l *nodeLifetime) beginRetirementLocked() {
	if l.retirementStarted.IsZero() {
		l.retirementStarted = time.Now()
		if l.endServing != nil {
			l.endServing()
		}
	}
}

// deny is the denial latch shared by Issuer, Descriptor, Introduction and JOIN.
// Forwarding keeps its own latch (bare-cause notice policy and runtime owner
// default). The role owner is notified only after the state lock is released.
func (l *nodeLifetime) deny(cause error, owner string) {
	l.mu.Lock()
	l.beginRetirementLocked()
	if l.first == nil && cause != nil && cause != l.retired {
		l.first, l.firstOwner = cause, owner
		l.failure.retain(cause, l.caller, owner)
	}
	l.mu.Unlock()
	l.hooks.denyOwner(cause)
	l.cancel()
}

// stop synchronously denies new effects from the original caller.
func (l *nodeLifetime) stop() {
	l.deny(l.caller.Err(), "caller")
}

// observeReceiving projects one coherent receiving observation for the roles
// whose receiving notice carries the role name. Forwarding keeps its own
// observeAdmission with the original generic notice.
func (l *nodeLifetime) observeReceiving(binding receiving.Receiver) (receiving.Observation, error) {
	view, err := l.hooks.current()
	if err != nil {
		return receiving.Observation{}, err
	}
	p := view.Profile()
	m, err := view.Member(binding.NodeID, view.ObservedAt())
	if err != nil || m.DutyGeneration != binding.DutyGeneration {
		return receiving.Observation{}, errors.Join(errors.New("original receiving "+l.roleName+" duty changed"), err)
	}
	end := m.NotAfter()
	if p.NotAfter.Before(end) {
		end = p.NotAfter
	}
	return receiving.Observation{Profile: admission.FactsFromNetworkProfile(p), Receiver: binding, Now: view.ObservedAt(), NotAfter: end}, nil
}

// supervise checks participation while the Route watcher
// observes signed State.
func (l *nodeLifetime) supervise() {
	uncertainty := l.budget.Uncertainty()
	spendFailure := l.receiving.SpendFailure()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-l.ctx.Done():
			l.deny(l.caller.Err(), "caller")
		case <-spendFailure.Done():
			l.deny(context.Cause(spendFailure), "admission")
		case <-uncertainty.Done():
			l.checkJournals()
		case <-l.role.Done():
			l.deny(nil, "route")
		case <-ticker.C:
			if err := l.producer.Check(); err != nil {
				l.hooks.failedObservation(err, "participation")
			} else {
				continue
			}
		}
		l.finish()
		return
	}
}

// finish joins physical cleanup and publishes the retained terminal result.
func (l *nodeLifetime) finish() {
	result := l.cleanup()
	l.mu.Lock()
	l.failure.retainCleanup(result, l.caller, l.cleanupOwner)
	l.cleanupResult = result
	l.result = errors.Join(l.first, result)
	l.mu.Unlock()
	close(l.done)
}

// cleanup joins every acquired physical user in the original order: Route, the
// role owner, receiving, Hosting, participation producer and credential.
// Receiver.Close returns only after physical join, even when its retained
// physical result fails. No bounded waiting context releases these owners. The
// role owner is released through cleanupRole, which preserves each role's exact
// attribution and release filtering after the Route result is retained.
func (l *nodeLifetime) cleanup() error {
	var result error
	retain := func(owner string, cause error) {
		if cause != nil && l.cleanupOwner == "" {
			l.cleanupOwner = owner
		}
		result = errors.Join(result, cause)
	}
	var roleResult error
	if l.role != nil {
		roleResult = originalRetirementResult(l.role.Close(), l.retired)
	}
	afterRoute, routeResult := l.hooks.cleanupRole(roleResult)
	retain("route", routeResult)
	if afterRoute != nil {
		afterRoute(retain)
	}
	if l.receiving != nil {
		retain("admission", l.receiving.Close())
	}
	if l.budget != nil {
		retain("hosting", l.budget.Close())
	}
	if l.producer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		retain("participation", l.producer.Close(ctx))
		cancel()
	}
	retain("credential", l.hooks.credentialClose())
	return result
}

// joinedStartupFailure wraps a rejected partial startup after the role has denied
// it: the caller receives the original cause joined with the filtered retirement
// notice and the physically joined cleanup, never the private notice alone.
func (l *nodeLifetime) joinedStartupFailure(result error) error {
	l.mu.Lock()
	first := l.first
	l.mu.Unlock()
	result = errors.Join(first, originalRetirementResult(result, l.retired), l.cleanup())
	return &startupFailure{cause: result, fact: l.failure.snapshot(first), cleanupOwner: l.cleanupOwner}
}

// checkJournals denies transport effects as soon as an original owner
// reports lost continuity, including while the supervisor is waking up.
func (l *nodeLifetime) checkJournals() error {
	if cause := context.Cause(l.receiving.SpendFailure()); cause != nil {
		l.deny(cause, "admission")
		return l.retired
	}
	if cause := context.Cause(l.budget.Uncertainty()); cause != nil {
		l.deny(cause, "hosting")
		return l.retired
	}
	return nil
}

// serve acquires the listener effects after every required owner and original
// participation precede them. A later listener/startup failure joins any acquired
// physical users before cleanup removes this conservative live producer. The
// authority lent to Route rebinds Current to the role observation on a local copy;
// the base observation keeps the original command-owned observer.
func (l *nodeLifetime) serve() error {
	if err := l.producer.Live(); err != nil {
		return err
	}
	authority := l.authority
	authority.Current = func() (network.RuntimeView, error) {
		if err := l.checkJournals(); err != nil {
			return network.RuntimeView{}, err
		}
		view, err := l.hooks.current()
		if err == nil {
			err = l.checkJournals()
		}
		return view, err
	}
	config := l.hooks.listenerConfig()
	config.Authority = authority
	config.Certificate = l.hooks.certificate()
	config.Admit = l.hooks.admit
	var err error
	l.role, err = receiver.Listen(l.ctx, config)
	if err != nil {
		return err
	}
	if _, err := authority.Current(); err != nil {
		return err
	}
	l.mu.Lock()
	l.failure.serving = true
	l.mu.Unlock()
	go l.hooks.supervise()
	return nil
}

// openProducer opens the original participation producer with the role's root and
// the original member binding. Retained openings require complete participation history.
func (l *nodeLifetime) openProducer(retained bool, m network.Member) error {
	open := duty.OpenNodeProducer
	if retained {
		open = duty.OpenRetainedNodeProducer
	}
	config := duty.Config{Root: l.participationRoot, Clock: time.Now, Create: !retained}
	participation := duty.NodeParticipation{Identity: m.NodeID, FamilyID: m.FamilyID, Assignment: m.Assignment,
		EpochUntil: l.authority.Duty.Epoch.ValidUntil, RecordUntil: m.NotAfter()}
	var err error
	l.producer, err = open(l.ctx, config, participation)
	return err
}

// A relay may omit its entire provider quota. Receiving and participation
// histories are required in both configurations.
func relayRootsValid(participation, spend, provider string, work, termination hosting.Traffic) bool {
	if provider == "" {
		return work == (hosting.Traffic{}) && termination == (hosting.Traffic{}) && pathsyntax.DisjointRoots(participation, spend)
	}
	return pathsyntax.DisjointRoots(participation, spend, provider)
}

// openHosting reopens the provider journal selected by this installation.
func (l *nodeLifetime) openHosting() error {
	if l.hostingRoot == "" {
		return nil
	}
	var err error
	l.budget, err = hosting.Open(l.hostingRoot)
	return err
}

// openReceiving opens the original receiving owner, retained or fresh, with the
// role's observation callback.
func (l *nodeLifetime) openReceiving(retained bool, binding receiving.Receiver, observe func() (receiving.Observation, error)) error {
	open := receiving.Open
	if retained {
		open = receiving.OpenRetained
	}
	var err error
	l.receiving, err = open(l.spendRoot, binding, func() (receiving.Observation, error) {
		view, err := observe()
		if err == nil {
			err = l.checkJournals()
		}
		return view, err
	})
	return err
}

// receivingBinding projects the original profile/member binding shared by every
// role's receiving owner.
func receivingBinding(view network.RuntimeView, m network.Member) receiving.Receiver {
	p := view.ProfileBinding()
	return receiving.Receiver{NetworkID: p.Network, StateGeneration: p.Generation, StateDigest: p.EpochDigest, ProfileDigest: p.Digest, NodeID: m.NodeID, DutyGeneration: m.DutyGeneration}
}

// acceptWithReservation is the receiving admission body shared by Introduction,
// Descriptor and JOIN: reobserve the full role effect, reserve actual work and
// termination, cover the joint class allowance, reobserve again, then hold the
// reservation through the Route borrower. Each role keeps its own purpose check.
func (l *nodeLifetime) acceptWithReservation(ctx context.Context, class admission.Class, raw []byte, c receiver.Channel, work, termination hosting.Traffic) (receiving.Grant, error) {
	return l.receiving.Accept(ctx, class, raw, c.Hello.Deadline, func() (func() error, error) {
		return l.reserveForAdmission(ctx, class, c, work, termination)
	})
}

func (l *nodeLifetime) reserveForAdmission(ctx context.Context, class admission.Class, c receiver.Channel, work, termination hosting.Traffic) (func() error, error) {
	if _, err := l.hooks.current(); err != nil {
		return nil, err
	}
	held, err := l.reserveChannel(ctx, c, class, work, termination)
	if err != nil {
		return nil, err
	}
	if err := l.confirmReservation(held); err != nil {
		return nil, err
	}
	if c.Hello.Purpose == ardp.PurposeDataJoin {
		return l.holdChannelReservation(c, held)
	}
	return c.HoldReservation(held.ReleaseJoined)
}

// confirmReservation rechecks the role after Reserve and before ownership
// transfers to a channel or bootstrap lane. Only a failed return also belongs
// to the physical Receiver's cleanup.
func (l *nodeLifetime) confirmReservation(held *hosting.Reservation) error {
	if _, err := l.hooks.current(); err != nil {
		return receiver.RefuseReservation(err, held.ReleaseJoined())
	}
	return nil
}

func (l *nodeLifetime) reserveChannel(ctx context.Context, c receiver.Channel, class admission.Class, work, termination hosting.Traffic) (*hosting.Reservation, error) {
	if l.hostingRoot == "" {
		return nil, ctx.Err()
	}
	limit := class.ByteLimit()
	return l.budget.Reserve(ctx, hosting.ReservationRequest{
		Work: work, Termination: termination, WorkUntil: c.Hello.Deadline, HoldUntil: c.Hello.Deadline.Add(5 * time.Second),
		RequiredWork: hosting.JointTraffic{Tx: limit, Rx: limit, Total: limit},
	})
}

func (l *nodeLifetime) holdChannelReservation(c receiver.Channel, held *hosting.Reservation) (func() error, error) {
	l.mu.Lock()
	if l.refillReservations == nil {
		l.refillReservations = make(map[receiver.Channel]*hosting.Reservation)
	}
	if _, exists := l.refillReservations[c]; exists {
		l.mu.Unlock()
		return nil, receiver.RefuseReservation(errors.New("original Route reservation already held"), held.ReleaseJoined())
	}
	l.refillReservations[c] = held
	l.mu.Unlock()
	return c.HoldReservation(func() error {
		// Seal refill lookup before returning capacity. The channel's callback
		// keeps the original handle through Hosting's bounded lease wait.
		l.mu.Lock()
		delete(l.refillReservations, c)
		l.mu.Unlock()
		return held.ReleaseJoined()
	})
}

func (l *nodeLifetime) refill(ctx context.Context, c receiver.Channel, original receiving.Grant, remaining uint64, raw []byte, request receiving.ForwardRenewal) (receiving.Grant, error) {
	l.mu.Lock()
	held, exists := l.refillReservations[c]
	l.mu.Unlock()
	if !exists || l.hostingRoot != "" && (held == nil || l.budget == nil) {
		return receiving.Grant{}, errors.New("original channel is no longer held")
	}
	grant, next, err := nodeadmission.RenewChannel(ctx, c, original, remaining, raw, request, l.receiving, l.budget, held)
	if next != nil {
		l.mu.Lock()
		l.refillReservations[c] = next
		l.mu.Unlock()
	}
	return grant, err
}

// joinedOutcome is a bounded diagnostic after actual completion. It never grants
// admission and never classifies a physical cleanup error as cancellation.
func (l *nodeLifetime) joinedOutcome() string {
	<-l.done
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cleanupResult != nil || l.first != nil && l.first != context.Canceled {
		return "failed"
	}
	return "canceled"
}

// joinedFailureOwners projects fixed local owner categories after actual join.
func (l *nodeLifetime) joinedFailureOwners() (first, cleanup string) {
	<-l.done
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.firstOwner, l.cleanupOwner
}

// firstFailure returns detached original facts without observing or waiting for
// completion.
func (l *nodeLifetime) firstFailure() *FailureDiagnostic {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.failure.snapshot(l.first)
}

// closeResult waits for actual physical completion and returns the retained
// terminal result.
func (l *nodeLifetime) closeResult() error {
	<-l.done
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.result
}
