//go:build linux

package client

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

func TestByteStreamResponseEOFPreservesSending(t *testing.T) {
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()
	deadline := time.Now().Add(time.Second)
	_ = local.SetDeadline(deadline)
	_ = peer.SetDeadline(deadline)
	stream := newClientWithStop(halfCloseTestTransport{local}, nil)
	stream.directionalEOF = true
	go stream.receive()
	defer stream.Close()

	terminal := make(chan error, 1)
	go func() {
		if _, err := peer.Write([]byte{0, 0, 0, 0}); err != nil {
			terminal <- err
			return
		}
		var frame [6]byte
		if _, err := io.ReadFull(peer, frame[:]); err != nil {
			terminal <- err
			return
		}
		if !bytes.Equal(frame[:], []byte{0, 0, 0, 2, 255, 0}) {
			terminal <- io.ErrUnexpectedEOF
			return
		}
		terminal <- endpointstream.WriteTerminal(peer, endpointstream.Outcome{Class: endpointstream.CleanClose, Reason: "complete"})
	}()

	if _, err := stream.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("response direction did not end independently: %v", err)
	}
	select {
	case <-stream.Done():
		t.Fatal("directional EOF published a terminal outcome")
	default:
	}
	if _, err := stream.Write([]byte{255, 0}); err != nil {
		t.Fatal(err)
	}
	if err := <-terminal; err != nil {
		t.Fatal(err)
	}
	if result := <-stream.Done(); result.Class != endpointstream.CleanClose {
		t.Fatal(result)
	}
}

type halfCloseTestTransport struct{ net.Conn }

func (halfCloseTestTransport) CloseWrite() error { return nil }

func TestExchangeDrainsAfterSocketWriteEPIPE(t *testing.T) {
	clean := endpointstream.Outcome{Class: endpointstream.CleanClose}
	refusal := endpointstream.Outcome{Class: endpointstream.IndeterminateFailure, Reason: "Service cleanup failed"}
	for _, test := range []struct {
		name         string
		closeInput   bool
		directionEOF bool
		terminal     endpointstream.Outcome
		truncate     bool
		want         string
	}{
		{name: "clean", directionEOF: true, terminal: clean},
		{name: "refusal", closeInput: true, terminal: refusal, want: "authenticated stream did not complete (indeterminate failure): Service cleanup failed"},
		{name: "clean without directional EOF", terminal: clean, want: "clean byte stream omitted directional EOF"},
		{name: "socket EOF without terminal", directionEOF: true, want: "Endpoint Application attachment ended without a terminal outcome"},
		{name: "socket EOF within terminal", terminal: refusal, truncate: true, want: "unexpected EOF"},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				application, peer := dialConnectedPeer(t, ctx)
				stream := observeSocketWrite(application)
				stdin, feed := io.Pipe()
				defer feed.Close()
				drain, pipe := io.Pipe()
				defer drain.Close()
				stdout := &observedExchangeOutput{PipeWriter: pipe, writing: make(chan struct{})}
				result := make(chan error, 1)
				go func() { result <- exchangeStream(ctx, stream, stdin, stdout) }()

				first, second := []byte{0, 255, 128}, []byte{1, 254, 0}
				if err := endpointstream.WriteData(peer, first); err != nil {
					t.Fatal(err)
				}
				<-stdout.writing
				// The second DATA cannot pass the receiver's pipe until stdout
				// accepts the first. Queue the rest on the original socket.
				if err := endpointstream.WriteData(peer, second); err != nil {
					t.Fatal(err)
				}
				var tail bytes.Buffer
				if test.directionEOF {
					tail.Write(make([]byte, 4))
				}
				if test.terminal.Class != "" {
					if err := writeClientPeerTerminal(&tail, test.terminal); err != nil {
						t.Fatal(err)
					}
					if test.truncate {
						tail.Truncate(tail.Len() - 1)
					}
				}
				if _, err := peer.Write(tail.Bytes()); err != nil {
					t.Fatal(err)
				}
				if err := peer.Close(); err != nil {
					t.Fatal(err)
				}
				if !test.closeInput {
					if _, err := feed.Write([]byte{42}); err != nil {
						t.Fatal(err)
					}
				}
				if err := feed.Close(); err != nil {
					t.Fatal(err)
				}
				stream.requireEPIPE(t)
				synctest.Wait()

				actual, err := io.ReadAll(drain)
				if want := append(first, second...); err != nil || !bytes.Equal(actual, want) {
					t.Errorf("stdout = %x, %v; want %x", actual, err, want)
				}
				outcome := <-result
				if test.want == "" {
					if outcome != nil {
						t.Errorf("clean exchange = %v", outcome)
					}
				} else if outcome == nil || !strings.Contains(outcome.Error(), test.want) || errors.Is(outcome, syscall.EPIPE) {
					t.Errorf("exchange = %v; want %q", outcome, test.want)
				}
			})
		})
	}
}

func TestExchangeCallerInterruptsReceiveAfterSocketWriteEPIPE(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			var ctx context.Context
			var cancel context.CancelFunc
			if cause == context.DeadlineExceeded {
				ctx, cancel = context.WithTimeout(t.Context(), time.Second)
			} else {
				ctx, cancel = context.WithCancel(t.Context())
			}
			defer cancel()
			application, peer := dialConnectedPeer(t, ctx)
			stream := observeSocketWrite(application)
			stdin, feed := exchangeTestPipe(t)
			_, stdout := exchangeTestPipe(t)
			result := make(chan error, 1)
			go func() { result <- exchangeStream(ctx, stream, stdin, stdout) }()
			// Shut only the peer's read half. Reception has no outcome and
			// remains blocked on the socket until the original caller ends it.
			if err := peer.CloseRead(); err != nil {
				t.Fatal(err)
			}
			if _, err := feed.Write([]byte{42}); err != nil {
				t.Fatal(err)
			}
			stream.requireEPIPE(t)
			if cause == context.Canceled {
				cancel()
			}
			select {
			case err := <-result:
				if !errors.Is(err, cause) || errors.Is(err, syscall.EPIPE) {
					t.Errorf("exchange = %v; want caller %v", err, cause)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("exchange did not join after caller interruption")
			}
			var data [1]byte
			if _, err := stdin.Stat(); !errors.Is(err, os.ErrClosed) {
				t.Errorf("owned stdin is still open: %v", err)
			}
			if _, err := stdout.Stat(); !errors.Is(err, os.ErrClosed) {
				t.Errorf("owned stdout is still open: %v", err)
			}
			if _, err := peer.Write(data[:]); !errors.Is(err, syscall.EPIPE) {
				t.Errorf("owned Unix socket is still open: %v", err)
			}
		})
	}
}

func TestExchangeKeepsConsoleErrorsWithEPIPE(t *testing.T) {
	t.Run("stdin", func(t *testing.T) {
		for _, test := range []struct{ name, data string }{{"read error", ""}, {"read error with bytes", "data"}} {
			t.Run(test.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				application, peer := dialConnectedPeer(t, ctx)
				if err := peer.CloseRead(); err != nil {
					t.Fatal(err)
				}
				failure := &os.PathError{Op: "read", Path: "stdin", Err: syscall.EPIPE}
				input := io.NopCloser(failingExchangeInput{data: test.data, err: failure})
				err := exchangeStream(ctx, application, input, new(streamOutputFixture))
				if !errors.Is(err, failure) || !errors.Is(err, context.Canceled) {
					t.Errorf("exchange = %v; want original stdin failure", err)
				}
			})
		}
	})
	t.Run("stdout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		application, peer := dialConnectedPeer(t, ctx)
		stdin, _ := exchangeTestPipe(t)
		drain, stdout := exchangeTestPipe(t)
		if err := drain.Close(); err != nil {
			t.Fatal(err)
		}
		if err := endpointstream.WriteData(peer, []byte{42}); err != nil {
			t.Fatal(err)
		}
		err := exchangeStream(ctx, application, stdin, stdout)
		// stdin is idle and the Unix peer is open, so only stdout can
		// produce EPIPE here.
		if !errors.Is(err, syscall.EPIPE) || !errors.Is(err, context.Canceled) {
			t.Errorf("exchange = %v; want original stdout write failure", err)
		}
	})
}

type failingExchangeInput struct {
	data string
	err  error
}

func (input failingExchangeInput) Read(destination []byte) (int, error) {
	return copy(destination, input.data), input.err
}

type observedExchangeOutput struct {
	*io.PipeWriter
	writing chan struct{}
	once    sync.Once
}

func (output *observedExchangeOutput) Write(data []byte) (int, error) {
	output.once.Do(func() { close(output.writing) })
	return output.PipeWriter.Write(data)
}

type observedSocketWrite struct {
	endpointstream.Stream
	result chan error
}

func observeSocketWrite(stream endpointstream.Stream) observedSocketWrite {
	return observedSocketWrite{Stream: stream, result: make(chan error, 1)}
}

func (stream observedSocketWrite) Write(data []byte) (int, error) {
	n, err := stream.Stream.Write(data)
	stream.result <- err
	return n, err
}

func (stream observedSocketWrite) CloseInput() error {
	err := stream.Stream.CloseInput()
	stream.result <- err
	return err
}

func (stream observedSocketWrite) requireEPIPE(t *testing.T) {
	t.Helper()
	select {
	case err := <-stream.result:
		if !errors.Is(err, syscall.EPIPE) {
			t.Fatalf("outbound socket operation = %v; want EPIPE", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("outbound socket operation did not finish")
	}
}

func exchangeTestPipe(t *testing.T) (reader, writer *os.File) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })
	return reader, writer
}
