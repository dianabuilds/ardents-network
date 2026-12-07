package server

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/internal/socketfile"
)

// Server owns one private local Connection transport. Copies of this handle
// retain the same original listener and joined Close operation.
type Server interface {
	// Failed reports an unexpected end of acceptance to the participant.
	// It has one observer. Close joins the handlers and retains the cause.
	Failed() <-chan error
	Close() error
}

type server struct {
	entry     *socketfile.Entry
	listener  *net.UnixListener
	failed    chan error
	acceptErr error // written by serve, read after work.Wait
	ctx       context.Context
	cancel    context.CancelFunc
	work      sync.WaitGroup
	mu        sync.Mutex
	clients   map[*net.UnixConn]struct{}
	once      sync.Once
	err       error
	owner     endpointstream.Interface
}

// Listen exposes owner on one explicit absolute Unix-socket path.
func Listen(path string, owner endpointstream.Interface) (Server, error) {
	if path == "" || !filepath.IsAbs(path) || owner == nil {
		return nil, errors.New("local Application Connection configuration is invalid")
	}
	listener, entry, err := socketfile.Listen(path)
	if errors.Is(err, socketfile.ErrOccupied) {
		return nil, errors.New("local Application Connection attachment already exists")
	}
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	server := &server{entry: entry, listener: listener, failed: make(chan error, 1), ctx: ctx, cancel: cancel, owner: owner,
		clients: make(map[*net.UnixConn]struct{})}
	server.work.Add(1)
	go server.serve()
	return server, nil
}

func (server *server) Failed() <-chan error { return server.failed }

func (server *server) serve() {
	defer server.work.Done()
	for {
		connection, err := server.listener.AcceptUnix()
		if err != nil {
			if server.ctx.Err() == nil || !errors.Is(err, net.ErrClosed) {
				server.acceptErr = err
				server.failed <- err
			}
			return
		}
		acceptedAt := time.Now()
		server.mu.Lock()
		if server.ctx.Err() != nil || len(server.clients) >= 64 {
			server.mu.Unlock()
			_ = connection.SetDeadline(time.Now().Add(localOutcomeWriteTimeout))
			_ = WriteSetupRefusal(connection, endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.CapacityUnavailable, Reason: "local Application capacity exhausted"}))
			_ = connection.Close()
			continue
		}
		server.clients[connection] = struct{}{}
		server.mu.Unlock()
		server.work.Add(1)
		go func() {
			defer server.work.Done()
			defer func() {
				server.mu.Lock()
				delete(server.clients, connection)
				server.mu.Unlock()
			}()
			server.handle(connection, acceptedAt)
		}()
	}
}

func (server *server) handle(local *net.UnixConn, acceptedAt time.Time) {
	defer local.Close()
	deadline := acceptedAt.Add(endpointstream.ReaderTimeout)
	requestDeadline := acceptedAt.Add(15 * time.Second)
	if err := local.SetDeadline(requestDeadline); err != nil {
		return
	}
	targetLink, err := endpointstream.ReadRequest(local)
	if err != nil {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			err = errors.Join(context.DeadlineExceeded, err)
		}
		writeReaderRefusal(local, requestDeadline, err)
		return
	}
	closed, result, refusal := serveAttachment(server.ctx, local, deadline, func(ctx context.Context) (endpointstream.Stream, error) {
		return server.owner.Open(ctx, targetLink)
	})
	if refusal != nil {
		writeReaderRefusal(local, deadline, refusal)
	}
	// The full request outcome belongs to its client. Only the original
	// Stream knows its joined physical cleanup result; a logical refusal or
	// cancellation with successful cleanup must not occupy the stop slot.
	if original, ok := closed.(interface{ JoinedCleanup() error }); ok {
		result = original.JoinedCleanup()
	}
	server.retainCleanupFailure(result)
}

func writeReaderRefusal(local *net.UnixConn, deadline time.Time, cause error) {
	outcome := classifySetupRefusal(cause)
	if outcome.Class == endpointstream.LocalTimeout && !time.Now().Before(deadline) {
		// Setup has ended. Only the terminal refusal can use this write window.
		if err := local.SetWriteDeadline(time.Now().Add(localOutcomeWriteTimeout)); err != nil {
			return
		}
	}
	_ = writeSetupOutcome(local, outcome)
}

// retainCleanupFailure keeps one local failure across attachment turnover.
func (server *server) retainCleanupFailure(err error) {
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.err == nil && err != nil {
		server.err = err
	}
}

// Close refuses new clients, cancels active streams, and removes only this
// server's original socket entry.
func (server *server) Close() error {
	if server == nil {
		return nil
	}
	server.once.Do(func() {
		server.cancel()
		listenerErr := server.listener.Close()
		server.mu.Lock()
		if !errors.Is(listenerErr, net.ErrClosed) {
			server.err = errors.Join(server.err, listenerErr)
		}
		for client := range server.clients {
			if err := client.Close(); !errors.Is(err, net.ErrClosed) {
				if server.err == nil && err != nil {
					server.err = err
				}
			}
		}
		server.mu.Unlock()
		server.work.Wait()
		server.err = errors.Join(server.err, server.acceptErr, server.entry.Retire())
	})
	return server.err
}
