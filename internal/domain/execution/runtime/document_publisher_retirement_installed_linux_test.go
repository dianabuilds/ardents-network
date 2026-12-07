//go:build linux && document_worker_installed

package runtime

import (
	"context"
	"errors"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/execution"
	"github.com/dianabuilds/ardents-network/internal/host/worker"
)

type publisherRetirementSource struct {
	readStarted chan struct{}
	finishRead  <-chan struct{}
	fail        bool
}

func (source publisherRetirementSource) ReadAt(block []byte, _ int64) (int, error) {
	close(source.readStarted)
	if source.fail {
		return 0, syscall.EIO
	}
	<-source.finishRead
	return copy(block, "ok"), nil
}

type publisherRetirementService struct {
	*installedSnapshotStream
	closing, closed chan struct{}
	finish          <-chan struct{}
	once            sync.Once
	physical        error
}

func (service *publisherRetirementService) Joined() <-chan struct{} { return service.closed }

func (service *publisherRetirementService) JoinedCleanup() error { return service.physical }

func (service *publisherRetirementService) Close() error {
	service.once.Do(func() {
		close(service.closing)
		<-service.finish
		_ = service.installedSnapshotStream.Close()
		close(service.closed)
	})
	return context.Canceled
}

func waitPublisherRetirement(t *testing.T, ctx context.Context, signal <-chan struct{}, step string) {
	t.Helper()
	select {
	case <-signal:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for %s: %v", step, ctx.Err())
	}
}

// A real installed Publisher serves the exact Invocation through the normal
// operation handoff. The source and Service isolate the failure and retirement
// order. A worker join fault is supplied only after the original native join.
func TestInstalledPublisherSnapshotRetirement(t *testing.T) {
	for _, test := range []struct {
		name        string
		readFailure bool
		retireFirst bool
		serviceErr  error
		workerErr   error
	}{
		{name: "read-before-retire", readFailure: true},
		{name: "retire-before-service-join", readFailure: true, retireFirst: true},
		{name: "joined-service-before-retire", readFailure: true, serviceErr: syscall.ENOSPC},
		{name: "retire-before-service-and-worker-join", readFailure: true, retireFirst: true, serviceErr: syscall.ENOSPC, workerErr: syscall.ENFILE},
		{name: "independent-worker-join", readFailure: true, retireFirst: true, workerErr: syscall.ENFILE},
		{name: "clean-cancellation", retireFirst: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			principal := [32]byte{2}
			owner, err := New(execution.Config{ID: [32]byte{1}, Grants: []execution.Grant{{Principal: principal, Surface: execution.Administration}}})
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			workerJoined := make(chan struct{})
			pin := owner.pinCleanup
			owner.pinCleanup = func(instance worker.Instance, notify func(error)) (func() error, error) {
				join, err := pin(instance, notify)
				if err != nil {
					return nil, err
				}
				return func() error {
					if err := join(); err != nil {
						return err
					}
					close(workerJoined)
					return test.workerErr
				}, nil
			}

			readDone, serviceDone := make(chan struct{}), make(chan struct{})
			finishRead := sync.OnceFunc(func() { close(readDone) })
			finishService := sync.OnceFunc(func() { close(serviceDone) })
			source := publisherRetirementSource{readStarted: make(chan struct{}), finishRead: readDone, fail: test.readFailure}
			invocation, err := owner.LaunchSnapshotPublisher(ctx, principal, source, 2)
			if err != nil {
				t.Fatal(err)
			}
			defer invocation.Close()
			operation, err := invocation.BeginOperation(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer operation.Close()
			defer finishRead()
			defer finishService()

			contract, err := operation.BindByteTransfer()
			if err != nil {
				t.Fatal(err)
			}
			service := &publisherRetirementService{
				installedSnapshotStream: newInstalledSnapshotStream(2),
				closing:                 make(chan struct{}), closed: make(chan struct{}),
				finish: serviceDone, physical: test.serviceErr,
			}
			if transferred, err := operation.DeliverPublisherStream(ctx, contract, service); err != nil || !transferred {
				t.Fatalf("Publisher handoff = %v, %v", transferred, err)
			}
			waitPublisherRetirement(t, ctx, source.readStarted, "source ReadAt")
			if test.readFailure {
				waitPublisherRetirement(t, ctx, service.closing, "Service Close after read failure")
				if err := invocation.job.Context().Err(); err != nil {
					t.Fatalf("Job retired before the ordering control: %v", err)
				}
			}
			result := make(chan error, 1)
			if test.retireFirst {
				go func() { result <- invocation.Close() }()
				waitPublisherRetirement(t, ctx, invocation.job.Context().Done(), "Job retirement")
				waitPublisherRetirement(t, ctx, service.closing, "original Service Close")
				if _, joined := invocation.CleanupResult(); joined {
					t.Fatal("Invocation published cleanup before Service joined")
				}
			}
			finishRead()
			finishService()
			waitPublisherRetirement(t, ctx, invocation.observationDone, "Publisher observation")
			operation.Close()
			observed := invocation.Close()
			if test.retireFirst {
				select {
				case first := <-result:
					if first != observed {
						t.Errorf("Close replaced the retained result: first %v, repeated %v", first, observed)
					}
				case <-ctx.Done():
					t.Fatal("original Invocation.Close did not join")
				}
			}
			if repeated := invocation.Close(); repeated != observed {
				t.Errorf("Close replaced the retained result: %v, %v", observed, repeated)
			}

			if errors.Is(observed, syscall.EIO) != test.readFailure {
				t.Errorf("Invocation.Close = %v, expected original read EIO: %v", observed, test.readFailure)
			}
			physical, joined := invocation.CleanupResult()
			if !joined || errors.Is(physical, syscall.EIO) || errors.Is(physical, context.Canceled) {
				t.Errorf("physical cleanup contains use, cancellation, or incomplete join: %v, %v", physical, joined)
			}
			for _, expected := range []struct{ cause, want error }{
				{syscall.ENOSPC, test.serviceErr},
				{syscall.ENFILE, test.workerErr},
			} {
				present := expected.want != nil
				if errors.Is(observed, expected.cause) != present || errors.Is(physical, expected.cause) != present {
					t.Errorf("cause %v missing or unexpected (want %v): Close=%v, physical=%v", expected.cause, present, observed, physical)
				}
			}
			if !test.readFailure && (observed != nil || physical != nil || !invocation.CompletedCurrent()) {
				t.Errorf("clean retirement = %v, physical = %v, completed-current = %v", observed, physical, invocation.CompletedCurrent())
			}
			select {
			case <-workerJoined:
			default:
				t.Error("Invocation reported completion before a successful original native join")
			}

			if service.response.Len() != 0 {
				t.Errorf("Service received %d bytes after the read refusal or controlled cancellation", service.response.Len())
			}
			waitPublisherRetirement(t, ctx, service.closed, "original physical Service join")
		})
	}
}
