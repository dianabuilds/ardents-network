package client

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

func TestApplicationStreamCopiesBytesAndRequiresAuthenticatedCompletion(t *testing.T) {
	for _, outcome := range []endpointstream.OutcomeClass{endpointstream.CleanClose, endpointstream.IndeterminateFailure} {
		t.Run(string(outcome), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			sent := []byte{0, 255, 128, 1}
			response := []byte{254, 0, 129}
			stream := &applicationStreamFixture{
				reader: bytes.NewReader(response),
				eof:    make(chan struct{}),
				done:   make(chan endpointstream.Outcome, 1),
				result: outcome,
			}
			output := new(streamOutputFixture)
			err := exchangeStream(ctx, stream, io.NopCloser(bytes.NewReader(sent)), output)
			if (err == nil) != (outcome == endpointstream.CleanClose) {
				t.Fatalf("result = %v for %s", err, outcome)
			}
			if !bytes.Equal(stream.received.Bytes(), sent) || !bytes.Equal(output.Bytes(), response) {
				t.Fatalf("unexpected byte exchange: %x, %x", stream.received.Bytes(), output.Bytes())
			}
		})
	}
}

type applicationStreamFixture struct {
	reader   *bytes.Reader
	received bytes.Buffer
	eof      chan struct{}
	done     chan endpointstream.Outcome
	result   endpointstream.OutcomeClass
}

func (stream *applicationStreamFixture) Read(body []byte) (int, error) {
	<-stream.eof
	return stream.reader.Read(body)
}

func (stream *applicationStreamFixture) Write(body []byte) (int, error) {
	return stream.received.Write(body)
}

func (stream *applicationStreamFixture) CloseInput() error {
	close(stream.eof)
	stream.done <- endpointstream.Outcome{Class: stream.result}
	return nil
}

func (stream *applicationStreamFixture) Close() error { return nil }

func (stream *applicationStreamFixture) Done() <-chan endpointstream.Outcome { return stream.done }

type streamOutputFixture struct{ bytes.Buffer }

func (*streamOutputFixture) Close() error { return nil }

func TestExchangeDrainsOutputAfterTerminalRefusesInput(t *testing.T) {
	for _, operation := range []string{"Write", "CloseInput"} {
		for _, class := range []endpointstream.OutcomeClass{endpointstream.CleanClose, endpointstream.IndeterminateFailure} {
			t.Run(operation+"/"+string(class), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					checkExchangeAfterTerminal(t, operation, class)
				})
			})
		}
	}
}

// Delay only delivery of the real client's outcome to the exchange select.
// All byte I/O, output admission and attachment cleanup use the dialed stream.
type delayedExchangeOutcome struct {
	endpointstream.Stream
	terminal chan endpointstream.Outcome
}

func (stream delayedExchangeOutcome) Done() <-chan endpointstream.Outcome { return stream.terminal }

func checkExchangeAfterTerminal(t *testing.T, operation string, class endpointstream.OutcomeClass) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	application, peer := dialConnectedPeer(t, ctx)
	stream := delayedExchangeOutcome{application, make(chan endpointstream.Outcome, 1)}
	stdin, feed := io.Pipe()
	defer feed.Close()
	drain, stdout := io.Pipe()
	defer drain.Close()
	joined := make(chan struct{})
	var exchangeErr error
	go func() {
		exchangeErr = exchangeStream(ctx, stream, stdin, stdout)
		close(joined)
	}()

	response := []byte{0, 255, 42}
	if err := endpointstream.WriteData(peer, response); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Write(make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
	want := endpointstream.Outcome{Class: class, Reason: "terminal before stdin"}
	if err := writeClientPeerTerminal(peer, want); err != nil {
		t.Fatal(err)
	}
	got := <-application.Done()
	if got != want {
		t.Fatalf("Dial outcome = %+v, want %+v", got, want)
	}
	if operation == "Write" {
		if _, err := feed.Write([]byte("X")); err != nil {
			t.Fatal(err)
		}
	}
	if err := feed.Close(); err != nil {
		t.Fatal(err)
	}
	// No more socket I/O is pending. Only sent can complete: stdout still
	// holds the response, and the exchange cannot yet select Done.
	synctest.Wait()
	stream.terminal <- got
	close(stream.terminal)
	synctest.Wait()
	select {
	case <-joined:
		t.Error("exchange returned before stdout drained")
	default:
	}
	output, err := io.ReadAll(drain)
	if err != nil || !bytes.Equal(output, response) {
		t.Errorf("stdout = %x, %v; want %x", output, err, response)
	}
	<-joined
	if class == endpointstream.CleanClose {
		if exchangeErr != nil {
			t.Errorf("clean exchange = %v", exchangeErr)
		}
	} else if exchangeErr == nil || exchangeErr.Error() != "authenticated stream did not complete (indeterminate failure): terminal before stdin" {
		t.Errorf("exchange lost the original terminal failure: %v", exchangeErr)
	}
}

func TestExchangeAbortsAnAdmittedWrite(t *testing.T) {
	for _, cause := range []string{"stream close", "caller cancellation"} {
		t.Run(cause, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			application, peer := dialConnectedPeer(t, ctx)
			// Finish the response direction first so it cannot trigger the abort.
			if _, err := peer.Write(make([]byte, 4)); err != nil {
				t.Fatal(err)
			}
			if _, err := application.Read(make([]byte, 1)); err != io.EOF {
				t.Fatalf("response EOF = %v", err)
			}
			// Keep Done out of the select to isolate the transport or caller error.
			stream := delayedExchangeOutcome{application, make(chan endpointstream.Outcome)}
			result := make(chan error, 1)
			go func() {
				input := io.NopCloser(bytes.NewReader(make([]byte, 8<<20)))
				result <- exchangeStream(ctx, stream, input, new(streamOutputFixture))
			}()
			if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			var header [4]byte
			if _, err := io.ReadFull(peer, header[:]); err != nil {
				t.Fatal(err)
			}
			if cause == "caller cancellation" {
				cancel()
			} else if err := application.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-result:
				if !errors.Is(err, net.ErrClosed) || !errors.Is(err, context.Canceled) {
					t.Fatalf("interrupted transport write = %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("exchange failed to join the interrupted write")
			}
		})
	}
}

func TestApplicationStreamTerminalInterruptsIdleInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	input, writer := io.Pipe()
	defer writer.Close()
	response := []byte{255, 0, 128}
	stream := &applicationStreamFixture{
		reader: bytes.NewReader(response),
		eof:    make(chan struct{}),
		done:   make(chan endpointstream.Outcome, 1),
	}
	close(stream.eof)
	stream.done <- endpointstream.Outcome{Class: endpointstream.CleanClose}

	output := new(streamOutputFixture)
	if err := exchangeStream(ctx, stream, input, output); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(output.Bytes(), response) {
		t.Fatalf("terminal discarded output: %x", output.Bytes())
	}
}

func TestApplicationStreamTerminalInterruptsBlockedWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	stream := &streamWithBlockedWrite{
		applicationStreamFixture: applicationStreamFixture{
			reader: bytes.NewReader([]byte{42}),
			eof:    make(chan struct{}),
			done:   make(chan endpointstream.Outcome, 1),
		},
		writing: make(chan struct{}),
		closed:  make(chan struct{}),
	}
	go func() {
		select {
		case <-stream.writing:
			close(stream.eof)
			stream.done <- endpointstream.Outcome{Class: endpointstream.CleanClose}
		case <-ctx.Done():
			close(stream.eof)
		}
	}()
	output := new(streamOutputFixture)
	if err := exchangeStream(ctx, stream, io.NopCloser(bytes.NewReader([]byte{255})), output); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(output.Bytes(), []byte{42}) {
		t.Fatalf("terminal discarded output: %x", output.Bytes())
	}
}

type streamWithBlockedWrite struct {
	applicationStreamFixture
	writing chan struct{}
	closed  chan struct{}
}

func (stream *streamWithBlockedWrite) Write([]byte) (int, error) {
	close(stream.writing)
	<-stream.closed
	return 0, net.ErrClosed
}

func (stream *streamWithBlockedWrite) Close() error {
	close(stream.closed)
	return nil
}

type lastInput struct {
	failure error
	closed  chan struct{}
}

func (in lastInput) Read(p []byte) (int, error) {
	return copy(p, "X"), in.failure
}

func (in lastInput) Close() error {
	close(in.closed)
	return nil
}

type gatedExchangeWrite struct {
	delayedExchangeOutcome
	started, release chan struct{}
	refused          chan error
}

func (s gatedExchangeWrite) Write(p []byte) (int, error) {
	close(s.started)
	<-s.release
	n, err := s.Stream.Write(p)
	s.refused <- err
	return n, err
}

func TestExchangeLastByteAfterTerminal(t *testing.T) {
	for _, order := range []string{"sender-first", "done-first"} {
		for _, test := range []struct {
			name string
			err  error
		}{
			{"failure", errors.New("stdin failed with final byte")},
			{"EOF", io.EOF},
		} {
			t.Run(order+"/"+test.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					checkLastByteAfterTerminal(t, order, test.err)
				})
			})
		}
	}
}

func checkLastByteAfterTerminal(t *testing.T, order string, readErr error) {
	t.Helper()
	application, peer := dialConnectedPeer(t, t.Context())
	stream := gatedExchangeWrite{
		delayedExchangeOutcome: delayedExchangeOutcome{application, make(chan endpointstream.Outcome, 1)},
		started:                make(chan struct{}),
		release:                make(chan struct{}),
		refused:                make(chan error, 1),
	}
	input := lastInput{readErr, make(chan struct{})}
	drain, stdout := io.Pipe()
	defer drain.Close()
	result := make(chan error, 1)
	go func() { result <- exchangeStream(t.Context(), stream, input, stdout) }()
	// The source has already returned both data and its error.
	<-stream.started
	response := []byte{0, 255, 42}
	if err := endpointstream.WriteData(peer, response); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Write(make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
	want := endpointstream.Outcome{Class: endpointstream.CleanClose}
	receivePeerOutcome(t, application, peer, want)
	if order == "done-first" {
		stream.terminal <- want
		<-input.closed
	}
	close(stream.release)
	if err := <-stream.refused; err != errOutputAfterTerminal {
		t.Fatalf("Write = %v", err)
	}
	// stdout is blocked, so the select must consume sent before
	// we make Done available in the sender-first case.
	synctest.Wait()
	if order == "sender-first" {
		stream.terminal <- want
	}
	synctest.Wait()
	if got, err := io.ReadAll(drain); err != nil || !bytes.Equal(got, response) {
		t.Errorf("stdout = %x, %v", got, err)
	}
	err := <-result
	if readErr == io.EOF {
		if err != nil {
			t.Errorf("clean exchange = %v", err)
		}
	} else if !errors.Is(err, readErr) || errors.Is(err, errOutputAfterTerminal) || errors.Is(err, context.Canceled) {
		t.Errorf("exchange = %v, want stdin failure", err)
	}
	if n, err := peer.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Errorf("peer after exchange = %d, %v, want EOF", n, err)
	}
}
