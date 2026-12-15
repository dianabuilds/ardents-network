package reader

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

func TestResultStreamReceivesBytesAfterClosingItsSendingDirection(t *testing.T) {
	_, cancel := context.WithCancel(t.Context())
	defer cancel()
	request, input := io.Pipe()
	output, response := io.Pipe()
	stream := &resultStream{input: input, output: output, cancel: cancel, joined: make(chan struct{})}
	defer stream.Close()
	sent := []byte{0, 0xff}
	reply := []byte{0x80, 0}
	go func() {
		defer close(stream.joined)
		defer request.Close()
		body, err := io.ReadAll(request)
		if err == nil && !bytes.Equal(body, sent) {
			err = errors.New("sending direction changed the bytes")
		}
		if err == nil {
			_, err = response.Write(reply)
		}
		stream.err = err
		_ = response.CloseWithError(err)
	}()
	if _, err := stream.Write(sent); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseInput(); err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(stream); err != nil || !bytes.Equal(body, reply) {
		t.Fatalf("received %x, %v", body, err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestResultStreamCloseJoinsOriginalSettlement(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	request, input := io.Pipe()
	output, response := io.Pipe()
	defer request.Close()
	defer response.Close()
	release := make(chan struct{})
	settled := errors.New("original cleanup failed")
	stream := &resultStream{input: input, output: output, cancel: cancel, joined: make(chan struct{})}
	go func() {
		<-ctx.Done()
		<-release
		stream.err = settled
		close(stream.joined)
	}()
	completed := make(chan error, 1)
	go func() { completed <- stream.Close() }()
	<-ctx.Done()
	select {
	case <-stream.Done():
		t.Fatal("cancellation reported completion before settlement")
	default:
	}
	select {
	case <-completed:
		t.Fatal("Close returned before original settlement")
	default:
	}
	close(release)
	if err := <-completed; !errors.Is(err, settled) {
		t.Fatal("lost original cleanup failure", err)
	}
	if err := stream.Close(); !errors.Is(err, settled) {
		t.Fatal("repeated Close lost retained failure", err)
	}
}

func TestResultStreamJoinedCleanupSeparatesPhysicalReceipt(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	request, input := io.Pipe()
	output, response := io.Pipe()
	defer request.Close()
	defer response.Close()
	release := make(chan struct{})
	logical := errors.New("original request refused")
	physical := errors.New("original physical cleanup failed")
	stream := &resultStream{input: input, output: output, cancel: cancel, joined: make(chan struct{})}
	go func() {
		<-ctx.Done()
		<-release
		stream.err = errors.Join(logical, physical)
		stream.cleanup = physical
		close(stream.joined)
	}()
	completed := make(chan error, 1)
	cleanup := make(chan error, 1)
	go func() { completed <- stream.Close() }()
	go func() { cleanup <- stream.JoinedCleanup() }()
	<-ctx.Done()
	select {
	case <-completed:
		t.Fatal("Close returned before original settlement")
	case <-cleanup:
		t.Fatal("JoinedCleanup returned before original settlement")
	default:
	}
	close(release)
	if err := <-completed; !errors.Is(err, logical) || !errors.Is(err, physical) {
		t.Fatal("Close lost the full request outcome", err)
	}
	if err := <-cleanup; !errors.Is(err, physical) || errors.Is(err, logical) {
		t.Fatal("JoinedCleanup lost the exact physical receipt", err)
	}
	if err := stream.JoinedCleanup(); !errors.Is(err, physical) || errors.Is(err, logical) {
		t.Fatal("repeated JoinedCleanup changed the retained receipt", err)
	}
}

func TestLineStopsOnlyOnJoinedLocalReceipt(t *testing.T) {
	logical := errors.New("unconfirmed terminal")
	for _, failure := range []error{nil, logical} {
		calls := 0
		stream := &resultStream{joined: make(chan struct{}), err: failure, finish: func(err error) {
			calls++
			if err != failure {
				t.Fatal("lost the actual outcome", err)
			}
		}}
		close(stream.joined)
		if stream.Close() != failure || calls != 0 {
			t.Fatal("premature participant stop")
		}
		for range 2 {
			if stream.JoinedCleanup() != nil {
				t.Fatal("unexpected cleanup error")
			}
		}
		if calls != 1 {
			t.Fatal("completion signals", calls)
		}
	}
}
