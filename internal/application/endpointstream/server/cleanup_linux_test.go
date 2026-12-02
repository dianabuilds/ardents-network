//go:build linux

package server

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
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
