package client

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"syscall"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

// setupCancellation owns a local transport until Dial transfers that ownership
// to the opened Stream. The handoff and cancellation compete under one lock,
// so an already-started cancellation cannot be lost between the accepted status
// and the returned Stream.
type setupCancellation struct {
	mu        sync.Mutex
	closeDone chan struct{}
	cancel    func()
}

func (guard *setupCancellation) close() {
	guard.mu.Lock()
	if done := guard.closeDone; done != nil {
		guard.mu.Unlock()
		<-done
		return
	}
	done := make(chan struct{})
	guard.closeDone = done
	cancel := guard.cancel
	guard.mu.Unlock()
	cancel()
	close(done)
}

func (guard *setupCancellation) handoff(cancel func()) bool {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	if guard.closeDone != nil {
		return false
	}
	guard.cancel = cancel
	return true
}

// Dial requests one Target Link and returns no Target, State, Entry, Route,
// credential, or administration handle.
func Dial(ctx context.Context, path string, destination endpointstream.Request) (endpointstream.Stream, error) {
	return DialWithSetupDeadline(ctx, path, destination, time.Time{})
}

// DialWithSetupDeadline opens the stream by the earlier of setupDeadline and
// the caller deadline. A zero setupDeadline adds no limit. The opened stream
// retains the lifetime of ctx.
func DialWithSetupDeadline(ctx context.Context, path string, destination endpointstream.Request, setupDeadline time.Time) (endpointstream.Stream, error) {
	if ctx == nil || path == "" {
		return nil, errors.New("local Application dial input is invalid")
	}
	request, err := endpointstream.EncodeRequest(destination)
	if err != nil {
		return nil, errors.New("local Application dial input is invalid")
	}
	return dialLocalStream(ctx, path, request, setupDeadline)
}

// DialPublishedStream requests the fixed byte-stream profile through local
// Service Administration. Its established exchange uses the same byte frames.
func DialPublishedStream(ctx context.Context, path string) (endpointstream.Stream, error) {
	if ctx == nil || path == "" {
		return nil, errors.New("local Application dial input is invalid")
	}
	return dialLocalStream(ctx, path, []byte(endpointstream.PublishByteStreamRequest), time.Now().Add(endpointstream.PublisherSetupTimeout))
}

func dialLocalStream(ctx context.Context, path string, request []byte, setupDeadline time.Time) (endpointstream.Stream, error) {
	if deadline, ok := ctx.Deadline(); ok && (setupDeadline.IsZero() || deadline.Before(setupDeadline)) {
		setupDeadline = deadline
	}
	raw, err := (&net.Dialer{Deadline: setupDeadline}).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, setupError(ctx, setupDeadline, err)
	}
	guard := &setupCancellation{cancel: func() { _ = raw.Close() }}
	stopCancellation := context.AfterFunc(ctx, guard.close)
	setupOwnsTransport := true
	defer func() {
		if setupOwnsTransport {
			// Stopping AfterFunc does not join a callback already running.
			// A second socket Close would not wait for the first one either.
			stopCancellation()
			guard.close()
		}
	}()
	connection, ok := raw.(*net.UnixConn)
	if !ok {
		return nil, errors.New("local Application attachment is not a Unix connection")
	}
	if err := connection.SetDeadline(setupDeadline); err != nil {
		return nil, setupError(ctx, setupDeadline, err)
	}
	if _, err := connection.Write(request); err != nil {
		return nil, setupError(ctx, setupDeadline, err)
	}
	var status [1]byte
	if _, err := io.ReadFull(connection, status[:]); err != nil {
		return nil, setupError(ctx, setupDeadline, errors.New("local Application Connection is unavailable"))
	}
	if status[0] != 1 {
		outcome, refusalErr := endpointstream.ReadRefusal(connection)
		if refusalErr != nil {
			return nil, setupError(ctx, setupDeadline, errors.New("local Application Connection is unavailable"))
		}
		return nil, setupError(ctx, setupDeadline, endpointstream.Refuse(outcome))
	}
	if err := connection.SetDeadline(time.Time{}); err != nil {
		return nil, setupError(ctx, setupDeadline, err)
	}
	opened := newClientWithStop(unixStreamTransport{connection}, stopCancellation)
	opened.directionalEOF = true
	if !guard.handoff(func() { _ = opened.Close() }) {
		return nil, setupError(ctx, setupDeadline, errors.New("local Application Connection is unavailable"))
	}
	setupOwnsTransport = false
	go opened.receive()
	if err := ctx.Err(); err != nil {
		_ = opened.Close()
		return nil, err
	}
	return opened, nil
}

// unixStreamTransport marks EPIPE at the established socket's Write boundary.
// Both DATA and the directional EOF frame go through this Write.
type unixStreamTransport struct{ *net.UnixConn }

func (transport unixStreamTransport) Write(data []byte) (int, error) {
	n, err := transport.UnixConn.Write(data)
	if errors.Is(err, syscall.EPIPE) {
		err = socketWriteEPIPE{err}
	}
	return n, err
}

type socketWriteEPIPE struct{ error }

func (err socketWriteEPIPE) Unwrap() error { return err.error }

func setupError(ctx context.Context, setupDeadline time.Time, fallback error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !setupDeadline.IsZero() && !time.Now().Before(setupDeadline) {
		return context.DeadlineExceeded
	}
	return fallback
}
