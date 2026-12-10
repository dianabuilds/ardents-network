//go:build linux

package localread_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer/localread"
)

func TestDocumentReadReportsInputFailureBeforeDial(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(reader.Close(), writer.Close()); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name  string
		input io.Reader
		cause error
	}{
		{"device failure", iotest.ErrReader(&os.PathError{Op: "read", Path: "private-device", Err: syscall.EIO}), syscall.EIO},
		{"device failure after four bytes", io.MultiReader(strings.NewReader("fixt"), iotest.ErrReader(syscall.EIO)), syscall.EIO},
		{"closed pipe", reader, os.ErrClosed},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			peer := &documentReadPeer{response: []byte("secret"), class: endpointstream.CleanClose}
			output := &documentOutput{}
			err := localread.Run(t.Context(), documentReadSocket(t, peer), io.NopCloser(scenario.input), output)
			if !errors.Is(err, scenario.cause) || errors.Is(err, endpointstream.ErrInvalidLocalInput) ||
				localread.Failure(err) != "could not read Target Link from standard input" ||
				output.Len() != 0 || peer.opens.Load() != 0 {
				t.Fatalf("read error=%v, want cause %v; diagnostic=%q, stdout=%q, opens=%d",
					err, scenario.cause, localread.Failure(err), output, peer.opens.Load())
			}
		})
	}
}

func TestDocumentReadWaitsForEOFAndInteractiveAcceptsEnter(t *testing.T) {
	for _, interactive := range []bool{false, true} {
		t.Run(map[bool]string{false: "redirected", true: "interactive"}[interactive], func(t *testing.T) {
			peer := &documentReadPeer{destination: "fixture-link", response: []byte("ok"), class: endpointstream.CleanClose}
			socket := documentReadSocket(t, peer)
			input, writer := io.Pipe()
			defer writer.Close()
			output := &documentOutput{}
			done := make(chan error, 1)
			go func() {
				if interactive {
					done <- localread.RunInteractive(t.Context(), socket, input, output)
				} else {
					done <- localread.Run(t.Context(), socket, input, output)
				}
			}()
			if _, err := writer.Write([]byte("fixture-link\n")); err != nil {
				t.Fatal(err)
			}
			if !interactive {
				select {
				case err := <-done:
					t.Fatalf("returned before EOF: %v", err)
				case <-time.After(100 * time.Millisecond):
				}
				if peer.opens.Load() != 0 {
					t.Fatal("connected before EOF")
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-done:
				if err != nil || output.String() != "ok" || peer.opens.Load() != 1 {
					t.Fatalf("error=%v output=%q opens=%d", err, output.String(), peer.opens.Load())
				}
			case <-time.After(3 * time.Second):
				t.Fatal("read did not complete")
			}
		})
	}
}

func TestDocumentReadHonorsEarlierCallerDeadlineDuringSetup(t *testing.T) {
	peer := &setupBlockingDocumentReadPeer{entered: make(chan struct{})}
	socket := documentReadSocket(t, peer)
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	output := &documentOutput{}
	done := make(chan error, 1)
	go func() {
		done <- localread.Run(ctx, socket, io.NopCloser(strings.NewReader("fixture-link\n")), output)
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) || localread.Failure(err) != "read timed out" || output.Len() != 0 {
			t.Fatalf("caller deadline: error=%v output=%q", err, output.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Reader stayed in setup after the earlier caller deadline")
	}
	select {
	case <-peer.entered:
	default:
		t.Fatal("caller deadline elapsed without the fixture receiving the AAI4 request")
	}
}

func TestReadCommandPresentsSafeTextAfterOneConnection(t *testing.T) {
	binary := buildArdentsNext(t)
	maximum := bytes.Repeat([]byte("x"), filetransfer.MaximumBytes+1)
	for _, sample := range []struct {
		body, output []byte
	}{
		{nil, nil},
		{[]byte("safe\n\x1b[31m\u202etext\t\u0085"), []byte("safe\n\\u001b[31m\\u202etext\t\\u0085")},
		{maximum, maximum},
	} {
		peer := &documentReadPeer{response: sample.body, class: endpointstream.CleanClose}
		socket := documentReadSocket(t, peer)
		var output, diagnostic bytes.Buffer
		command := exec.CommandContext(t.Context(), binary, "read", socket)
		command.Stdin = strings.NewReader("fixture-link\n")
		command.Stdout, command.Stderr = &output, &diagnostic
		if err := command.Run(); err != nil || !bytes.Equal(output.Bytes(), sample.output) ||
			diagnostic.String() != `{"operation":"application.read","phase":"command","outcome":"completed"}`+"\n" || peer.opens.Load() != 1 || peer.requestBytes.Load() != 0 {
			t.Fatalf("document read: %v, output=%q, diagnostic=%q, opens=%d, request=%d",
				err, &output, &diagnostic, peer.opens.Load(), peer.requestBytes.Load())
		}
	}
}

func TestDocumentReadNeverPresentsPartialOrFailedConnection(t *testing.T) {
	binary := buildArdentsNext(t)
	for _, scenario := range []struct {
		response []byte
		class    endpointstream.OutcomeClass
	}{
		{[]byte("secret"), endpointstream.LocalFailure},
		{[]byte{0xff}, endpointstream.CleanClose},
		{append(bytes.Repeat([]byte("x"), 48<<10), 0xff), endpointstream.CleanClose},
	} {
		peer := &documentReadPeer{response: scenario.response, class: scenario.class}
		socket := documentReadSocket(t, peer)
		command := exec.CommandContext(t.Context(), binary, "read", socket)
		command.Stdin = strings.NewReader("fixture-link\n")
		var output, diagnostic bytes.Buffer
		command.Stdout, command.Stderr = &output, &diagnostic
		if err := command.Run(); err == nil || output.Len() != 0 || peer.opens.Load() != 1 {
			t.Fatalf("failed response: error=%v, output=%q, opens=%d", err, &output, peer.opens.Load())
		}
		if bytes.Contains(diagnostic.Bytes(), []byte("secret")) {
			t.Fatal("diagnostic exposed response")
		}
	}
}

func TestDocumentDestinationIsBoundedAndNeverRewritten(t *testing.T) {
	binary := buildArdentsNext(t)
	for _, scenario := range []struct {
		name, input, destination string
	}{
		{"newline", "fixture-link\n", "fixture-link"},
		{"crlf", "fixture-link\r\n", "fixture-link"},
		{"eof", "fixture-link", "fixture-link"},
		{"maximum", strings.Repeat("x", 512) + "\r\n", strings.Repeat("x", 512)},
		{"preserve-spaces", " first link \n", " first link "},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			peer := &documentReadPeer{destination: scenario.destination, response: []byte("ok"), class: endpointstream.CleanClose}
			command := exec.CommandContext(t.Context(), binary, "read", documentReadSocket(t, peer))
			command.Stdin = strings.NewReader(scenario.input)
			var output, diagnostic bytes.Buffer
			command.Stdout, command.Stderr = &output, &diagnostic
			if err := command.Run(); err != nil || output.String() != "ok" || diagnostic.String() != `{"operation":"application.read","phase":"command","outcome":"completed"}`+"\n" || peer.opens.Load() != 1 {
				t.Fatalf("input %q: error=%v, output=%q, diagnostic=%q, opens=%d", scenario.name, err, &output, &diagnostic, peer.opens.Load())
			}
		})
	}
	for _, input := range []string{"", "\n", "\r\n", "\xff\n", "first\nsecond\n", strings.Repeat("x", 513), strings.Repeat("x", 100000)} {
		peer := &documentReadPeer{response: []byte("secret"), class: endpointstream.CleanClose}
		command := exec.CommandContext(t.Context(), binary, "read", documentReadSocket(t, peer))
		command.Stdin = strings.NewReader(input)
		var output, diagnostic bytes.Buffer
		command.Stdout, command.Stderr = &output, &diagnostic
		err := command.Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 || output.Len() != 0 ||
			diagnostic.String() != "document destination or local input is invalid\n"+`{"operation":"application.read","phase":"command","outcome":"usage-or-output-failure"}`+"\n" || peer.opens.Load() != 0 {
			t.Fatalf("invalid input length %d: error=%v, output=%q, diagnostic=%q, opens=%d", len(input), err, &output, &diagnostic, peer.opens.Load())
		}
	}
}
