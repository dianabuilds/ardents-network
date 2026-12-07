package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/execution"
	"github.com/dianabuilds/ardents-network/internal/host/worker"
)

// workerProtocol selects one fixed root-installed worker inventory and its INIT
// and reobservation protocol. It is private: ordinary document composition uses the
// document protocol through Launch/LaunchReader/LaunchPublisher, and the trusted
// qualification composition uses the stream protocol through
// LaunchStreamQualification. No caller-visible inventory selector exists.
type workerProtocol interface {
	activate(ctx context.Context, role string) (*worker.Activation, error)
	initialize(ctx context.Context, attachment *worker.Attachment, nonce [32]byte, role string) error
	observe(ctx context.Context, name, role string) (worker.Instance, error)
	role(surface execution.Surface) string
	startObservation(*Invocation)
}

var errOriginalActivationCleanupUnverified = errors.New("original activation cleanup is unverified")

// Owner owns one local authority generation and separate cleanup supervision.
type Owner struct {
	authority  *execution.Authority
	supervisor *execution.Supervisor
	gate       *workerLaunchGate
	pinCleanup func(worker.Instance, func(error)) (func() error, error)
}

func New(config execution.Config) (*Owner, error) {
	authority, err := execution.New(config)
	if err != nil {
		return nil, err
	}
	supervisor, err := execution.NewSupervisor(authority)
	if err != nil {
		authority.Close()
		return nil, err
	}
	return &Owner{authority: authority, supervisor: supervisor, gate: launchGate, pinCleanup: pinWorkerCleanup}, nil
}

func pinWorkerCleanup(instance worker.Instance, firstFailure func(error)) (func() error, error) {
	cleanup, err := worker.NewCleanup(instance, firstFailure)
	if err != nil {
		return nil, err
	}
	return cleanup.Close, nil
}

// Failed reports the original generation failure before its physical join.
func (owner *Owner) Failed() <-chan error { return owner.supervisor.Failed() }

func (owner *Owner) Close() error {
	if owner == nil {
		return nil
	}
	return owner.supervisor.Close()
}

// Prepare consumes the exact local surface, launches the fixed installed worker
// with empty destination-free INIT, establishes its qualified local Grant and
// joins it before yielding provenance for permission bootstrap.
func (owner *Owner) Prepare(ctx context.Context, principal [32]byte, surface execution.Surface) (_ *Preparation, result error) {
	if owner == nil || ctx == nil || ctx.Err() != nil {
		return nil, errors.New("execution preparation is unavailable")
	}
	capability, err := owner.authority.Admit(principal, surface)
	if err != nil {
		return nil, err
	}
	session, err := owner.supervisor.Activate(ctx, capability, principal, surface)
	if err != nil {
		return nil, err
	}
	defer func() {
		if result != nil {
			result = errors.Join(result, session.Close())
		}
	}()
	job, err := session.BeginJob()
	if err != nil {
		return nil, err
	}
	if err := owner.prepareJob(job, surface); err != nil {
		return nil, err
	}
	preparation := &Preparation{session: session, job: job}
	if err := errors.Join(preparation.Check(), ctx.Err()); err != nil {
		return nil, err
	}
	return preparation, nil
}

func (owner *Owner) prepareJob(job *execution.Job, surface execution.Surface) error {
	invocation, err := owner.launchControlWorker(job, surface)
	if err != nil {
		return err
	}
	return invocation.Close()
}

// launchControlWorker is the fixed worker setup used by joined preparation.
func (owner *Owner) launchControlWorker(job *execution.Job, surface execution.Surface) (*Invocation, error) {
	return owner.launchInitializedJob(job, surface, documentProtocol{}, false, nil)
}

// Launch admits one exact local session before effects and returns only the
// privately bound original invocation, after installed READY reobservation.
func (owner *Owner) Launch(ctx context.Context, principal [32]byte, surface execution.Surface) (_ *Invocation, result error) {
	return owner.launchApplicationInvocation(ctx, principal, surface, documentProtocol{}, false, false)
}

func (owner *Owner) launchApplicationInvocation(ctx context.Context, principal [32]byte, surface execution.Surface, protocol workerProtocol, publisher, reader bool) (_ *Invocation, result error) {
	if owner == nil || ctx == nil || ctx.Err() != nil {
		return nil, errors.New("execution launch is unavailable")
	}
	if reader && (publisher || surface != execution.Connection) {
		return nil, errors.New("reader invocation purpose is invalid")
	}
	capability, err := owner.authority.Admit(principal, surface)
	if err != nil {
		return nil, err
	}
	session, err := owner.supervisor.Activate(ctx, capability, principal, surface)
	if err != nil {
		return nil, err
	}
	defer func() {
		if result != nil {
			result = errors.Join(result, session.Close())
		}
	}()
	job, err := session.BeginJob()
	if err != nil {
		return nil, err
	}
	var readerCaller context.Context
	if reader {
		readerCaller = ctx
	}
	invocation, err := owner.launchInitializedJob(job, surface, protocol, publisher, readerCaller)
	if err != nil {
		return nil, err
	}
	if publisher && surface == execution.Administration {
		invocation.administration = AdministrationContext{session: session}
	}
	return invocation, nil
}

func (owner *Owner) launchInitializedJob(job *execution.Job, surface execution.Surface, protocol workerProtocol, publisher bool, readerCaller context.Context) (_ *Invocation, result error) {
	defer measurement.Begin(runtimeevent.ExecutionLaunch).End()

	bounded, cancel := context.WithTimeout(job.Context(), 15*time.Second)
	defer cancel()
	if err := owner.gate.acquire(bounded); err != nil {
		// This Job has no original worker to clean up. A terminal gate
		// refusal belongs to the launch attempt, and its cleanup is clean.
		job.Retire()
		return nil, errors.Join(err, job.Finish(nil))
	}
	var activation *worker.Activation
	var joinWorker func() error
	var grant *execution.Authority
	var lease *execution.ActiveSession
	var stop func() bool
	transferred := false
	callbackDone := make(chan struct{})
	defer func() {
		if transferred {
			return
		}
		job.Retire()
		if grant != nil {
			grant.Close()
		}
		if lease != nil {
			lease.Release()
		}
		if stop != nil && !stop() {
			<-callbackDone
		}
		var physical error
		if joinWorker == nil && activation != nil && activation.Queued {
			// The queued worker has no verified cleanup scope. Keep the launch
			// cause in the first physical failure even if attachment close fails.
			physical = errors.Join(result, errOriginalActivationCleanupUnverified)
			result = nil
		}
		if activation != nil && activation.Attachment != nil {
			if err := activation.Attachment.Close(); err != nil {
				physical = errors.Join(physical, err)
				job.FailCleanup(physical)
			}
		}
		if joinWorker != nil {
			physical = errors.Join(physical, joinWorker())
		}
		result = errors.Join(result, job.Finish(physical))
		owner.gate.complete(physical)
	}()
	if err := job.Check(); err != nil {
		return nil, err
	}
	role := protocol.role(surface)
	activation, err := protocol.activate(bounded, role)
	if err != nil {
		return nil, err
	}
	// Once activation identifies the original worker, its cleanup is owed
	// even if the caller has already canceled the Job before INIT.
	joinWorker, err = owner.pinCleanup(activation.Instance, job.FailCleanup)
	if err != nil {
		return nil, err
	}
	if err := job.ClaimLifetime(); err != nil {
		return nil, err
	}
	stop = context.AfterFunc(job.Context(), func() { defer close(callbackDone); _ = activation.Attachment.Close() })
	if err := activation.Artifact.Verify(); err != nil {
		return nil, err
	}
	deadline, _ := bounded.Deadline()
	if err := activation.Attachment.SetDeadline(deadline); err != nil {
		return nil, err
	}
	if err := protocol.initialize(bounded, activation.Attachment, job.Nonce(), role); err != nil {
		return nil, err
	}
	if err := activation.Artifact.Verify(); err != nil {
		return nil, err
	}
	current, err := protocol.observe(bounded, activation.Instance.Name, role)
	if err != nil || current != activation.Instance {
		return nil, errors.Join(errors.New("original worker changed after READY"), err)
	}
	if err := errors.Join(job.Check(), bounded.Err()); err != nil {
		return nil, err
	}
	var principal, generation [32]byte
	if _, err := rand.Read(principal[:]); err != nil || principal == [32]byte{} {
		return nil, errors.New("worker Principal is unavailable")
	}
	if _, err := rand.Read(generation[:]); err != nil || generation == [32]byte{} {
		return nil, errors.New("worker Grant is unavailable")
	}
	grant, err = execution.New(execution.Config{ID: generation, Grants: []execution.Grant{{Principal: principal, Surface: execution.Connection}}})
	if err != nil {
		return nil, err
	}
	capability, err := grant.Admit(principal, execution.Connection)
	if err != nil {
		return nil, err
	}
	lease, _, err = grant.Activate(job.Context(), capability, principal, execution.Connection)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(job.Check(), lease.Context().Err(), bounded.Err()); err != nil {
		return nil, err
	}
	if err := activation.Attachment.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	invocation := &Invocation{job: job, activation: activation, joinWorker: joinWorker, grant: grant, lease: lease,
		stop: stop, callbackDone: callbackDone, done: make(chan struct{}), publisher: publisher, readerCaller: readerCaller, surface: surface,
		observationDone: make(chan struct{})}
	protocol.startObservation(invocation)
	invocation.beginJoin()
	transferred = true
	// The exact candidate is pinned and privately bound. Sibling activations
	// may now use a new baseline including this live original invocation.
	owner.gate.complete(nil)
	return invocation, nil
}
