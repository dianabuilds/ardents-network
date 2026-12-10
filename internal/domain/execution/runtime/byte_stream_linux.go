//go:build linux

package runtime

import (
	"context"
	"errors"
	"io"

	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
	"github.com/dianabuilds/ardents-network/internal/domain/execution"
	"github.com/dianabuilds/ardents-network/internal/host/worker"
)

type byteStreamProtocol struct{ textWorkerInventory }

// The initialized attachment has one reader, first AwaitHandoff and then the
// byte-stream bridge. Both own the same socket for their respective phase.
type byteStreamAttachment interface {
	io.ReadWriteCloser
	AwaitHandoff(context.Context) error
}

func (byteStreamProtocol) initialize(ctx context.Context, attachment *worker.Attachment, nonce [32]byte, _ string) error {
	return filetransfer.InitializeWorker(ctx, attachment, filetransfer.ByteStreamWorker, nonce, nil)
}

func (byteStreamProtocol) startObservation(invocation *Invocation) {
	invocation.byteStream = true
	input := &byteStreamInput{incoming: make(chan byteStreamExchange)}
	invocation.byteStreamInput = input
	go invocation.observeByteStream(input, invocation.activation.Attachment)
}

func (invocation *Invocation) observeByteStream(input *byteStreamInput, attachment byteStreamAttachment) {
	defer close(invocation.observationDone)
	handoff, interrupt := context.WithCancel(invocation.job.Context())
	defer interrupt()
	observed := make(chan error, 1)
	go func() {
		observed <- attachment.AwaitHandoff(handoff)
	}()
	var exchange byteStreamExchange
	select {
	case err := <-observed:
		// Order the refusal with retirement. An intentional close can also
		// wake the read and must keep its original cancellation.
		invocation.useMu.Lock()
		if invocation.job.Retire() {
			input.setupErr = err
			invocation.observationError = err
		}
		invocation.useMu.Unlock()
		return
	case exchange = <-input.incoming:
		interrupt()
	}
	// Join the sole setup reader and its deadline callback before the bridge
	// can write OPEN or read a frame on this attachment.
	err := <-observed
	if err != nil {
		invocation.useMu.Lock()
		input.setupErr = err
		invocation.useMu.Unlock()
	} else {
		err = errors.Join(invocation.job.Context().Err(), exchange.ctx.Err())
	}
	if err == nil {
		ctx, cancel := context.WithCancel(invocation.job.Context())
		finished := make(chan struct{})
		stop := context.AfterFunc(exchange.ctx, func() { defer close(finished); cancel() })
		err = filetransfer.BridgeByteStreamWorker(ctx, attachment, exchange.local, exchange.remote)
		if !stop() {
			<-finished
		}
		cancel()
	}
	invocation.observationError = err
	if err != nil {
		invocation.job.Retire()
	}
	exchange.done <- err
}

// launchByteStream initializes the already verified worker through its fixed
// role entrypoint. The local authority still admits the original surface.
func (owner *Owner) launchByteStream(ctx context.Context, principal [32]byte, surface execution.Surface) (*Invocation, error) {
	switch surface {
	case execution.Connection, execution.Administration:
		return owner.launchApplicationInvocation(ctx, principal, surface, byteStreamProtocol{}, surface == execution.Administration, surface == execution.Connection)
	default:
		return nil, errors.New("byte-stream worker surface is invalid")
	}
}

// LaunchByteStreamReader admits the fixed Connection surface for a reader.
func (owner *Owner) LaunchByteStreamReader(ctx context.Context, principal [32]byte) (*Invocation, error) {
	return owner.launchByteStream(ctx, principal, execution.Connection)
}

// LaunchByteStreamPublisher admits the fixed Administration surface for publication.
func (owner *Owner) LaunchByteStreamPublisher(ctx context.Context, principal [32]byte) (*Invocation, error) {
	return owner.launchByteStream(ctx, principal, execution.Administration)
}
