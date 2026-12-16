package hosting

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
)

// Budget owns access to one shared durable host budget. All local owners must
// use the installation's same root. Opening it never initializes or resets it.
// The runtime adapter reads the named host interfaces, including control,
// retransmission and other processes; these totals are not Application bytes.
type Budget struct{ *budgetState }

type budgetState struct {
	periodJournal
	uncertainty       context.Context
	reportUncertainty context.CancelCauseFunc
	gate              chan struct{}
	measure           func([]string) (counters.Reading, error)
	now               func() time.Time
	closed            bool
	closeErr          error
}

// Initialize explicitly creates a new local period from operator inputs.
// It never resets an existing directory, including an incomplete initialization.
func Initialize(root string, policy Policy) error {
	if !counters.Supported() {
		return ErrUnsupportedPlatform
	}
	if _, err := policy.limit(); err != nil {
		return errors.Join(ErrInvalid, err)
	}
	reading, err := counters.Read(policy.Interfaces)
	if err != nil {
		return err
	}
	return initializeHosting(root, policy, reading, time.Now().UTC())
}

// InitializeContext checks cancellation before starting the one-use
// initialization. Once started, it joins the durable initialization exactly as
// Initialize does, even if the caller's context is canceled in the meantime.
func InitializeContext(ctx context.Context, root string, policy Policy) error {
	if ctx == nil {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return Initialize(root, policy)
}

// Open reopens the same locally installed accounting root. Node or
// Endpoint identities, listeners and job contexts do not select another budget.
func Open(root string) (*Budget, error) {
	return openHosting(root, counters.Read, hostingNow)
}

func hostingNow() time.Time { return time.Now().UTC() }

func openHosting(path string, measure func([]string) (counters.Reading, error), now func() time.Time) (*Budget, error) {
	owner, err := bindBudget(path, measure, now)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := owner.Observe(ctx); err != nil {
		return nil, errors.Join(err, owner.Close())
	}
	return owner, nil
}

// bindBudget pins the directory for the lifetime of this handle. Its caller
// selects the first transaction: startup observes unconditionally, SampleRoot
// can reuse a recent confirmed observation.
func bindBudget(path string, measure func([]string) (counters.Reading, error), now func() time.Time) (*Budget, error) {
	if !counters.Supported() {
		return nil, ErrUnsupportedPlatform
	}
	if measure == nil || now == nil {
		return nil, errors.New("hosting observation is unavailable")
	}
	root, err := openHostingRoot(path)
	if err != nil {
		return nil, err
	}
	uncertainty, report := context.WithCancelCause(context.Background())
	owner := &Budget{&budgetState{
		uncertainty: uncertainty, reportUncertainty: report,
		periodJournal: periodJournal{root: root, syncFile: (*os.File).Sync},
		gate:          make(chan struct{}, 1),
		measure:       measure,
		now:           now,
	}}
	owner.gate <- struct{}{}
	return owner, nil
}

// Observe durably charges the new interface-counter delta before returning a
// pressure decision. Ambiguous counters or storage require drain, never a reset.
func (owner *Budget) Observe(ctx context.Context) (Observation, error) {
	state, observation, err := owner.transact(ctx, 0, nil)
	if err == nil {
		err = ctx.Err()
		if owner.now().Before(state.Observed) {
			err = errors.Join(err, errors.New("hosting observation moved backward at transfer"))
		}
	}
	if err != nil {
		return Observation{Protect: true, Drain: true}, err
	}
	return observation, nil
}

// Uncertainty signals the first ambiguous journal operation on this handle.
// Its cause is retained while the original borrowers finish their returns.
// An unmetered role has no Budget and hence no such signal.
func (owner *Budget) Uncertainty() context.Context {
	if owner == nil || owner.budgetState == nil {
		return context.Background()
	}
	return owner.uncertainty
}

// Close releases this handle only. Unreleased work reservations remain durable.
func (owner *Budget) Close() error {
	if owner == nil || owner.budgetState == nil {
		return nil
	}
	<-owner.gate
	defer func() { owner.gate <- struct{}{} }()
	if !owner.closed {
		owner.closed = true
		owner.closeErr = owner.root.Close()
	}
	return owner.closeErr
}

func (owner *Budget) transact(ctx context.Context, maximumAge time.Duration,
	change func(*checkedPeriod, time.Time) error) (returnedState checkedPeriod, returnedObservation Observation, returnedErr error) {
	defer measurement.Begin(runtimeevent.HostingTransaction).End()
	entered := false
	defer func() {
		// Even a failure before entry invalidates the sample. Once admitted,
		// finish publication before handing the gate to the next transaction.
		if returnedErr != nil {
			measurement.Unavailable(runtimeevent.HostingObservedUsed)
			measurement.Unavailable(runtimeevent.HostingObservedReserved)
			measurement.Unavailable(runtimeevent.HostingObservedRemaining)
		}
		if entered {
			if errors.Is(returnedErr, ErrUncertain) {
				owner.reportUncertainty(returnedErr)
			}
			owner.leave()
		}
	}()

	var empty checkedPeriod
	unavailable := Observation{Protect: true, Drain: true}
	if owner == nil || owner.budgetState == nil || ctx == nil || ctx.Err() != nil {
		if ctx != nil && ctx.Err() != nil {
			return empty, unavailable, ctx.Err()
		}
		return empty, unavailable, errors.New("hosting operation is unavailable")
	}
	if err := owner.enter(ctx); err != nil {
		return empty, unavailable, err
	}
	entered = true
	if owner.closed || ctx.Err() != nil {
		if ctx.Err() != nil {
			return empty, unavailable, ctx.Err()
		}
		return empty, unavailable, errors.New("hosting owner is unavailable")
	}
	var state checkedPeriod
	var refusal error
	if maximumAge > 0 {
		state, refusal = owner.samplePeriod(ctx, maximumAge)
	} else {
		state, refusal = owner.commitPeriod(ctx, change)
	}
	if refusal != nil {
		return empty, unavailable, refusal
	}
	observation := state.observation(owner.now())
	measurement.ObserveLast(runtimeevent.HostingObservedUsed, observation.UsedBytes)
	measurement.ObserveLast(runtimeevent.HostingObservedReserved, observation.ReservedBytes)
	measurement.ObserveLast(runtimeevent.HostingObservedRemaining, observation.RemainingBytes)
	return state, observation, nil
}

func (owner *Budget) enter(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-owner.gate:
		return nil
	default:
	}

	defer measurement.Begin(runtimeevent.HostingWait).End()
	waiters := measurement.Track(runtimeevent.HostingWaiters)
	waiters.Add(1)
	defer waiters.Add(-1)

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-owner.gate:
		return nil
	}
}

func (owner *Budget) leave() { owner.gate <- struct{}{} }
