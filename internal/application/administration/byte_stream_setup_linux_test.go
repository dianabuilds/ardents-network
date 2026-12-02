package administration

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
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
	terminal chan endpointstream.Outcome
}

func (s waitingStream) Write(b []byte) (int, error)         { return len(b), nil }
func (s waitingStream) CloseInput() error                   { return nil }
func (s waitingStream) Done() <-chan endpointstream.Outcome { return s.terminal }

func TestEstablishedPublicationOutlivesSetupWindow(t *testing.T) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("ps-%d.sock", time.Now().UnixNano()))
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	input, output := io.Pipe()
	defer input.Close()
	defer output.Close()
	outcome := make(chan endpointstream.Outcome, 1)
	opened := make(chan context.Context, 1)
	owner := waitingPublisher{open: func(ctx context.Context) (endpointstream.Stream, error) {
		opened <- ctx
		return waitingStream{input, outcome}, nil
	}}
	srv := server{ctx: t.Context(), owner: owner}
	joined := make(chan error, 1)
	go func() {
		conn, err := listener.AcceptUnix()
		if err == nil {
			srv.handleByteStream(conn, []byte(endpointstream.PublishByteStreamRequest), time.Now().Add(-endpointstream.PublisherSetupTimeout+300*time.Millisecond))
			// ServeStream owns and joins the accepted socket.
			_ = conn.Close()
		}
		joined <- err
	}()
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var status [1]byte
	if _, err := io.ReadFull(conn, status[:]); err != nil || status[0] != 1 {
		t.Fatalf("opening status %d: %v", status[0], err)
	}
	ctx := <-opened
	var frame [4]byte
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
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
}
