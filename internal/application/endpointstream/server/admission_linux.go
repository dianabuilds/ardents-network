//go:build linux

package server

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

// ServeAttachment admits one Reader or Publisher on the original local socket.
// The opener owns authorization. ServeAttachment returns the original closed
// Stream and its full Close result, including a late Stream refused during setup.
func ServeAttachment(parent context.Context, local *net.UnixConn, deadline time.Time, open func(context.Context) (endpointstream.Stream, error)) (endpointstream.Stream, error) {
	closed, result, refusal := serveAttachment(parent, local, deadline, open)
	if refusal != nil {
		_ = WriteSetupRefusal(local, refusal)
	}
	return closed, result
}

func serveAttachment(parent context.Context, local *net.UnixConn, deadline time.Time, open func(context.Context) (endpointstream.Stream, error)) (closed endpointstream.Stream, result, refusal error) {
	stream, cancel, err := openAttachment(parent, setupSocket{local}, deadline, open, func(original endpointstream.Stream, err error) {
		closed, result = original, err
	})
	if err != nil {
		return closed, result, err
	}
	defer cancel()
	return stream, ServeStream(parent, local, stream, true), nil
}

type setupPeer interface {
	io.Reader
	SetDeadline(time.Time) error
	SetReadDeadline(time.Time) error
	prepareTransfer(time.Time) error
	Close() error
}

type setupSocket struct{ *net.UnixConn }

var errEarlyInput = errors.New("unexpected local Application input before setup")

// An interrupted read can time out even with data or EOF already queued.
// Check once with the monitor joined, before handing the socket to ServeStream.
func (peer setupSocket) prepareTransfer(deadline time.Time) error {
	if err := peer.SetDeadline(deadline); err != nil {
		return err
	}
	raw, err := peer.SyscallConn()
	if err != nil {
		return err
	}
	var readErr error
	err = raw.Control(func(fd uintptr) {
		var b [1]byte
		for {
			n, _, err := syscall.Recvfrom(int(fd), b[:], syscall.MSG_PEEK|syscall.MSG_DONTWAIT)
			switch err {
			case syscall.EINTR:
				continue
			case syscall.EAGAIN:
				return
			case nil:
				readErr = io.EOF
				if n > 0 {
					readErr = errEarlyInput
				}
			default:
				readErr = err
			}
			return
		}
	})
	if readErr != nil {
		return errors.Join(context.Canceled, readErr, err)
	}
	return err
}

func openAttachment(parent context.Context, local setupPeer, deadline time.Time, open func(context.Context) (endpointstream.Stream, error), joined func(endpointstream.Stream, error)) (endpointstream.Stream, context.CancelFunc, error) {
	if !time.Now().Before(deadline) {
		return nil, nil, context.DeadlineExceeded
	}
	if err := local.SetDeadline(deadline); err != nil {
		return nil, nil, err
	}
	ctx, cancelWithCause := context.WithCancelCause(parent)
	cancel := func() { cancelWithCause(context.Canceled) }
	setupDone := make(chan struct{})
	setupTimer := time.AfterFunc(time.Until(deadline), func() {
		cancelWithCause(context.DeadlineExceeded)
		close(setupDone)
	})
	interrupt := make(chan struct{})
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		var unexpected [1]byte
		n, err := local.Read(unexpected[:])
		if n != 0 {
			cancelWithCause(errors.Join(context.Canceled, errEarlyInput, err))
			return
		}
		var networkErr net.Error
		if errors.As(err, &networkErr) && networkErr.Timeout() {
			if !time.Now().Before(deadline) {
				cancelWithCause(context.DeadlineExceeded)
				return
			}
			select {
			case <-interrupt:
				return
			default:
			}
		}
		cancelWithCause(errors.Join(context.Canceled, err))
	}()
	stream, openErr := open(ctx)
	close(interrupt)
	interruptErr := local.SetReadDeadline(time.Now())
	if interruptErr != nil {
		cancelWithCause(interruptErr)
		interruptErr = errors.Join(interruptErr, local.Close())
	}
	<-monitorDone
	var transferErr error
	if openErr == nil && stream != nil && ctx.Err() == nil {
		originalDeadline, _ := parent.Deadline()
		transferErr = local.prepareTransfer(originalDeadline)
	}
	if !setupTimer.Stop() {
		<-setupDone
	} else if !time.Now().Before(deadline) {
		cancelWithCause(context.DeadlineExceeded)
	}
	if openErr != nil || stream == nil || ctx.Err() != nil || transferErr != nil {
		callerCause := context.Cause(ctx)
		setupErr := errors.Join(openErr, callerCause, interruptErr, transferErr)
		if setupErr == nil {
			setupErr = errors.New("local Application setup did not return a stream")
		}
		var joinedSetup interface{ SetupFailureCause() error }
		if errors.As(openErr, &joinedSetup) {
			refusal := errors.Join(joinedSetup.SetupFailureCause(), callerCause)
			setupErr = setupCleanupError{cause: setupErr, outcome: classifySetupRefusal(refusal)}
		}
		cancel()
		return nil, nil, closeRefusedAttachment(stream, setupErr, joined)
	}
	return stream, cancel, nil
}

// setupCleanupError keeps the complete local cause while freezing the wire
// classification before raw cleanup errors are joined.
type setupCleanupError struct {
	cause   error
	outcome endpointstream.Outcome
}

func (failure setupCleanupError) Error() string { return failure.cause.Error() }
func (failure setupCleanupError) Unwrap() error { return failure.cause }

func closeRefusedAttachment(stream endpointstream.Stream, setupErr error, joined func(endpointstream.Stream, error)) error {
	if stream == nil {
		return setupErr
	}
	cleanupErr := stream.Close()
	joined(stream, cleanupErr)
	if cleanupErr == nil {
		return setupErr
	}
	return setupCleanupError{cause: errors.Join(setupErr, cleanupErr), outcome: classifySetupRefusal(setupErr)}
}

// classifySetupRefusal freezes setup classification before cleanup errors join.
func classifySetupRefusal(cause error) endpointstream.Outcome {
	var cleanup setupCleanupError
	if errors.As(cause, &cleanup) {
		return cleanup.outcome
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		return endpointstream.Outcome{Class: endpointstream.LocalTimeout, Reason: "local Application setup timed out"}
	}
	if errors.Is(cause, context.Canceled) {
		return endpointstream.Outcome{Class: endpointstream.LocalCancellation, Reason: "local Application setup was cancelled"}
	}
	var classified endpointstream.SetupRefusalError
	if errors.As(cause, &classified) {
		return classified.Outcome()
	}
	return endpointstream.Outcome{Class: endpointstream.ServiceUnavailable, Reason: "Endpoint could not open the selected Target Link"}
}
