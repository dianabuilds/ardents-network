package runtime

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/execution"
	"github.com/dianabuilds/ardents-network/internal/host/worker"
)

func TestPreparationRefusesBeforeActivationWithoutExactLiveGrant(t *testing.T) {
	owner, err := New(execution.Config{ID: [32]byte{1}, Grants: []execution.Grant{{Principal: [32]byte{2}, Surface: execution.Connection}}})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, test := range []struct {
		ctx       context.Context
		principal [32]byte
		surface   execution.Surface
	}{
		{ctx, [32]byte{2}, execution.Connection},
		{t.Context(), [32]byte{3}, execution.Connection},
		{t.Context(), [32]byte{2}, execution.Administration},
	} {
		if prepared, err := owner.Prepare(test.ctx, test.principal, test.surface); prepared != nil || err == nil {
			t.Fatal("unadmitted preparation launched")
		}
	}
	if len(launchGate.slot) != 0 {
		t.Fatal("pre-admission refusal touched fixed activation inventory")
	}
}

type canceledReaderActivation struct {
	documentProtocol
	instance worker.Instance
	cancel   context.CancelFunc
	initSent bool
}

func (protocol *canceledReaderActivation) activate(context.Context, string) (*worker.Activation, error) {
	// The native observation succeeded. Deliver the caller's cancellation as
	// the result returns, before the launcher can claim the Job for INIT.
	defer protocol.cancel()
	return &worker.Activation{Queued: true, Instance: protocol.instance}, nil
}

func (protocol *canceledReaderActivation) initialize(context.Context, *worker.Attachment, [32]byte, string) error {
	protocol.initSent = true
	return errors.New("unexpected INIT")
}

var readerLaunchPrincipal = [32]byte{2}

func newReaderLaunchOwner(t *testing.T, generation byte) *Owner {
	t.Helper()
	owner, err := New(execution.Config{ID: [32]byte{generation}, Grants: []execution.Grant{{Principal: readerLaunchPrincipal, Surface: execution.Connection}}})
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

var errActivationReached = errors.New("test activation boundary reached")

type readerActivationBoundary struct {
	documentProtocol
	activations, inits int
}

func (boundary *readerActivationBoundary) activate(context.Context, string) (*worker.Activation, error) {
	boundary.activations++
	return nil, errActivationReached
}

func (boundary *readerActivationBoundary) initialize(context.Context, *worker.Attachment, [32]byte, string) error {
	boundary.inits++
	return errors.New("unexpected INIT")
}

func launchTestReader(t *testing.T, owner *Owner, ctx context.Context, protocol workerProtocol) error {
	t.Helper()
	invocation, err := owner.launchApplicationInvocation(ctx, readerLaunchPrincipal, execution.Connection, protocol, false, true)
	if invocation != nil {
		t.Errorf("unexpected qualified invocation: %p (close: %v)", invocation, invocation.Close())
	}
	return err
}

func TestCanceledReaderLaunchJoinsActivatedWorker(t *testing.T) {
	for _, test := range []struct {
		name    string
		joinErr error
	}{
		{"joined", nil},
		{"failed-join", syscall.EBUSY},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Each isolated case shares one gate across its owners for its whole lifetime.
				gate := newWorkerLaunchGate()
				owner := newReaderLaunchOwner(t, 1)
				owner.gate = gate
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				protocol := &canceledReaderActivation{cancel: cancel, instance: worker.Instance{
					Name: "reader-1", Role: "reader", PID: 17, UID: 23, Invocation: [16]byte{4},
				}}
				allowJoin := make(chan struct{})
				var joining bool
				owner.pinCleanup = func(instance worker.Instance, firstFailure func(error)) (func() error, error) {
					if instance != protocol.instance {
						t.Errorf("pinned a different worker: %+v", instance)
					}
					return func() error {
						firstFailure(test.joinErr)
						joining = true
						<-allowJoin
						return test.joinErr
					}, nil
				}
				var launchErr error
				var returned bool
				go func() {
					launchErr = launchTestReader(t, owner, ctx, protocol)
					returned = true
				}()
				synctest.Wait()
				if !joining || returned || len(gate.slot) != 1 {
					t.Errorf("before original scope joined: joining=%t returned=%t slot=%d", joining, returned, len(gate.slot))
				}

				checkReaderGateWaiters(t, gate, allowJoin, test.joinErr)
				if !returned || launchErr == nil || !strings.Contains(launchErr.Error(), "execution lifetime is unavailable or claimed") || protocol.initSent {
					t.Errorf("original Reader: returned=%t err=%v INIT=%t", returned, launchErr, protocol.initSent)
				}
				capability, admitErr := owner.authority.Admit(readerLaunchPrincipal, execution.Connection)
				if (admitErr != nil) != (test.joinErr != nil) {
					t.Errorf("original Owner admission after join: %v", admitErr)
				}
				if test.joinErr == nil && admitErr == nil {
					next, err := owner.supervisor.Activate(t.Context(), capability, readerLaunchPrincipal, execution.Connection)
					if err != nil {
						t.Errorf("next Reader admission failed: %v", err)
					} else if err := next.Close(); err != nil {
						t.Errorf("next Reader session close failed: %v", err)
					}
				}
				if err := owner.Close(); !errors.Is(err, test.joinErr) || (test.joinErr != nil && !errors.Is(launchErr, test.joinErr)) {
					t.Errorf("original Owner did not retain its cleanup result: launch=%v close=%v", launchErr, err)
				}
			})
		})
	}
}

func checkReaderGateWaiters(t *testing.T, gate *workerLaunchGate, allowJoin chan struct{}, physical error) {
	t.Helper()
	timed := newReaderLaunchOwner(t, 2)
	timed.gate = gate
	boundary := &readerActivationBoundary{}
	started := time.Now()
	err := launchTestReader(t, timed, t.Context(), boundary)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) != 15*time.Second || boundary.activations != 0 || boundary.inits != 0 {
		t.Errorf("live slot timeout: err=%v elapsed=%v worker calls=%+v", err, time.Since(started), boundary)
	}
	if err := timed.Close(); err != nil {
		t.Errorf("timed-out Owner recorded a cleanup failure: %v", err)
	}

	cancelledCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Two live waiters must see the same terminal cause. A third cancels while
	// the original owner still owes physical join.
	var waiters [3]struct {
		owner    *Owner
		protocol readerActivationBoundary
		returned bool
		result   error
	}
	before := time.Now()
	for i, ctx := range []context.Context{t.Context(), t.Context(), cancelledCtx} {
		waiter := &waiters[i]
		waiter.owner = newReaderLaunchOwner(t, byte(i+3))
		waiter.owner.gate = gate
		go func() {
			waiter.result = launchTestReader(t, waiter.owner, ctx, &waiter.protocol)
			waiter.returned = true
		}()
	}
	synctest.Wait()
	for i, waiter := range waiters {
		if waiter.returned || waiter.protocol.activations != 0 || waiter.protocol.inits != 0 {
			t.Errorf("waiter %d before join: returned=%t, err=%v, Activate=%d, INIT=%d", i, waiter.returned, waiter.result, waiter.protocol.activations, waiter.protocol.inits)
		}
	}
	cancel()
	synctest.Wait()
	cancelled := waiters[2]
	if !cancelled.returned || !errors.Is(cancelled.result, context.Canceled) || cancelled.protocol.activations != 0 || cancelled.protocol.inits != 0 {
		t.Errorf("cancelled waiter before join: returned=%t, err=%v, Activate=%d, INIT=%d", cancelled.returned, cancelled.result, cancelled.protocol.activations, cancelled.protocol.inits)
	}
	if err := cancelled.owner.Close(); err != nil {
		t.Errorf("cancelled waiter recorded a cleanup failure: %v", err)
	}
	close(allowJoin)
	synctest.Wait()
	want, wantActivations, wantSlot := errActivationReached, 1, 0
	if physical != nil {
		want, wantActivations, wantSlot = physical, 0, 1
	}
	for i, waiter := range waiters[:2] {
		if !waiter.returned || !errors.Is(waiter.result, want) || waiter.protocol.activations != wantActivations || waiter.protocol.inits != 0 {
			t.Errorf("waiter %d after join: returned=%t, err=%v, Activate=%d, INIT=%d (want %v and %d activations)", i, waiter.returned, waiter.result, waiter.protocol.activations, waiter.protocol.inits, want, wantActivations)
		}
		if waiter.returned {
			if err := waiter.owner.Close(); err != nil {
				t.Errorf("waiter %d recorded a cleanup failure: %v", i, err)
			}
		}
	}
	for generation := byte(6); generation <= 7; generation++ {
		next := newReaderLaunchOwner(t, generation)
		next.gate = gate
		boundary := &readerActivationBoundary{}
		err := launchTestReader(t, next, t.Context(), boundary)
		if !errors.Is(err, want) || boundary.activations != wantActivations || boundary.inits != 0 {
			t.Errorf("later Owner %d: err=%v, worker calls=%+v; want %v and %d activations", generation, err, boundary, want, wantActivations)
		}
		if err := next.Close(); err != nil {
			t.Errorf("later Owner %d recorded a cleanup failure: %v", generation, err)
		}
	}
	if elapsed := time.Since(before); elapsed != 0 || len(gate.slot) != wantSlot {
		t.Errorf("join and attempts took %v, held slots=%d; want 0 elapsed and %d held slots", elapsed, len(gate.slot), wantSlot)
	}
}
