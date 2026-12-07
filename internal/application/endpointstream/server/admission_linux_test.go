//go:build linux

package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

type canceledHandoffOwner struct {
	entered chan struct{}
	stream  endpointstream.Stream
}

func (owner canceledHandoffOwner) Open(ctx context.Context, _ endpointstream.Request) (endpointstream.Stream, error) {
	close(owner.entered)
	<-ctx.Done()
	return owner.stream, nil
}

type joinedSetupStream struct {
	cleanupSequenceStream
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (stream *joinedSetupStream) Close() error {
	stream.once.Do(func() { close(stream.entered) })
	<-stream.release
	return stream.failure
}

func TestServerJoinsCanceledSetupCleanup(t *testing.T) {
	for _, failure := range []error{nil, errors.New("private cleanup sentinel")} {
		t.Run(map[bool]string{true: "failure", false: "success"}[failure != nil], func(t *testing.T) {
			stream := &joinedSetupStream{cleanupSequenceStream: cleanupSequenceStream{failure: failure}, entered: make(chan struct{}), release: make(chan struct{})}
			owner := canceledHandoffOwner{entered: make(chan struct{}), stream: stream}
			path := shortClientSocketPath(t)
			public, err := Listen(path, owner)
			if err != nil {
				t.Fatal(err)
			}
			var release sync.Once
			unblock := func() { release.Do(func() { close(stream.release) }) }
			defer public.Close()
			defer unblock()
			peer, err := net.Dial("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			_ = peer.SetDeadline(time.Now().Add(3 * time.Second))
			raw, err := endpointstream.EncodeRequest(endpointstream.Request{Destination: endpointstream.TargetLink, Value: "explicit"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = peer.Write(raw); err != nil {
				t.Fatal(err)
			}
			select {
			case <-owner.entered:
			case <-time.After(3 * time.Second):
				t.Fatal("setup not entered")
			}
			// An optimistic byte cancels setup while leaving the socket writable for refusal.
			if _, err = peer.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-stream.entered:
			case <-time.After(3 * time.Second):
				t.Fatal("returned Stream was not closed")
			}
			unblock()
			body, err := io.ReadAll(peer)
			if err != nil {
				t.Fatal(err)
			}
			if len(body) == 0 || body[0] != 0 || !strings.Contains(string(body), string(endpointstream.LocalCancellation)) || strings.Contains(string(body), "private cleanup sentinel") {
				t.Fatalf("unsafe or incorrect refusal: %q", body)
			}
			copied := public
			closeErr := public.Close()
			if failure == nil && closeErr != nil || failure != nil && !errors.Is(closeErr, failure) {
				t.Fatalf("Close lost setup cleanup: %v", closeErr)
			}
			if repeated := copied.Close(); repeated != closeErr {
				t.Fatalf("copied handle changed joined Close result: %v", repeated)
			}
		})
	}
}

type deadlineResetPeer struct {
	wake     chan struct{}
	failure  error
	restored time.Time
}

func (peer *deadlineResetPeer) Read([]byte) (int, error) {
	<-peer.wake
	return 0, &net.DNSError{IsTimeout: true}
}
func (*deadlineResetPeer) SetDeadline(time.Time) error { return nil }
func (peer *deadlineResetPeer) SetReadDeadline(time.Time) error {
	close(peer.wake)
	return nil
}
func (peer *deadlineResetPeer) prepareTransfer(deadline time.Time) error {
	peer.restored = deadline
	return peer.failure
}
func (*deadlineResetPeer) Close() error { return nil }

type deadlineSetupOwner struct {
	ctx context.Context
}

func (owner *deadlineSetupOwner) Open(ctx context.Context, _ endpointstream.Request) (endpointstream.Stream, error) {
	owner.ctx = ctx
	return &cleanupSequenceStream{}, nil
}

func TestSetupRetainsParentLifetimeWithoutRenewingIt(t *testing.T) {
	for _, earlier := range []bool{false, true} {
		t.Run(map[bool]string{false: "original", true: "earlier-parent"}[earlier], func(t *testing.T) {
			// Simulate time already spent receiving the header without sleeping.
			deadline := time.Now().Add(endpointstream.ReaderTimeout - 12*time.Second)
			parentEnd := deadline.Add(time.Minute)
			if earlier {
				parentEnd = deadline.Add(-time.Second)
			}
			parent, cancelParent := context.WithDeadline(t.Context(), parentEnd)
			defer cancelParent()
			owner := &deadlineSetupOwner{}
			server := &server{ctx: parent, owner: owner}
			peer := &deadlineResetPeer{wake: make(chan struct{})}
			stream, cancel, err := openAttachment(parent, peer, deadline, func(ctx context.Context) (endpointstream.Stream, error) {
				return owner.Open(ctx, endpointstream.Request{})
			}, func(_ endpointstream.Stream, err error) { server.retainCleanupFailure(err) })
			if err != nil {
				t.Fatal(err)
			}
			defer cancel()
			defer stream.Close()
			if got, ok := owner.ctx.Deadline(); !ok || !got.Equal(parentEnd) {
				t.Fatalf("setup changed original transfer lifetime: %v, want %v", got, parentEnd)
			}
			if !peer.restored.Equal(parentEnd) {
				t.Fatalf("socket lifetime differs from the original parent: %v", peer.restored)
			}
			cancelParent()
			if !errors.Is(owner.ctx.Err(), context.Canceled) {
				t.Fatalf("returned stream lost original cancellation: %v", owner.ctx.Err())
			}
		})
	}
}

func TestSetupDeadlineResetRetainsAndJoinsCleanup(t *testing.T) {
	setupErr := errors.New("reset sentinel")
	cleanupErr := errors.New("cleanup sentinel")
	owner := &cleanupSequenceOwner{failure: cleanupErr}
	server := &server{ctx: t.Context(), owner: owner}
	// This seam injects a deadline reset failure; it is not a real socket failure.
	attachment, cancel, err := openAttachment(server.ctx, &deadlineResetPeer{wake: make(chan struct{}), failure: setupErr}, time.Now().Add(endpointstream.ReaderTimeout), func(ctx context.Context) (endpointstream.Stream, error) {
		return owner.Open(ctx, endpointstream.Request{})
	}, func(_ endpointstream.Stream, err error) { server.retainCleanupFailure(err) })
	if attachment != nil || cancel != nil || !errors.Is(err, setupErr) || !errors.Is(err, cleanupErr) {
		t.Fatalf("reset failure lost ownership/error: %v", err)
	}
	if !errors.Is(server.err, cleanupErr) {
		t.Fatalf("cleanup not retained: %v", server.err)
	}
	if outcome := classifySetupRefusal(err); outcome.Class != endpointstream.ServiceUnavailable {
		t.Fatalf("reset refusal = %+v", outcome)
	}
	for range 40 {
		server.retainCleanupFailure(errors.New("later failure"))
	}
	if server.err != cleanupErr {
		t.Fatalf("cleanup history replaced or grew: %v", server.err)
	}
}

func TestServerCloseWaitsForCanceledSetupStream(t *testing.T) {
	failure := errors.New("late setup cleanup")
	stream := &joinedSetupStream{cleanupSequenceStream: cleanupSequenceStream{failure: failure}, entered: make(chan struct{}), release: make(chan struct{})}
	owner := canceledHandoffOwner{entered: make(chan struct{}), stream: stream}
	path := shortClientSocketPath(t)
	public, err := Listen(path, owner)
	if err != nil {
		t.Fatal(err)
	}
	var release sync.Once
	unblock := func() { release.Do(func() { close(stream.release) }) }
	defer public.Close()
	defer unblock()
	peer, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	raw, err := endpointstream.EncodeRequest(endpointstream.Request{Destination: endpointstream.TargetLink, Value: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = peer.Write(raw); err != nil {
		t.Fatal(err)
	}
	select {
	case <-owner.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("setup not entered")
	}
	closed := make(chan error, 1)
	go func() { closed <- public.Close() }()
	select {
	case <-stream.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("setup stream cleanup not entered")
	}
	select {
	case err := <-closed:
		t.Fatalf("Close returned before setup cleanup joined: %v", err)
	default:
	}
	unblock()
	select {
	case err := <-closed:
		if !errors.Is(err, failure) {
			t.Fatalf("Close lost joined error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not join setup")
	}
}

func TestSetupCleanupCannotReclassifyRefusal(t *testing.T) {
	for _, setupErr := range []error{context.Canceled, endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.CapacityUnavailable, Reason: "bounded refusal"}), errors.New("setup sentinel")} {
		for _, cleanupErr := range []error{context.DeadlineExceeded, context.Canceled, errors.New("raw private cleanup")} {
			server := &server{}
			err := closeRefusedAttachment(&cleanupSequenceStream{failure: cleanupErr}, setupErr, func(_ endpointstream.Stream, err error) { server.retainCleanupFailure(err) })
			if !errors.Is(err, setupErr) || !errors.Is(err, cleanupErr) {
				t.Fatalf("local errors lost: %v", err)
			}
			if got, want := classifySetupRefusal(err), classifySetupRefusal(setupErr); got != want {
				t.Fatalf("cleanup changed refusal: got %+v want %+v", got, want)
			}
			if server.err != cleanupErr {
				t.Fatalf("cleanup not retained: %v", server.err)
			}
		}
	}
}

type joinedSetupTestError struct {
	error
	cause error
}

func (failure joinedSetupTestError) SetupFailureCause() error { return failure.cause }
func (failure joinedSetupTestError) Unwrap() error            { return failure.error }

func TestOpenedSetupFailureKeepsCleanupSeparateFromRefusal(t *testing.T) {
	refusal := endpointstream.Outcome{Class: endpointstream.CapacityUnavailable, Reason: "bounded refusal"}
	cause := endpointstream.Refuse(refusal)
	for _, test := range []struct {
		name            string
		cleanup, caller error
		want            endpointstream.OutcomeClass
	}{
		{name: "cleanup canceled", cleanup: context.Canceled, want: refusal.Class},
		{name: "cleanup timed out", cleanup: context.DeadlineExceeded, want: refusal.Class},
		{name: "caller canceled", cleanup: context.DeadlineExceeded, caller: context.Canceled, want: endpointstream.LocalCancellation},
		{name: "caller timed out", cleanup: context.Canceled, caller: context.DeadlineExceeded, want: endpointstream.LocalTimeout},
	} {
		t.Run(test.name, func(t *testing.T) {
			parent, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			peer := &deadlineResetPeer{wake: make(chan struct{})}
			_, _, err := openAttachment(parent, peer, time.Now().Add(time.Minute), func(context.Context) (endpointstream.Stream, error) {
				if test.caller != nil {
					cancel(test.caller)
				}
				return nil, joinedSetupTestError{error: errors.Join(cause, test.cleanup), cause: cause}
			}, func(endpointstream.Stream, error) { t.Error("opener returned no stream to join") })
			if !errors.Is(err, cause) || !errors.Is(err, test.cleanup) || test.caller != nil && !errors.Is(err, test.caller) {
				t.Fatalf("lost local setup or cleanup cause: %v", err)
			}
			if got := classifySetupRefusal(err); got.Class != test.want || test.caller == nil && got != refusal {
				t.Fatalf("refusal = %+v, want %q", got, test.want)
			}
		})
	}
}

func TestRefusalPrioritizesSetupCancellation(t *testing.T) {
	classified := endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.ServiceUnavailable, Reason: "selected service is unavailable"})
	for _, test := range []struct {
		name string
		err  error
		want endpointstream.OutcomeClass
	}{
		{name: "cancellation", err: errors.Join(classified, context.Canceled), want: endpointstream.LocalCancellation},
		{name: "deadline", err: errors.Join(classified, context.DeadlineExceeded), want: endpointstream.LocalTimeout},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := classifySetupRefusal(test.err); got.Class != test.want {
				t.Fatalf("setup refusal = %+v, want class %q", got, test.want)
			}
		})
	}
}

// Delay the real socket read until its interrupt is armed. Data or EOF queued
// by the peer must still refuse the handoff if the deadline wins the read.
type interruptedSetupSocket struct {
	setupSocket
	wake chan struct{}
}

func (peer interruptedSetupSocket) Read(data []byte) (int, error) {
	<-peer.wake
	return peer.UnixConn.Read(data)
}
func (peer interruptedSetupSocket) SetReadDeadline(deadline time.Time) error {
	err := peer.UnixConn.SetReadDeadline(deadline)
	close(peer.wake)
	return err
}

func TestInterruptedSetupReadChecksQueuedPeerAtHandoff(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
	}{{"closed", io.EOF}, {"early-input", errEarlyInput}} {
		t.Run(tc.name, func(t *testing.T) {
			addr := &net.UnixAddr{Net: "unix", Name: shortClientSocketPath(t)}
			listener, err := net.ListenUnix("unix", addr)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			peer, err := net.DialUnix("unix", nil, addr)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			local, err := listener.AcceptUnix()
			if err != nil {
				t.Fatal(err)
			}
			defer local.Close()
			setup := interruptedSetupSocket{setupSocket{local}, make(chan struct{})}
			failure := errors.New("late Stream cleanup")
			var retained error
			stream, cancel, err := openAttachment(t.Context(), setup, time.Now().Add(3*time.Second), func(ctx context.Context) (endpointstream.Stream, error) {
				if tc.cause == io.EOF {
					err = peer.Close()
				} else {
					_, err = peer.Write([]byte{0xff})
				}
				return &cleanupSequenceStream{failure: failure}, err
			}, func(_ endpointstream.Stream, err error) { retained = err })
			if cancel != nil {
				cancel()
			}
			if stream != nil || !errors.Is(err, tc.cause) || !errors.Is(err, context.Canceled) || !errors.Is(err, failure) || retained != failure {
				t.Fatal("handoff did not retain the original peer and cleanup errors", err, retained)
			}
		})
	}
}

func TestReaderRequestDeadlineRefusals(t *testing.T) {
	raw, err := endpointstream.EncodeRequest(endpointstream.Request{Destination: endpointstream.TargetLink, Value: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name  string
		input []byte
	}{
		{name: "header", input: raw[:6]},
		{name: "body", input: raw[:8]},
	} {
		t.Run(test.name, func(t *testing.T) {
			local, peer := connectedLocalSockets(t)
			if err := peer.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := peer.Write(test.input); err != nil {
				t.Fatal(err)
			}
			owner := &cleanupSequenceOwner{}
			srv := &server{ctx: t.Context(), owner: owner}
			// Only the acceptance timestamp is synthetic. The handler and both
			// deadline-sensitive socket operations are the production ones.
			deadline := time.Now().Add(200 * time.Millisecond)
			srv.handle(local, deadline.Add(-15*time.Second))
			if time.Now().Before(deadline) {
				t.Fatal("handler stopped before the original deadline")
			}
			if owner.calls.Load() != 0 {
				t.Fatal("incomplete request reached the owner")
			}
			var status [1]byte
			if _, err := io.ReadFull(peer, status[:]); err != nil || status[0] != 0 {
				t.Fatalf("refusal status = %v, %v", status, err)
			}
			outcome, err := endpointstream.ReadRefusal(peer)
			if err != nil || outcome.Class != endpointstream.LocalTimeout {
				t.Fatalf("refusal = %+v, %v", outcome, err)
			}
			if n, err := peer.Read(status[:]); n != 0 || err != io.EOF {
				t.Fatalf("terminal refusal did not end the socket: %d, %v", n, err)
			}
		})
	}
}

func TestReaderRefusalBoundsBlockedWrite(t *testing.T) {
	local, _ := connectedLocalSockets(t)
	// Fill the AF_UNIX send queue while the peer remains connected and idle.
	if err := local.SetWriteBuffer(1024); err != nil {
		t.Fatal(err)
	}
	if err := local.SetWriteDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Write(bytes.Repeat([]byte{1}, endpointstream.MaximumFrame)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("could not block the sender: %v", err)
	}
	started := time.Now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		writeReaderRefusal(local, started.Add(-time.Second), context.DeadlineExceeded)
	}()
	select {
	case <-done:
		if time.Since(started) < localOutcomeWriteTimeout {
			t.Fatal("late refusal did not get its write window")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("late refusal did not bound the blocked write")
	}
}
