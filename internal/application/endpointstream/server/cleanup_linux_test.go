//go:build linux

package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	endpointclient "github.com/dianabuilds/ardents-network/internal/application/endpointstream/client"
)

type cleanupSequenceOwner struct {
	calls   atomic.Uint32
	failure error
}

func (owner *cleanupSequenceOwner) Open(context.Context, endpointstream.Request) (endpointstream.Stream, error) {
	var failure error
	if owner.calls.Add(1) == 1 {
		failure = owner.failure
	}
	done := make(chan endpointstream.Outcome, 1)
	done <- endpointstream.Outcome{Class: endpointstream.CleanClose}
	close(done)
	return &cleanupSequenceStream{done: done, failure: failure}, nil
}

type cleanupSequenceStream struct {
	done    <-chan endpointstream.Outcome
	failure error
}

func (*cleanupSequenceStream) Read([]byte) (int, error)                   { return 0, io.EOF }
func (*cleanupSequenceStream) Write(body []byte) (int, error)             { return len(body), nil }
func (*cleanupSequenceStream) CloseInput() error                          { return nil }
func (stream *cleanupSequenceStream) Close() error                        { return stream.failure }
func (stream *cleanupSequenceStream) Done() <-chan endpointstream.Outcome { return stream.done }

func TestServerRetainsOneCleanupFailureAcrossClientTurnover(t *testing.T) {
	failure := errors.New("first cleanup failed")
	owner := &cleanupSequenceOwner{failure: failure}
	path := shortClientSocketPath(t)
	public, err := Listen(path, owner)
	if err != nil {
		t.Fatal(err)
	}
	server := public.(*server)
	defer server.Close()
	for index := range 40 {
		client, err := endpointclient.Dial(t.Context(), path, endpointstream.Request{Destination: endpointstream.TargetLink, Value: "explicit"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(client); err != nil {
			t.Fatal(err)
		}
		outcome := <-client.Done()
		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		if index == 0 && outcome.Class != endpointstream.IndeterminateFailure {
			t.Fatal("failed cleanup reported clean")
		}
	}
	// Closing joins every server handler before reading the final state.
	if err := server.Close(); !errors.Is(err, failure) {
		t.Fatalf("lost cleanup failure: %v", err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	// Listener/path cleanup may wrap once. It must not retain one node per
	// completed client, including successful clients after the first failure.
	nodes := 0
	var visit func(error)
	visit = func(err error) {
		if err == nil {
			return
		}
		nodes++
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			for _, child := range joined.Unwrap() {
				visit(child)
			}
		}
	}
	visit(server.err)
	if nodes > 4 {
		t.Fatalf("cleanup history grew with client turnover: %d nodes", nodes)
	}
}

// Each server test checks its own original socket was retired.
func shortClientSocketPath(t *testing.T) string {
	t.Helper()
	directory, err := os.MkdirTemp(os.TempDir(), "endpoint-server-")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "peer.sock")
	t.Cleanup(func() {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("server socket was not retired: %v", err)
		}
		if err := os.Remove(directory); err != nil {
			t.Errorf("remove server test directory: %v", err)
		}
	})
	return path
}

func TestListenerReportsAcceptFailureAndRetainsItThroughClose(t *testing.T) {
	for _, mode := range []string{"running", "stopping", "normal-close"} {
		t.Run(mode, func(t *testing.T) {
			public, err := Listen(shortClientSocketPath(t), &cleanupSequenceOwner{})
			if err != nil {
				t.Fatal(err)
			}
			owner := public.(*server)
			defer owner.Close()
			if mode == "normal-close" {
				if err := public.Close(); err != nil {
					t.Fatal(err)
				}
				select {
				case err := <-public.Failed():
					t.Fatalf("requested listener close reported failure: %v", err)
				default:
				}
				return
			}
			if mode == "stopping" {
				// Close marks the server stopped before interrupting AcceptUnix.
				owner.cancel()
			}
			if err := owner.listener.SetDeadline(time.Now().Add(-time.Second)); err != nil {
				t.Fatal(err)
			}
			select {
			case cause := <-public.Failed():
				if !errors.Is(cause, os.ErrDeadlineExceeded) {
					t.Fatalf("accept cause = %v", cause)
				}
				if err := public.Close(); !errors.Is(err, cause) {
					t.Fatalf("joined listener lost accept cause: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("listener did not report the failed accept")
			}
		})
	}
}

// The actual listener, client and AAI4 framing surround this silent Service.
// Its output, CloseInput return and physical Close each have an independent gate.
type halfClosedReader struct {
	output                                       *io.PipeReader
	reading, input, returnInput, closing, retire chan struct{}
	readOnce, closeOnce, terminalOnce            sync.Once
	done                                         chan endpointstream.Outcome
}

func (s *halfClosedReader) Open(context.Context, endpointstream.Request) (endpointstream.Stream, error) {
	return s, nil
}
func (s *halfClosedReader) Read(b []byte) (int, error) {
	s.readOnce.Do(func() { close(s.reading) })
	return s.output.Read(b)
}
func (*halfClosedReader) Write(b []byte) (int, error)           { return len(b), nil }
func (s *halfClosedReader) Done() <-chan endpointstream.Outcome { return s.done }
func (s *halfClosedReader) CloseInput() error {
	close(s.input)
	<-s.returnInput
	return nil
}
func (s *halfClosedReader) finish(class endpointstream.OutcomeClass) {
	s.terminalOnce.Do(func() {
		s.done <- endpointstream.Outcome{Class: class}
		close(s.done)
	})
}
func (s *halfClosedReader) Close() error {
	s.closeOnce.Do(func() {
		close(s.closing)
		_ = s.output.Close()
		s.finish(endpointstream.LocalCancellation)
	})
	<-s.retire
	return nil
}

func TestReaderPeerLifetimeAfterCloseInput(t *testing.T) {
	for _, scenario := range []string{"disconnect-before-registration", "disconnect-after-registration", "reverse", "server-close"} {
		t.Run(scenario, func(t *testing.T) {
			reader, writer := io.Pipe()
			defer writer.Close()
			app := &halfClosedReader{
				output: reader, reading: make(chan struct{}), input: make(chan struct{}), returnInput: make(chan struct{}),
				closing: make(chan struct{}), retire: make(chan struct{}), done: make(chan endpointstream.Outcome, 1),
			}
			path := shortClientSocketPath(t)
			public, err := Listen(path, app)
			if err != nil {
				t.Fatal(err)
			}
			srv := public.(*server)
			defer srv.Close()
			returnInput := sync.OnceFunc(func() { close(app.returnInput) })
			release := sync.OnceFunc(func() { close(app.retire) })
			defer release()
			defer returnInput()
			client, err := endpointclient.Dial(t.Context(), path, endpointstream.Request{Destination: endpointstream.TargetLink, Value: "explicit"})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := client.CloseInput(); err != nil {
				t.Fatal(err)
			}
			awaitHalfClose(t, app.input, "original CloseInput")
			awaitHalfClose(t, app.reading, "blocked reverse read")

			if scenario == "disconnect-before-registration" {
				// The sole framing reader is still inside the original CloseInput.
				if err := client.Close(); err != nil {
					t.Fatal(err)
				}
			}
			returnInput()
			if scenario != "disconnect-before-registration" {
				awaitHangupRegistration(t, srv)
			}

			var stopped chan error
			switch scenario {
			case "reverse":
				release()
				want := []byte{0, 0xff, 0x80, 0, 0x41}
				if _, err := writer.Write(want); err != nil {
					t.Fatal(err)
				}
				app.finish(endpointstream.CleanClose)
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(client)
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("reverse bytes %x, err %v", got, err)
				}
				if outcome := <-client.Done(); outcome.Class != endpointstream.CleanClose {
					t.Fatal("reverse terminal", outcome)
				}
			case "server-close":
				stopped = make(chan error, 1)
				go func() { stopped <- srv.Close() }()
			case "disconnect-after-registration":
				if err := client.Close(); err != nil {
					t.Fatal(err)
				}
			}
			awaitHalfClose(t, app.closing, "original Reader cancellation or retirement")
			if scenario != "server-close" && srv.ctx.Err() != nil {
				t.Fatal("server stopped before the Stream joined")
			}
			if scenario != "reverse" {
				if halfClosedClients(srv) != 1 {
					t.Fatal("slot released before cleanup joined")
				}
				select {
				case err := <-stopped:
					t.Fatal("shutdown returned before cleanup joined", err)
				default:
				}
				release()
			}
			if stopped != nil {
				select {
				case err := <-stopped:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("shutdown did not join hangup observation")
				}
			}
			deadline := time.Now().Add(3 * time.Second)
			for halfClosedClients(srv) != 0 {
				if time.Now().After(deadline) {
					t.Fatal("slot retained after original cleanup")
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}

func awaitHalfClose(t *testing.T, ch <-chan struct{}, event string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", event)
	}
}

func halfClosedClients(srv *server) int {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return len(srv.clients)
}

// Observe the actual registration without inserting a scheduling hook in the
// handler. The Go network poller's ordinary read/write watch also names this fd.
func awaitHangupRegistration(t *testing.T, srv *server) {
	t.Helper()
	var target uintptr
	srv.mu.Lock()
	for client := range srv.clients {
		raw, err := client.SyscallConn()
		if err == nil {
			err = raw.Control(func(fd uintptr) { target = fd })
		}
		if err != nil {
			srv.mu.Unlock()
			t.Fatal(err)
		}
	}
	srv.mu.Unlock()
	end := time.Now().Add(3 * time.Second)
	for time.Now().Before(end) {
		entries, err := os.ReadDir("/proc/self/fdinfo")
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			raw, err := os.ReadFile(filepath.Join("/proc/self/fdinfo", entry.Name()))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			for line := range strings.SplitSeq(string(raw), "\n") {
				var fd uintptr
				var mask uint32
				if _, err := fmt.Sscanf(line, "tfd: %d events: %x", &fd, &mask); err == nil && fd == target && mask == syscall.EPOLLHUP|syscall.EPOLLERR {
					return
				}
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("original socket did not acquire the hangup watch")
}
