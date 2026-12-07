package administration

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

// A fully admitted local producer remains owned by its original context.
type waitingPublisher struct {
	testInterface
	open func(context.Context) (endpointstream.Stream, error)
}

func (p waitingPublisher) OpenByteStream(ctx context.Context) (endpointstream.Stream, error) {
	return p.open(ctx)
}

type waitingStream struct {
	*io.PipeReader
	input    io.Writer
	terminal chan endpointstream.Outcome
}

func (s waitingStream) Write(b []byte) (int, error)         { return s.input.Write(b) }
func (s waitingStream) CloseInput() error                   { return nil }
func (s waitingStream) Done() <-chan endpointstream.Outcome { return s.terminal }

func publicationSocketPair(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	path := filepath.Join(os.TempDir(), fmt.Sprintf("ps-%d.sock", time.Now().UnixNano()))
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	peer, err := net.DialUnix("unix", nil, listener.Addr().(*net.UnixAddr))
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

func TestEstablishedPublicationOutlivesSetupWindow(t *testing.T) {
	local, conn := publicationSocketPair(t)
	input, output := io.Pipe()
	defer input.Close()
	defer output.Close()
	outcome := make(chan endpointstream.Outcome, 1)
	opened := make(chan context.Context, 1)
	var received bytes.Buffer
	owner := waitingPublisher{open: func(ctx context.Context) (endpointstream.Stream, error) {
		opened <- ctx
		return waitingStream{input, &received, outcome}, nil
	}}
	srv := server{ctx: t.Context(), owner: owner}
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		srv.handleByteStream(local, []byte(endpointstream.PublishByteStreamRequest), time.Now().Add(-endpointstream.PublisherSetupTimeout+300*time.Millisecond))
	}()
	if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var status [1]byte
	if _, err := io.ReadFull(conn, status[:]); err != nil || status[0] != 1 {
		t.Fatalf("opening status %d: %v", status[0], err)
	}
	ctx := <-opened
	var frame [4]byte
	toPublisher := []byte{0xff, 0, 0x81, 1}
	if err := endpointstream.WriteData(conn, toPublisher); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(frame[:]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
		t.Fatal("setup timer cancelled accepted publication")
	case <-time.After(450 * time.Millisecond):
	}
	if _, err := output.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	outcome <- endpointstream.Outcome{Class: endpointstream.CleanClose}
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, frame[:]); err != nil || binary.BigEndian.Uint32(frame[:]) != 1 {
		t.Fatalf("missing data frame: %v", err)
	}
	if _, err := io.ReadFull(conn, status[:]); err != nil || status[0] != 'x' {
		t.Fatalf("payload: %v", err)
	}
	if _, err := io.ReadFull(conn, frame[:]); err != nil || binary.BigEndian.Uint32(frame[:]) != 0 {
		t.Fatalf("missing directional EOF: %v", err)
	}
	result, err := endpointstream.ReadRefusal(conn)
	if err != nil || result.Class != endpointstream.CleanClose {
		t.Fatalf("terminal outcome: %v %v", result, err)
	}
	<-joined
	if !bytes.Equal(received.Bytes(), toPublisher) {
		t.Fatalf("Publisher received %x", received.Bytes())
	}
}

// The listener and socket are real. The Publisher boundary holds Open and
// returns a late Stream whose physical Close is gated independently.
type latePublicationStream struct {
	waitingStream
	closing, release, joined chan struct{}
	failure                  error
}

func (s *latePublicationStream) Close() error {
	close(s.closing)
	<-s.release
	close(s.joined)
	return errors.Join(context.Canceled, s.failure)
}

func (s *latePublicationStream) JoinedCleanup() error {
	select {
	case <-s.joined:
		return s.failure
	default:
		return errors.New("late Stream physical receipt read before join")
	}
}

func TestAdministrationCloseRetainsBothPhysicalFailures(t *testing.T) {
	streamErr := errors.New("byte-stream close failed")
	snapshotErr := errors.New("snapshot stage close failed")
	logical := errors.New("publication refused")
	stream := &latePublicationStream{
		closing: make(chan struct{}), release: make(chan struct{}), joined: make(chan struct{}), failure: streamErr,
	}
	releaseStream := sync.OnceFunc(func() { close(stream.release) })
	opened := make(chan struct{})
	owner := waitingPublisher{open: func(ctx context.Context) (endpointstream.Stream, error) {
		close(opened)
		<-ctx.Done()
		return stream, nil
	}}
	path := filepath.Join(os.TempDir(), fmt.Sprintf("as-%d.sock", time.Now().UnixNano()))
	listener, err := Listen(path, owner, func(ctx context.Context, _ int64, receive func(context.Context, io.Writer) error) error {
		if err := receive(ctx, io.Discard); err != nil {
			return err
		}
		return errors.Join(logical, snapshotCleanupTestError{snapshotErr})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	defer releaseStream()
	peer, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if _, err := io.WriteString(peer, endpointstream.PublishByteStreamRequest); err != nil {
		t.Fatal(err)
	}
	select {
	case <-opened:
	case <-time.After(3 * time.Second):
		t.Fatal("byte-stream setup did not start")
	}
	if _, err := requestSnapshotBytes(t.Context(), path, []byte("snapshot")); err == nil {
		t.Fatal("refused snapshot published")
	}
	closed := make(chan error, 1)
	go func() { closed <- listener.Close() }()
	select {
	case <-stream.closing:
	case err := <-closed:
		t.Fatal("Close returned before joining the byte stream", err)
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not retire the byte stream")
	}
	releaseStream()
	if err := <-closed; !errors.Is(err, snapshotErr) || !errors.Is(err, streamErr) ||
		errors.Is(err, logical) || errors.Is(err, context.Canceled) {
		t.Fatal("Close did not retain both independent physical failures", err)
	}
}

// The successful Open stands in for an acknowledged Publication waiting for
// its first Reader. Peer loss interrupts the original Stream and ends that wait.
type idlePublicationStream struct {
	waitingStream
	waiting chan struct{}
	once    sync.Once
}

func (s *idlePublicationStream) Read(b []byte) (int, error) {
	close(s.waiting)
	return s.PipeReader.Read(b)
}

func (s *idlePublicationStream) Close() error {
	s.once.Do(func() {
		_ = s.PipeReader.Close()
		s.terminal <- endpointstream.Outcome{Class: endpointstream.IndeterminateFailure, Reason: "Publisher stream admission failed"}
		close(s.terminal)
	})
	return context.Canceled
}

func (*idlePublicationStream) JoinedCleanup() error { return nil }

func disconnectIdlePublication(t *testing.T, srv *server, stream *idlePublicationStream) {
	t.Helper()
	local, peer := publicationSocketPair(t)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		srv.handleByteStream(local, []byte(endpointstream.PublishByteStreamRequest), time.Now())
	}()
	if err := peer.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var status [1]byte
	if _, err := io.ReadFull(peer, status[:]); err != nil || status[0] != 1 {
		t.Fatal("Publication not ready", status, err)
	}
	select {
	case <-stream.waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("Publisher never waited for a Reader")
	}
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-joined:
	case <-time.After(3 * time.Second):
		t.Fatal("Publisher did not join after disconnect")
	}
	if srv.streamCleanup != nil {
		t.Error("idle Publication outcome occupied listener cleanup", srv.streamCleanup)
	}
}

func TestPublicationSetupJoinsLostClient(t *testing.T) {
	for _, disconnect := range []bool{true, false} {
		t.Run(map[bool]string{true: "disconnect", false: "unexpected-byte"}[disconnect], func(t *testing.T) {
			opened := make(chan context.Context, 1)
			resume := make(chan struct{})
			releaseOpen := sync.OnceFunc(func() { close(resume) })
			failure := errors.Join(errors.New("late Publisher cleanup"), context.DeadlineExceeded)
			stream := &latePublicationStream{closing: make(chan struct{}), release: make(chan struct{}), joined: make(chan struct{}), failure: failure}
			releaseClose := sync.OnceFunc(func() { close(stream.release) })
			reader, writer := io.Pipe()
			defer writer.Close()
			idle := &idlePublicationStream{waitingStream: waitingStream{reader, io.Discard, make(chan endpointstream.Outcome, 1)}, waiting: make(chan struct{})}
			first := make(chan *idlePublicationStream, 1)
			if disconnect {
				first <- idle
			}
			path, listener := snapshotTestServer(t, waitingPublisher{open: func(ctx context.Context) (endpointstream.Stream, error) {
				select {
				case original := <-first:
					return original, nil
				default:
				}
				opened <- ctx
				<-resume
				if ctx.Err() == nil {
					return nil, errors.New("fixture released before cancellation")
				}
				return stream, nil
			}})
			defer releaseClose()
			defer releaseOpen()
			if disconnect {
				disconnectIdlePublication(t, listener.(*server), idle)
			}
			peer, err := net.Dial("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(peer, endpointstream.PublishByteStreamRequest); err != nil {
				t.Fatal(err)
			}
			var ctx context.Context
			select {
			case ctx = <-opened:
			case <-time.After(3 * time.Second):
				t.Fatal("Publisher setup not entered")
			}
			if disconnect {
				err = peer.Close()
			} else {
				_, err = peer.Write([]byte{0xff})
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-ctx.Done():
				if !errors.Is(ctx.Err(), context.Canceled) {
					t.Fatal("wrong cancellation", ctx.Err())
				}
			case <-time.After(2 * time.Second):
				t.Fatal("original socket did not cancel held Publisher setup")
			}
			releaseOpen()
			select {
			case <-stream.closing:
			case <-time.After(3 * time.Second):
				t.Fatal("late Stream was not closed")
			}
			srv := listener.(*server)
			srv.mu.Lock()
			retained, cleanup := len(srv.clients), srv.streamCleanup
			srv.mu.Unlock()
			if retained != 1 || cleanup != nil {
				t.Error("client or receipt before late Stream joined", retained, cleanup)
			}
			if disconnect {
				// Shutdown also has to join this late Stream before it returns.
				stopped := make(chan error, 1)
				go func() { stopped <- listener.Close() }()
				<-srv.ctx.Done()
				select {
				case err := <-stopped:
					t.Fatal("shutdown returned before late Stream joined", err)
				default:
				}
				releaseClose()
				if err := <-stopped; !errors.Is(err, failure) || errors.Is(err, context.Canceled) {
					t.Fatal("shutdown lost late Stream cleanup", err)
				}
			} else {
				releaseClose()
				var marker [1]byte
				if _, err := io.ReadFull(peer, marker[:]); err != nil || marker[0] != 0 {
					t.Fatal("expected setup refusal", marker, err)
				}
				outcome, err := endpointstream.ReadRefusal(peer)
				if err != nil || outcome.Class != endpointstream.LocalCancellation {
					t.Fatal("cleanup changed early-input refusal", outcome, err)
				}
			}
			if err := listener.Close(); !errors.Is(err, failure) || errors.Is(err, context.Canceled) {
				t.Fatal("listener lost Stream cleanup error", err)
			}
			srv.mu.Lock()
			defer srv.mu.Unlock()
			if len(srv.clients) != 0 {
				t.Fatal("joined handler retained client")
			}
		})
	}
}

func TestPublicationSetupUsesOriginalAcceptanceDeadline(t *testing.T) {
	local, _ := publicationSocketPair(t)
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	cause := make(chan error, 1)
	srv := server{ctx: parent, owner: waitingPublisher{open: func(ctx context.Context) (endpointstream.Stream, error) {
		<-ctx.Done()
		cause <- context.Cause(ctx)
		return nil, ctx.Err()
	}}}
	joined := make(chan struct{})
	start := time.Now().Add(-endpointstream.PublisherSetupTimeout + 200*time.Millisecond)
	go func() {
		defer close(joined)
		srv.handleByteStream(local, []byte(endpointstream.PublishByteStreamRequest), start)
	}()
	defer func() { cancel(); <-joined }()
	select {
	case err := <-cause:
		if !errors.Is(err, context.DeadlineExceeded) || parent.Err() != nil || time.Now().Before(start.Add(endpointstream.PublisherSetupTimeout)) {
			t.Fatal("original setup deadline", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Publisher setup renewed its original deadline")
	}
}
