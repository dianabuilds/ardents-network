//go:build linux

package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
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
	request                                      *io.PipeReader
	inputWriter                                  *io.PipeWriter
	reading, input, returnInput, closing, retire chan struct{}
	readOnce, closeOnce, terminalOnce            sync.Once
	done                                         chan endpointstream.Outcome
}

func newHalfClosedReader(t *testing.T) (*halfClosedReader, *io.PipeWriter) {
	t.Helper()
	reader, writer := io.Pipe()
	request, input := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	t.Cleanup(func() { _ = request.Close() })
	return &halfClosedReader{
		output: reader, request: request, inputWriter: input,
		reading: make(chan struct{}), input: make(chan struct{}), returnInput: make(chan struct{}),
		closing: make(chan struct{}), retire: make(chan struct{}), done: make(chan endpointstream.Outcome, 1),
	}, writer
}

func (s *halfClosedReader) Open(context.Context, endpointstream.Request) (endpointstream.Stream, error) {
	return s, nil
}
func (s *halfClosedReader) Read(b []byte) (int, error) {
	s.readOnce.Do(func() { close(s.reading) })
	return s.output.Read(b)
}
func (s *halfClosedReader) Write(b []byte) (int, error)         { return s.inputWriter.Write(b) }
func (s *halfClosedReader) Done() <-chan endpointstream.Outcome { return s.done }
func (s *halfClosedReader) CloseInput() error {
	close(s.input)
	<-s.returnInput
	return s.inputWriter.Close()
}
func (s *halfClosedReader) finish(outcome endpointstream.Outcome) {
	s.terminalOnce.Do(func() {
		s.done <- outcome
		close(s.done)
	})
}
func (s *halfClosedReader) Close() error {
	s.closeOnce.Do(func() {
		close(s.closing)
		_ = s.output.Close()
		_ = s.inputWriter.CloseWithError(context.Canceled)
		s.finish(endpointstream.Outcome{Class: endpointstream.LocalCancellation})
	})
	<-s.retire
	return nil
}

func TestPeerLifetimeDuringApplicationWrite(t *testing.T) {
	for _, action := range []string{"close", "cancel", "live"} {
		t.Run(action, func(t *testing.T) {
			app, output := newHalfClosedReader(t)
			close(app.returnInput)
			path := shortClientSocketPath(t)
			public, err := Listen(path, app)
			if err != nil {
				t.Fatal(err)
			}
			srv := public.(*server)
			defer srv.Close()
			release := sync.OnceFunc(func() { close(app.retire) })
			defer release()
			caller, cancel := context.WithCancel(t.Context())
			defer cancel()
			client, err := endpointclient.Dial(caller, path, endpointstream.Request{Destination: endpointstream.TargetLink, Value: "explicit"})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if _, err := client.Write([]byte{0xf0, 0}); err != nil {
				t.Fatal(err)
			}
			// The same synchronous pipe write still owns the second byte.
			var first [1]byte
			if _, err := io.ReadFull(app.request, first[:]); err != nil || first[0] != 0xf0 {
				t.Fatal("first input byte", first, err)
			}
			if action == "live" {
				if err := client.CloseInput(); err != nil {
					t.Fatal(err)
				}
				awaitHangupRegistration(t, srv)
				if rest, err := io.ReadAll(app.request); err != nil || !bytes.Equal(rest, []byte{0}) {
					t.Fatal("remaining input and EOF", rest, err)
				}
				if _, err := output.Write([]byte{0xfc}); err != nil {
					t.Fatal(err)
				}
				app.finish(endpointstream.Outcome{Class: endpointstream.CleanClose})
				_ = output.Close()
				release()
				if reply, err := io.ReadAll(client); err != nil || !bytes.Equal(reply, []byte{0xfc}) {
					t.Fatal("reply and EOF", reply, err)
				}
				if outcome := <-client.Done(); outcome.Class != endpointstream.CleanClose {
					t.Fatal("live outcome", outcome)
				}
				awaitClientRelease(t, srv)
				return
			}
			if action == "cancel" {
				cancel()
			} else if err := client.Close(); err != nil {
				t.Fatal(err)
			}
			if outcome := <-client.Done(); outcome.Class != endpointstream.LocalCancellation {
				t.Fatal("local outcome", outcome)
			}
			awaitStreamEvent(t, app.closing, "cancellation while input write is blocked")
			if srv.ctx.Err() != nil || clientCount(srv) != 1 {
				t.Fatal("expected a live server holding the original cleanup")
			}
			release()
			awaitClientRelease(t, srv)
		})
	}
}

func TestReaderPeerLifetimeAfterCloseInput(t *testing.T) {
	for _, scenario := range []string{"disconnect-during-close-input", "disconnect-after-registration", "reverse", "server-close"} {
		t.Run(scenario, func(t *testing.T) {
			app, writer := newHalfClosedReader(t)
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
			awaitStreamEvent(t, app.input, "original CloseInput")
			awaitStreamEvent(t, app.reading, "blocked reverse read")

			if scenario == "disconnect-during-close-input" {
				// The sole framing reader is still inside the original CloseInput.
				if err := client.Close(); err != nil {
					t.Fatal(err)
				}
				awaitStreamEvent(t, app.closing, "peer loss during CloseInput")
			}
			returnInput()
			if scenario != "disconnect-during-close-input" {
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
				app.finish(endpointstream.Outcome{Class: endpointstream.CleanClose})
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
			awaitStreamEvent(t, app.closing, "original Reader cancellation or retirement")
			if scenario != "server-close" && srv.ctx.Err() != nil {
				t.Fatal("server stopped before the Stream joined")
			}
			if scenario != "reverse" {
				if clientCount(srv) != 1 {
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
			awaitClientRelease(t, srv)
		})
	}
}

func awaitStreamEvent(t *testing.T, ch <-chan struct{}, event string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", event)
	}
}

func clientCount(srv *server) int {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return len(srv.clients)
}

func awaitClientRelease(t *testing.T, srv *server) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for clientCount(srv) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("physical join did not release the client slot")
		}
		time.Sleep(time.Millisecond)
	}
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

// Shrink only the accepted socket's send queue. A full Application frame is
// larger than the kernel's actual buffer, even after its minimum and doubling.
func limitLocalSendQueue(t *testing.T, srv *server) {
	t.Helper()
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.clients) != 1 {
		t.Fatal("expected one original client")
	}
	for local := range srv.clients {
		if err := local.SetWriteBuffer(1024); err != nil {
			t.Fatal(err)
		}
		raw, err := local.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		var size int
		var queryErr error
		if err := raw.Control(func(fd uintptr) {
			size, queryErr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF)
		}); err != nil || queryErr != nil || size <= 0 || size >= endpointstream.MaximumFrame-1 {
			t.Fatal("cannot hold a partial local frame", size, err, queryErr)
		}
	}
}

func TestCompletedStreamBoundsBlockedLocalWrite(t *testing.T) {
	for _, scenario := range []string{"stalled", "resumed", "server-stop"} {
		t.Run(scenario, func(t *testing.T) {
			app, output := newHalfClosedReader(t)
			close(app.returnInput)
			path := shortClientSocketPath(t)
			public, err := Listen(path, app)
			if err != nil {
				t.Fatal(err)
			}
			srv := public.(*server)
			defer srv.Close()
			release := sync.OnceFunc(func() { close(app.retire) })
			defer release()
			peer, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			if err := peer.SetReadDeadline(time.Now().Add(8 * time.Second)); err != nil {
				t.Fatal(err)
			}
			req, err := endpointstream.EncodeRequest(endpointstream.Request{Destination: endpointstream.TargetLink, Value: "explicit"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := peer.Write(req); err != nil {
				t.Fatal(err)
			}
			var status [1]byte
			if _, err := io.ReadFull(peer, status[:]); err != nil || status[0] != 1 {
				t.Fatal("ready", status, err)
			}
			limitLocalSendQueue(t, srv)
			payload := bytes.Repeat([]byte{0, 7, 0xf0, 9}, endpointstream.MaximumFrame/4)
			var expected bytes.Buffer
			if err := endpointstream.WriteData(&expected, payload); err != nil {
				t.Fatal(err)
			}
			if _, err := output.Write(payload); err != nil {
				t.Fatal(err)
			}
			if err := output.Close(); err != nil {
				t.Fatal(err)
			}
			var prefix [5]byte // The real writer has emitted the length and entered the payload write.
			if _, err := io.ReadFull(peer, prefix[:]); err != nil || !bytes.Equal(prefix[:], expected.Bytes()[:5]) {
				t.Fatal("partial frame", prefix, err)
			}

			outcome := endpointstream.Outcome{Class: endpointstream.IndeterminateFailure, Reason: "original Service outcome"}
			var stopped chan error
			switch scenario {
			case "server-stop":
				stopped = make(chan error, 1)
				go func() { stopped <- srv.Close() }()
			case "stalled":
				// Keep an unfinished Application backpressured past the terminal write window.
				select {
				case <-app.closing:
					t.Fatal("live Application write expired before Done")
				case <-time.After(localOutcomeWriteTimeout + 100*time.Millisecond):
				}
				app.finish(outcome)
			case "resumed":
				app.finish(outcome)
				end := time.Now().Add(3 * time.Second)
				for len(app.done) != 0 {
					if time.Now().After(end) {
						t.Fatal("blocked write hid the original outcome")
					}
					time.Sleep(time.Millisecond)
				}
				release()
				expected.Write([]byte{0, 0, 0, 0})
				if err := endpointstream.WriteTerminal(&expected, outcome); err != nil {
					t.Fatal(err)
				}
			}
			if scenario != "resumed" {
				awaitStreamEvent(t, app.closing, "physical Close while the local writer is blocked")
				if clientCount(srv) != 1 || (srv.ctx.Err() != nil) != (stopped != nil) {
					t.Fatal("client slot or original server lifetime changed before join")
				}
			}
			tail, err := io.ReadAll(peer) // EOF must already be visible even with physical cleanup held.
			if err != nil {
				t.Fatal(err)
			}
			got := append(prefix[:], tail...)
			if scenario == "resumed" {
				if !bytes.Equal(got, expected.Bytes()) {
					t.Fatal("resumed peer lost original data, EOF or terminal", len(got))
				}
			} else if len(got) >= expected.Len() || !bytes.Equal(got, expected.Bytes()[:len(got)]) {
				t.Fatal("broken frame did not end at an exact payload prefix", len(got))
			}
			release()
			if stopped != nil {
				if err := <-stopped; err != nil {
					t.Fatal(err)
				}
			}
			awaitClientRelease(t, srv)
		})
	}
}

// The production client holds the first decoded frame until its caller reads.
// Its next frame is still a partial AF_UNIX write when the Service completes.
func TestTruncatedLocalWriteReportsLocalFailure(t *testing.T) {
	app, output := newHalfClosedReader(t)
	close(app.returnInput)
	path := shortClientSocketPath(t)
	public, err := Listen(path, app)
	if err != nil {
		t.Fatal(err)
	}
	srv := public.(*server)
	defer srv.Close()
	release := sync.OnceFunc(func() { close(app.retire) })
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	client, err := endpointclient.Dial(ctx, path, endpointstream.Request{Destination: endpointstream.TargetLink, Value: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	limitLocalSendQueue(t, srv)
	first := bytes.Repeat([]byte{0x41}, endpointstream.MaximumFrame)
	second := bytes.Repeat([]byte{0x42}, endpointstream.MaximumFrame)
	for _, frame := range [][]byte{first, second} {
		if _, err := output.Write(frame); err != nil {
			t.Fatal(err)
		}
	}
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	app.finish(endpointstream.Outcome{Class: endpointstream.CleanClose})
	awaitStreamEvent(t, app.closing, "blocked write retirement")
	got, readErr := io.ReadAll(client)
	outcome := <-client.Done()
	if ctx.Err() != nil || !errors.Is(readErr, io.ErrUnexpectedEOF) || !bytes.Equal(got, first) || outcome.Class != endpointstream.LocalFailure {
		t.Fatal("truncated frame reached the caller or lost its local failure", len(got), readErr, outcome)
	}
	release()
	awaitClientRelease(t, srv)
}

func connectedLocalSockets(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	addr := &net.UnixAddr{Net: "unix", Name: shortClientSocketPath(t)}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	peer, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	local, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	return local, peer
}

func TestPeerLossBeforeHangupRegistration(t *testing.T) {
	local, peer := connectedLocalSockets(t)
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	waitForPeerHangup(ctx, local)
	if ctx.Err() != nil {
		t.Fatal("watch missed the existing full hangup")
	}
}

func TestStreamOutcomeRespectsOriginalWriteDeadline(t *testing.T) {
	local, _ := connectedLocalSockets(t)
	// Both are ready. The original outcome remains observable, but the
	// healthy socket cannot acquire a new write window past caller expiry.
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	want := endpointstream.Outcome{Class: endpointstream.IndeterminateFailure, Reason: "original result"}
	done := make(chan endpointstream.Outcome, 1)
	done <- want
	if got := observeStreamOutcome(ctx, local, done); got != want {
		t.Fatal("expired caller replaced original outcome", got)
	}
	if n, err := local.Write([]byte{1}); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("original write deadline extended", n, err)
	}
}

// receiptStream mirrors the original Reader resultStream contract: Close
// returns the full request outcome including a logical refusal, while
// JoinedCleanup returns only the joined physical cleanup receipt. The client
// terminal outcome stays separate from both.
type receiptStream struct {
	done     chan endpointstream.Outcome
	full     error
	physical error
	joined   chan struct{}
}

func (stream *receiptStream) Read([]byte) (int, error)            { return 0, io.EOF }
func (stream *receiptStream) Write(body []byte) (int, error)      { return len(body), nil }
func (stream *receiptStream) CloseInput() error                   { return nil }
func (stream *receiptStream) Done() <-chan endpointstream.Outcome { return stream.done }
func (stream *receiptStream) Close() error {
	<-stream.joined
	return stream.full
}
func (stream *receiptStream) JoinedCleanup() error {
	<-stream.joined
	return stream.physical
}

func newReceiptStream(outcome endpointstream.Outcome, full, physical error, joined chan struct{}) *receiptStream {
	done := make(chan endpointstream.Outcome, 1)
	done <- outcome
	close(done)
	return &receiptStream{done: done, full: full, physical: physical, joined: joined}
}

type receiptOwner struct {
	streams []*receiptStream
	calls   atomic.Uint32
}

func (owner *receiptOwner) Open(context.Context, endpointstream.Request) (endpointstream.Stream, error) {
	index := int(owner.calls.Add(1)) - 1
	if index >= len(owner.streams) {
		return nil, errors.New("no further original fixture stream")
	}
	return owner.streams[index], nil
}

func dialReceiptClient(t *testing.T, path string, want endpointstream.Outcome) {
	t.Helper()
	client, err := endpointclient.Dial(t.Context(), path, endpointstream.Request{Destination: endpointstream.TargetLink, Value: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(client); err != nil {
		t.Fatal(err)
	}
	if outcome := <-client.Done(); outcome != want {
		t.Fatalf("client terminal outcome = %+v, want %+v", outcome, want)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
}

// A logical refusal with successful cleanup must not occupy the server's
// physical cleanup slot or hide a later physical failure, in either order.
func TestServerCleanupAccountingSeparatesLogicalRefusalFromPhysicalFailure(t *testing.T) {
	logical := errors.New("original request logical refusal")
	physical := errors.New("original physical cleanup failed")
	logicalOutcome := endpointstream.Outcome{Class: endpointstream.IndeterminateFailure, Reason: "authenticated byte stream did not complete"}
	physicalOutcome := endpointstream.Outcome{Class: endpointstream.IndeterminateFailure, Reason: "byte-stream joined cleanup failed"}
	for _, order := range []string{"logical first", "physical first"} {
		t.Run(order, func(t *testing.T) {
			joined := make(chan struct{})
			close(joined)
			logicalStream := newReceiptStream(logicalOutcome, logical, nil, joined)
			physicalStream := newReceiptStream(physicalOutcome, physical, physical, joined)
			first, second := logicalStream, physicalStream
			firstOutcome, secondOutcome := logicalOutcome, physicalOutcome
			if order == "physical first" {
				first, second = physicalStream, logicalStream
				firstOutcome, secondOutcome = physicalOutcome, logicalOutcome
			}
			path := shortClientSocketPath(t)
			public, err := Listen(path, &receiptOwner{streams: []*receiptStream{first, second}})
			if err != nil {
				t.Fatal(err)
			}
			srv := public.(*server)
			dialReceiptClient(t, path, firstOutcome)
			dialReceiptClient(t, path, secondOutcome)
			// Closing joins every handler before reading the final state.
			err = srv.Close()
			if !errors.Is(err, physical) || errors.Is(err, logical) {
				t.Fatalf("server stop lost the exact physical cause: %v", err)
			}
			if repeated := srv.Close(); !errors.Is(repeated, physical) || errors.Is(repeated, logical) {
				t.Fatalf("repeated Close lost the first physical cause: %v", repeated)
			}
		})
	}
}

// Server.Close waits for the original cleanup, the client slot is released
// only after that join, and a cancelled request with successful cleanup gives
// a clean stop.
func TestServerCloseWaitsForOriginalCleanupAndReleasesSlotAfterJoin(t *testing.T) {
	release := make(chan struct{})
	cancelled := newReceiptStream(endpointstream.Outcome{Class: endpointstream.LocalCancellation}, context.Canceled, nil, release)
	joined := make(chan struct{})
	close(joined)
	normal := newReceiptStream(endpointstream.Outcome{Class: endpointstream.CleanClose}, nil, nil, joined)
	path := shortClientSocketPath(t)
	public, err := Listen(path, &receiptOwner{streams: []*receiptStream{cancelled, normal}})
	if err != nil {
		t.Fatal(err)
	}
	srv := public.(*server)
	first, err := endpointclient.Dial(t.Context(), path, endpointstream.Request{Destination: endpointstream.TargetLink, Value: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if outcome := <-first.Done(); outcome.Class != endpointstream.LocalCancellation {
		t.Fatalf("cancelled client outcome = %+v", outcome)
	}
	if count := clientCount(srv); count != 1 {
		t.Fatalf("held cleanup released its slot early: %d", count)
	}
	dialReceiptClient(t, path, endpointstream.Outcome{Class: endpointstream.CleanClose})
	// The second handler finished; the first cleanup still holds its slot.
	deadline := time.Now().Add(3 * time.Second)
	for clientCount(srv) != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("second client did not return its slot: %d", clientCount(srv))
		}
		time.Sleep(time.Millisecond)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Close() }()
	select {
	case err := <-stopped:
		t.Fatalf("Close returned before the original cleanup joined: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Fatalf("cancelled request with successful cleanup poisoned the stop: %v", err)
	}
	awaitClientRelease(t, srv)
	if repeated := srv.Close(); repeated != nil {
		t.Fatalf("repeated Close lost the clean stop: %v", repeated)
	}
}
