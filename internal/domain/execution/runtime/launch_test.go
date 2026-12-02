package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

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
	if len(launchGate) != 0 {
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

func TestCanceledReaderLaunchJoinsActivatedWorker(t *testing.T) {
	for _, test := range []struct {
		name    string
		joinErr error
	}{
		{"joined", nil},
		{"failed-join", errors.New("original scope join failed")},
	} {
		t.Run(test.name, func(t *testing.T) {
			if len(launchGate) != 0 {
				t.Fatal("activation slot already held at test start")
			}
			// A failed join intentionally leaves the process-wide slot occupied.
			t.Cleanup(func() {
				select {
				case <-launchGate:
				default:
				}
			})
			synctest.Test(t, func(t *testing.T) {
				principal := [32]byte{2}
				owner, err := New(execution.Config{ID: [32]byte{1}, Grants: []execution.Grant{{Principal: principal, Surface: execution.Connection}}})
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				protocol := &canceledReaderActivation{cancel: cancel, instance: worker.Instance{
					Name: "reader-1", Role: "reader", PID: 17, UID: 23, Invocation: [16]byte{4},
				}}
				var joining bool
				allowJoin := make(chan struct{})
				owner.pinCleanup = func(instance worker.Instance, _ func(error)) (func() error, error) {
					if instance != protocol.instance {
						t.Errorf("pinned a different worker: %+v", instance)
					}
					return func() error {
						joining = true
						<-allowJoin
						return test.joinErr
					}, nil
				}
				var launchErr error
				var invocation *Invocation
				var returned bool
				go func() {
					invocation, launchErr = owner.launchApplicationInvocation(ctx, principal, execution.Connection, protocol, false, true)
					returned = true
				}()
				synctest.Wait()
				if !joining || returned || len(launchGate) != 1 {
					t.Errorf("before original scope joined: joining=%t returned=%t slot=%d", joining, returned, len(launchGate))
				}
				close(allowJoin)
				synctest.Wait()
				if !returned || invocation != nil || launchErr == nil || !strings.Contains(launchErr.Error(), "execution lifetime is unavailable or claimed") || protocol.initSent {
					t.Fatalf("expected refused lifetime before INIT: returned=%t invocation=%p err=%v INIT=%t", returned, invocation, launchErr, protocol.initSent)
				}
				capability, admitErr := owner.authority.Admit(principal, execution.Connection)
				if test.joinErr != nil {
					if !errors.Is(launchErr, test.joinErr) || !errors.Is(owner.Close(), test.joinErr) || admitErr == nil || len(launchGate) != 1 {
						t.Errorf("failed cleanup: launch=%v admission=%v slot=%d", launchErr, admitErr, len(launchGate))
					}
					return
				}
				if admitErr != nil || len(launchGate) != 0 {
					t.Fatalf("after successful cleanup: admission=%v slot=%d", admitErr, len(launchGate))
				}
				next, err := owner.supervisor.Activate(t.Context(), capability, principal, execution.Connection)
				if err != nil {
					t.Fatal("next Reader admission failed:", err)
				}
				if err := errors.Join(next.Close(), owner.Close()); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}
