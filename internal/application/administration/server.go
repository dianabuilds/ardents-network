package administration

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/internal/socketfile"
)

// Server owns the lifecycle of one private local Administration transport.
type Server interface {
	// Failed reports an unexpected end of acceptance to the participant.
	// It has one observer. Close joins the handlers and retains the cause.
	Failed() <-chan error
	Close() error
}

type server struct {
	entry         *socketfile.Entry
	listener      *net.UnixListener
	failed        chan error
	acceptErr     error // written by serve, read after work.Wait
	ctx           context.Context
	cancel        context.CancelFunc
	work          sync.WaitGroup
	mu            sync.Mutex
	clients       map[*net.UnixConn]struct{}
	once          sync.Once
	err           error
	owner         Interface
	snapshots     chan struct{}
	stageSnapshot func(context.Context, int64, func(context.Context, io.Writer) error) error

	// First physical failure from each owner, read after work.Wait.
	streamCleanup   error
	snapshotCleanup error
}

// Listen serves local Administration. Only an owner with an explicit staging
// sink can accept file input. The sink reserves storage before calling receive.
// Its error may carry a JoinedSnapshotCleanup() error from closing the stage
// or the finished snapshot. Close retains that cause independently of the request outcome.
func Listen(path string, owner Interface, stage func(context.Context, int64, func(context.Context, io.Writer) error) error) (Server, error) {
	if path == "" || !filepath.IsAbs(path) || owner == nil {
		return nil, errors.New("local Service Administration configuration is invalid")
	}
	listener, entry, err := socketfile.Listen(path)
	if errors.Is(err, socketfile.ErrOccupied) {
		return nil, errors.New("local Service Administration attachment already exists")
	}
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	server := &server{entry: entry, listener: listener, failed: make(chan error, 1), ctx: ctx, cancel: cancel, owner: owner,
		clients: make(map[*net.UnixConn]struct{}), snapshots: make(chan struct{}, 1), stageSnapshot: stage}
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
		accepted := time.Now()
		server.mu.Lock()
		if server.ctx.Err() != nil {
			server.err = errors.Join(server.err, connection.Close())
			server.mu.Unlock()
			return
		}
		server.clients[connection] = struct{}{}
		server.mu.Unlock()
		server.work.Go(func() {
			defer func() {
				server.mu.Lock()
				if err := connection.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
					server.err = errors.Join(server.err, err)
				}
				delete(server.clients, connection)
				server.mu.Unlock()
			}()
			server.handle(connection, accepted)
		})
	}
}

func (server *server) Close() error {
	if server == nil {
		return nil
	}
	server.once.Do(func() {
		server.cancel()
		listenerErr := server.listener.Close()
		server.mu.Lock()
		server.err = errors.Join(server.err, listenerErr)
		// Interrupt the sockets now. Each handler retires its client after
		// its opener and any late Stream have joined.
		for client := range server.clients {
			if err := client.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				server.err = errors.Join(server.err, err)
			}
		}
		server.mu.Unlock()
		server.work.Wait()
		server.err = errors.Join(server.err, server.acceptErr, server.streamCleanup, server.snapshotCleanup, server.entry.Retire())
	})
	return server.err
}
