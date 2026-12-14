//go:build linux || darwin

package publisher

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/instance"
)

var errPublicationAcknowledgement = errors.New("Publisher did not complete registration and Descriptor acknowledgement")

// Publisher serializes local Administration handoffs. Publication
// still owns readiness/refresh/withdrawal and Instance authority; Execution
// owns the original snapshot worker, and Route owns its shared resources.
type Publisher struct {
	ctx         context.Context
	cancel      context.CancelFunc
	local       *executionruntime.Owner
	principal   [32]byte
	plan        Plan
	routePlan   funding.Plan
	routes      *funding.Parents
	authority   funding.Authority
	holder      *stock.Owner
	check       func() error
	failed      context.CancelFunc
	mu          sync.Mutex
	closed      bool
	busy        bool
	withdrawing bool
	pending     *publicationSetup
	staging     *publicationSetup
	active      *published
	flights     sync.WaitGroup
	once        sync.Once
	result      error

	failedSnapshotSetupCleanup error // guarded by mu
	withdrawnSnapshotCleanup   error // guarded by mu
}

type published struct {
	handle    Publication
	operation *executionruntime.Operation
	worker    *executionruntime.Invocation
	snapshot  *snapshotSource
	cancel    context.CancelFunc
	served    chan struct{}
	serveErr  error
	started   bool
	retiring  atomic.Bool
	once      sync.Once
	result    error

	snapshotCleanup error // retained by Close after joining the original file
}

func (owner *Publisher) Publish(context.Context) error {
	return errors.New("document publication requires an authorized snapshot")
}

// PublishByteStream exposes one authenticated exchange with a locally supplied
// Application port. The retained Publication still owns readiness and withdrawal.
func (owner *Publisher) PublishByteStream(caller context.Context, port filetransfer.ByteStreamPort) error {
	if port == nil {
		return errors.New("local byte-stream Application is unavailable")
	}
	return owner.publish(caller, port, nil, nil)
}

func (owner *Publisher) publish(caller context.Context, port filetransfer.ByteStreamPort, source *snapshotSource, prepared *instance.Root) (result error) {
	var pending *publicationSetup
	defer func() {
		if source != nil && result != nil {
			if cleanup := source.close(); cleanup != nil {
				result = withSetupCleanup(result, snapshotCleanupFailure{cleanup})
				// The staging flight covers refusals before pending setup
				// starts. Record the failure before either flight can finish.
				if owner != nil {
					owner.mu.Lock()
					owner.failedSnapshotSetupCleanup = errors.Join(owner.failedSnapshotSetupCleanup, cleanup)
					owner.mu.Unlock()
				}
			}
		}
		result = withSetupCleanup(result, prepared.Close())
		if pending != nil {
			owner.mu.Lock()
			owner.busy = false
			owner.pending = nil
			pending.finish(result)
			owner.mu.Unlock()
			owner.flights.Done()
		}
	}()
	if owner == nil || caller == nil || owner.ctx == nil || owner.local == nil || owner.holder == nil || owner.check == nil || !owner.authority.Available() || !owner.routes.Matches(owner.routePlan) {
		return errors.New("installed Publisher is unavailable")
	}
	if err := errors.Join(caller.Err(), owner.ctx.Err(), owner.check()); err != nil {
		return err
	}
	owner.mu.Lock()
	if err := caller.Err(); err != nil {
		owner.mu.Unlock()
		return err
	}
	if owner.closed || owner.busy || owner.withdrawing || owner.active != nil ||
		owner.staging != nil && (source == nil || source.staging != owner.staging) {
		owner.mu.Unlock()
		return errors.New("installed Publication transition is unavailable")
	}
	owner.busy = true
	pending = newPublicationSetup(owner.ctx)
	owner.pending = pending
	ctx := pending.ctx
	setupCancel := func() { pending.cancel(context.Canceled) }
	owner.flights.Add(1)
	owner.mu.Unlock()
	candidate := &published{cancel: setupCancel, served: make(chan struct{})}
	callbackDone := make(chan struct{})
	stopCaller := context.AfterFunc(caller, func() { defer close(callbackDone); setupCancel() })
	var callerOnce sync.Once
	joinCaller := func() {
		callerOnce.Do(func() {
			if !stopCaller() {
				<-callbackDone
			}
		})
	}
	defer func() {
		joinCaller()
		if result != nil {
			result = errors.Join(result, candidate.Close())
			if candidate.worker != nil {
				physical, _ := candidate.worker.CleanupResult() // Close joined this worker.
				result = withSetupCleanup(result, physical)
			}
		}
	}()
	view, err := owner.authority.Current()
	if err := errors.Join(err, ctx.Err(), owner.check()); err != nil {
		return err
	}
	plan := owner.routePlan
	lifetime := admission.RegistrationClass.Lifetime()
	// The worker retains the original Forward selection. Each REGISTER
	// remains independently capped by registrationEnd.
	if plan.Permission != nil {
		lifetime = admission.ForwardClass.Lifetime()
	}
	plan.Deadline = time.Now().Add(lifetime).UTC().Truncate(time.Second)
	if end := view.ProfileBinding().NotAfter; end.Before(plan.Deadline) {
		plan.Deadline = end
	}
	if end, bounded := ctx.Deadline(); bounded && end.Before(plan.Deadline) {
		plan.Deadline = end.UTC().Truncate(time.Second)
	}
	ctx, deadlineCancel := context.WithDeadline(ctx, plan.Deadline)
	candidate.cancel = func() { setupCancel(); deadlineCancel() }
	if source != nil {
		candidate.worker, err = owner.local.LaunchSnapshotPublisher(ctx, owner.principal, source.openReader(), source.size)
	} else {
		candidate.worker, err = owner.local.LaunchByteStreamPublisher(ctx, owner.principal)
	}
	if err != nil {
		return err
	}
	candidate.operation, err = candidate.worker.BeginOperation(ctx)
	if err != nil {
		return err
	}
	authority := owner.authority
	originalCurrent := authority.Current
	current := func() (network.RuntimeView, error) {
		if err := errors.Join(ctx.Err(), candidate.operation.CheckPublisher()); err != nil {
			return network.RuntimeView{}, err
		}
		view, err := originalCurrent()
		return view, errors.Join(err, ctx.Err(), candidate.operation.CheckPublisher())
	}
	authority = funding.Observe(current, authority.Witness, authority.Presentation)
	private := prepared
	prepared = nil // The composed Publication now owns the original root.
	candidate.handle, err = openPublication(candidate.operation.Context(), owner.plan, plan, authority, owner.holder, candidate.operation, port, private, owner.routes)
	if err != nil {
		return err
	}
	if _, err := candidate.handle.owner.Publish(caller); err != nil {
		return setupFailure{errPublicationAcknowledgement, err}
	}
	if err := errors.Join(caller.Err(), ctx.Err(), owner.check(), candidate.operation.CheckPublisher()); err != nil {
		return err
	}
	// Relinquish setup-only interruption before the successful local handoff;
	// the original Endpoint/worker lifetime remains independently checked.
	joinCaller()
	if err := errors.Join(caller.Err(), ctx.Err()); err != nil {
		return err
	}
	owner.mu.Lock()
	if owner.closed || owner.withdrawing || owner.active != nil || caller.Err() != nil || ctx.Err() != nil {
		owner.mu.Unlock()
		if context.Cause(ctx) == errWithdrawSetup {
			return ctx.Err()
		}
		return errors.New("installed Publication retired before handoff")
	}
	candidate.snapshot = source
	owner.active = candidate
	owner.pending = nil
	candidate.started = true
	go func() {
		candidate.serveErr = candidate.handle.Serve(ctx)
		unexpected := ctx.Err() == nil && !candidate.retiring.Load()
		close(candidate.served)
		if stream, ok := port.(*publishedBytePort); ok {
			result := candidate.Close()
			cleanup, complete := candidate.worker.CleanupResult()
			owner.mu.Lock()
			if owner.active == candidate {
				owner.active = nil
			}
			owner.mu.Unlock()
			stream.finish(result, cleanup)
			if (!complete || cleanup != nil) && owner.failed != nil {
				owner.failed()
			}
			return
		}
		// Join a failed/expired consumer without requiring another local IPC
		// request. Close waits only for the already completed serve loop.
		if !candidate.retiring.Load() {
			_ = candidate.Close()
		}
		if unexpected && owner.failed != nil {
			owner.failed()
		}
	}()
	owner.mu.Unlock()
	return nil
}

func (owner *Publisher) PublishedLink(caller context.Context) (_ string, result error) {
	if caller == nil || owner == nil || owner.ctx == nil || owner.local == nil || owner.check == nil {
		return "", errors.New("installed Publication is unavailable")
	}
	if err := errors.Join(caller.Err(), owner.ctx.Err(), owner.check()); err != nil {
		return "", err
	}
	request, err := owner.local.AdmitAdministration(caller, owner.principal)
	if err != nil {
		return "", err
	}
	defer func() { result = errors.Join(result, request.Close()) }()
	owner.mu.Lock()
	active := owner.active
	closed := owner.closed
	owner.mu.Unlock()
	if closed || active == nil {
		return "", errors.New("installed Publication is unavailable")
	}
	link, err := active.handle.owner.Link(request.Context())
	if checked := errors.Join(err, request.Check(), caller.Err(), owner.ctx.Err(), owner.check()); checked != nil {
		return "", checked
	}
	return link, nil
}

func (owner *Publisher) Withdraw(caller context.Context) (result error) {
	if owner == nil || caller == nil || owner.ctx == nil || owner.local == nil || owner.check == nil {
		return errors.New("installed Publication is unavailable")
	}
	if err := errors.Join(caller.Err(), owner.ctx.Err(), owner.check()); err != nil {
		return err
	}
	request, err := owner.local.AdmitAdministration(caller, owner.principal)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, request.Close()) }()
	owner.mu.Lock()
	if owner.closed || owner.withdrawing {
		owner.mu.Unlock()
		return errors.New("installed Publication transition is unavailable")
	}
	owner.withdrawing = true
	pending, staging, active := owner.pending, owner.staging, owner.active
	owner.active = nil
	if active != nil {
		active.retiring.Store(true)
	}
	if pending != nil {
		pending.cancel(errWithdrawSetup)
	}
	if staging != nil {
		staging.cancel(errWithdrawSetup)
	}
	owner.flights.Add(1)
	owner.mu.Unlock()
	defer func() {
		owner.mu.Lock()
		if active != nil && owner.withdrawnSnapshotCleanup == nil {
			owner.withdrawnSnapshotCleanup = active.snapshotCleanup
		}
		owner.withdrawing = false
		owner.mu.Unlock()
		owner.flights.Done()
	}()
	var setupErr error
	if staging != nil {
		// Staging owns the nested publish call and all its outer cleanup.
		setupErr = staging.withdrawalResult()
	} else if pending != nil {
		setupErr = pending.withdrawalResult()
	}
	if active == nil {
		if staging == nil && pending == nil {
			setupErr = errors.New("installed Publication is unavailable")
		}
		return errors.Join(setupErr, request.Check(), caller.Err(), owner.ctx.Err(), owner.check())
	}
	return errors.Join(setupErr, active.handle.owner.Withdraw(request.Context()), active.Close(), request.Check(), caller.Err(), owner.ctx.Err(), owner.check())
}

func (publication *published) Close() error {
	publication.retiring.Store(true)
	publication.once.Do(func() {
		if !publication.started {
			publication.cancel()
		}
		if publication.handle.owner != nil {
			publication.result = publication.handle.Close()
		}
		if publication.started {
			// Runtime Close first joins any withdrawal already sending on the
			// original Operation. Canceling its parent here earlier aborts it.
			publication.cancel()
		}
		if publication.operation != nil {
			publication.operation.Close()
		}
		if publication.worker != nil {
			publication.result = errors.Join(publication.result, publication.worker.Close())
		}
		// Only a committed Publication starts this consumer; failed setup
		// retains its partial owners without waiting for an absent serve loop.
		if publication.started {
			<-publication.served
			publication.result = errors.Join(publication.result, publication.serveErr)
		}
		if publication.snapshot != nil {
			publication.snapshotCleanup = publication.snapshot.close()
			publication.result = errors.Join(publication.result, publication.snapshotCleanup)
		}
	})
	return publication.result
}

func (owner *Publisher) Close() error {
	if owner == nil {
		return nil
	}
	if owner.cancel != nil {
		owner.cancel()
	}
	owner.once.Do(func() {
		owner.mu.Lock()
		owner.closed = true
		owner.mu.Unlock()
		owner.flights.Wait()
		owner.mu.Lock()
		active := owner.active
		owner.active = nil
		owner.result = errors.Join(owner.failedSnapshotSetupCleanup, owner.withdrawnSnapshotCleanup)
		owner.mu.Unlock()
		if active != nil {
			owner.result = errors.Join(owner.result, active.Close())
		}
	})
	return owner.result
}

// Config binds the original installed participant. This coordinator borrows
// its Execution, Network, Stock and Parents; Close joins only its Publications.
type Config struct {
	Context   context.Context
	Local     *executionruntime.Owner
	Principal [32]byte
	Plan      Plan
	Route     funding.Plan
	Parents   *funding.Parents
	Authority funding.Authority
	Holder    *stock.Owner
	Check     func() error
	Failed    context.CancelFunc
}

// New retains one participant lifetime. Snapshot authority is checked afresh
// through Execution and Publication for each file publication.
func New(c Config) *Publisher {
	ctx, cancel := context.WithCancel(c.Context)
	return &Publisher{ctx: ctx, cancel: cancel, local: c.Local, principal: c.Principal, plan: c.Plan,
		routePlan: c.Route, routes: c.Parents, authority: c.Authority, holder: c.Holder, check: c.Check, failed: c.Failed}
}
