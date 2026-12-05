//go:build linux || darwin

package runtime

import (
	"context"
	"crypto/tls"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	nodeplan "github.com/dianabuilds/ardents-network/internal/domain/node/plan"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// ForwardingConfig identifies exactly one authenticated original duty. Current
// must be the genuine opened new State owner. State remains command-owned and
// is closed only after this original role's joined completion.
type ForwardingConfig struct {
	Authority                                 role.Authority
	ParticipationRoot, SpendRoot, HostingRoot string
	Certificate, PrivateKey                   string
	Work, Termination                         hosting.Traffic
}

// Forwarding retains its original physical users. Done closes only after Route
// join and purpose/Hosting/producer/process/key cleanup, including failed cleanup.
type Forwarding struct{ original *forwarding }

// Copies share the original admission, resources and retained terminal result.
// Neither a copied handle nor a zero value constructs another invocation.
func (handle *Forwarding) Stop() {
	if handle != nil && handle.original != nil {
		handle.original.stop()
	}
}
func (handle *Forwarding) Retirement() (context.Context, time.Time) {
	if handle == nil || handle.original == nil {
		return context.Background(), time.Time{}
	}
	return handle.original.retirement()
}
func (handle *Forwarding) Done() <-chan struct{} {
	if handle == nil || handle.original == nil {
		return nil
	}
	return handle.original.done
}
func (handle *Forwarding) Close() error {
	if handle == nil {
		return nil
	}
	if handle.original == nil {
		return errors.New("original Node lifetime absent")
	}
	handle.Stop()
	return handle.original.closeResult()
}
func (handle *Forwarding) JoinedOutcome() string {
	if handle == nil || handle.original == nil {
		return "failed"
	}
	return handle.original.joinedOutcome()
}

// JoinedFailureOwners projects fixed local owner categories after actual join.
// It grants no authority and exposes no native error, path or private binding.
func (handle *Forwarding) JoinedFailureOwners() (first, cleanup string) {
	if handle == nil || handle.original == nil {
		return "absent", ""
	}
	return handle.original.joinedFailureOwners()
}

// FirstFailure returns detached original facts without observing or waiting for completion.
func (handle *Forwarding) FirstFailure() *FailureDiagnostic {
	if handle == nil || handle.original == nil {
		return nil
	}
	return handle.original.firstFailure()
}

type forwarding struct {
	nodeLifetime
	config     ForwardingConfig
	credential *credentialMaterial
}

// ListenForwarding acquires original owners and rejects/joins every partial
// startup before returning. No successor binding or automatic restart exists.
func ListenForwarding(ctx context.Context, config ForwardingConfig) (_ *Forwarding, result error) {
	return listenForwarding(ctx, config, createOrReopenForwarding)
}

// ListenForwardingRetained admits a new original invocation using only complete
// existing participation and receiving histories. It supplies no Installation
// restart permission or predecessor completion; composition must prove those
// independently before calling it. All ordinary duty/protection/join checks apply.
func ListenForwardingRetained(ctx context.Context, config ForwardingConfig) (*Forwarding, error) {
	return listenForwarding(ctx, config, retainForwardingHistory)
}

type forwardingOpening uint8

const (
	createOrReopenForwarding forwardingOpening = iota
	retainForwardingHistory
)

func listenForwarding(ctx context.Context, config ForwardingConfig, opening forwardingOpening) (_ *Forwarding, result error) {
	if ctx == nil || config.Authority.Current == nil || !relayRootsValid(config.ParticipationRoot, config.SpendRoot, config.HostingRoot, config.Work, config.Termination) {
		return nil, errors.New("original Node configuration invalid")
	}
	f := &forwarding{nodeLifetime: newNodeLifetime(ctx, config.Authority, "Node", config.ParticipationRoot, config.SpendRoot, config.HostingRoot), config: config}
	f.hooks = f
	defer func() {
		if result != nil {
			f.deny(result)
			result = f.joinedStartupFailure(result)
		}
	}()
	m, err := config.Authority.Member()
	if err != nil || !((m.RoleDomain == 1 || m.RoleDomain == 3 || m.RoleDomain == 4) && (m.Subrole == 1 || m.Subrole == 2)) {
		return nil, errors.Join(errors.New("original Forwarding assignment unavailable"), err)
	}
	f.credential, err = loadCredential(config.Certificate, config.PrivateKey)
	if err != nil {
		return nil, err
	}
	if f.credential.PublicKey() != m.PublicKey {
		return nil, errors.New("original Forwarding TLS key differs")
	}
	retained := opening == retainForwardingHistory
	if err := f.openProducer(retained, m); err != nil {
		return nil, err
	}
	view, err := f.current()
	if err != nil {
		return nil, err
	}
	if err := f.openHosting(); err != nil {
		return nil, err
	}
	binding := receivingBinding(view, m)
	if err := f.openReceiving(retained, binding, func() (receiving.Observation, error) { return f.observeAdmission(binding) }); err != nil {
		return nil, err
	}
	// All required owners and original participation precede listener effects.
	if err := f.serve(); err != nil {
		return nil, err
	}
	return &Forwarding{original: f}, nil
}

// current crosses owners without holding the Node state mutex, then rechecks
// the original admission latch. Native and producer I/O cannot publish a late
// successful observation for a retired invocation.
func (f *forwarding) current() (network.RuntimeView, error) {
	f.mu.Lock()
	denied := !f.retirementStarted.IsZero()
	f.mu.Unlock()
	if denied || f.ctx.Err() != nil {
		return network.RuntimeView{}, f.retired
	}
	if err := f.producer.Check(); err != nil {
		return network.RuntimeView{}, f.failedObservation(err, "participation")
	}
	view, err := observeState(f.config.Authority)
	if err == nil && view.ProfileBinding() != f.config.Authority.Profile {
		err = errors.New("original Node profile changed")
	}
	if err == nil {
		err = view.MatchDuty(f.config.Authority.Duty, time.Now())
	}
	f.mu.Lock()
	denied = !f.retirementStarted.IsZero()
	f.mu.Unlock()
	if err == nil && (denied || f.ctx.Err() != nil) {
		err = f.retired
	}
	if err != nil {
		f.deny(err, "network")
	}
	return view, err
}

// A mechanism using this exact invocation's caller may return its bare context
// error while cancellation races the final observation. Preserve that first
// error locally, but lend the unique retirement notice to the Route watcher.
// A foreign error, joined cleanup cause or physical wrapper is never replaced.
func (f *forwarding) failedObservation(cause error, owner string) error {
	callerError := f.ctx.Err()
	ownedNotice := callerError != nil && cause == callerError
	f.deny(cause, owner)
	if ownedNotice {
		return f.retired
	}
	return cause
}

func (f *forwarding) deny(cause error, owners ...string) {
	if cause == f.retired {
		cause = f.ctx.Err()
	}
	f.mu.Lock()
	f.beginRetirementLocked()
	if f.first == nil && cause != nil {
		f.first = cause
		f.firstOwner = "runtime"
		if len(owners) != 0 {
			f.firstOwner = owners[0]
		}
		if cause == context.Canceled {
			f.firstOwner = "caller"
		}
		f.failure.retain(cause, f.ctx, f.firstOwner)
	}
	f.mu.Unlock()
	f.cancel()
}

// Route's original watcher already calls current every 100 ms and retains the
// full State/duty observation through its physical join. The independent Node
// supervisor checks the producer, including while State I/O is
// held. It grants no RuntimeView; every effect still calls current synchronously.
func (f *forwarding) supervise() {
	uncertainty := f.budget.Uncertainty()
	spendFailure := f.receiving.SpendFailure()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-f.ctx.Done():
			f.deny(f.ctx.Err())
		case <-spendFailure.Done():
			f.deny(context.Cause(spendFailure), "admission")
		case <-uncertainty.Done():
			f.checkJournals()
		case <-f.role.Done():
			f.deny(nil)
		case <-ticker.C:
			if err := f.producer.Check(); err != nil {
				f.deny(err, "participation")
			} else {
				continue
			}
		}
		f.finish()
		return
	}
}

// stop synchronously denies new effects. The original supervisor interrupts and
// joins actual Route users; callers obtain known completion through Done/Close.
func (f *forwarding) stop() {
	if f != nil {
		caller := f.caller
		if caller == nil {
			caller = f.ctx
		}
		f.deny(caller.Err(), "caller")
	}
}

// Forwarding has no separately owned role owner to deny or release: the Route
// receiver is the role and is joined by the shared cleanup.
func (f *forwarding) denyOwner(error) {}
func (f *forwarding) cleanupRole(roleResult error) (func(func(string, error)), error) {
	return nil, roleResult
}
func (f *forwarding) credentialClose() error       { return f.credential.Close() }
func (f *forwarding) certificate() tls.Certificate { return f.credential.TLSCertificate() }
func (f *forwarding) listenerConfig() receiver.ReceiverConfig {
	return receiver.ReceiverConfig{Refill: f.refill}
}

func startForwarding(ctx context.Context, authority role.Authority, plan nodeplan.ForwardingPlan, retained bool) (RuntimeInvocation, error) {
	listen := ListenForwarding
	if retained {
		listen = ListenForwardingRetained
	}
	return listen(ctx, ForwardingConfig{
		Authority:         authority,
		ParticipationRoot: plan.ParticipationRoot,
		SpendRoot:         plan.SpendRoot,
		HostingRoot:       plan.HostingRoot,
		Certificate:       plan.Certificate,
		PrivateKey:        plan.PrivateKey,
		Work:              plan.Work,
		Termination:       plan.Termination,
	})
}

// Forwarding admission retains actual work and refill reservations until the
// Route borrower joins; local lifetime supervision remains with the invocation.
func (f *forwarding) observeAdmission(binding receiving.Receiver) (receiving.Observation, error) {
	view, err := f.current()
	if err != nil {
		return receiving.Observation{}, err
	}
	p := view.Profile()
	m, err := view.Member(binding.NodeID, view.ObservedAt())
	if err != nil || m.DutyGeneration != binding.DutyGeneration {
		return receiving.Observation{}, errors.Join(errors.New("original receiving duty changed"), err)
	}
	facts := admission.FactsFromNetworkProfile(p)
	end := m.NotAfter()
	if p.NotAfter.Before(end) {
		end = p.NotAfter
	}
	return receiving.Observation{Profile: facts, Receiver: binding, Now: view.ObservedAt(), NotAfter: end}, nil
}

func (f *forwarding) admit(ctx context.Context, c receiver.Channel, raw []byte) (receiving.Grant, error) {
	class, err := role.AdmissionClass(c.Hello.Purpose)
	if err != nil || class != admission.ForwardClass {
		return receiving.Grant{}, errors.Join(errors.New("original Forwarding purpose differs"), err)
	}
	return f.receiving.Accept(ctx, class, raw, c.Hello.Deadline, func() (func() error, error) {
		held, err := f.reserveChannel(ctx, c, class, f.config.Work, f.config.Termination)
		if err != nil {
			return nil, err
		}
		return f.holdChannelReservation(c, held)
	})
}
