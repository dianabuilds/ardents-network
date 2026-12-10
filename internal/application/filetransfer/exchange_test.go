package filetransfer_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
)

type responseStream struct {
	input               io.Reader
	request             bytes.Buffer
	done                chan endpointstream.Outcome
	inputClosed, closed bool
	closeErr            error
	closeOnce           sync.Once
}

func (stream *responseStream) Read(body []byte) (int, error)  { return stream.input.Read(body) }
func (stream *responseStream) Write(body []byte) (int, error) { return stream.request.Write(body) }
func (stream *responseStream) CloseInput() error              { stream.inputClosed = true; return nil }
func (stream *responseStream) Close() error {
	stream.closeOnce.Do(func() { stream.closed = true })
	return stream.closeErr
}
func (stream *responseStream) Done() <-chan endpointstream.Outcome { return stream.done }

func TestReadRequiresExactResponseAndAuthenticatedCompletion(t *testing.T) {
	valid := []byte{0, 0xff, 0x80, 'x'}
	for _, test := range []struct {
		name     string
		response []byte
		outcome  string
		cleanup  error
		want     bool
	}{
		{"binary", valid, string(endpointstream.CleanClose), nil, true},
		{"empty", nil, string(endpointstream.CleanClose), nil, true},
		{"maximum", bytes.Repeat([]byte{0xff}, filetransfer.MaximumBytes), string(endpointstream.CleanClose), nil, true},
		{"above segment limit", bytes.Repeat([]byte{0xff}, filetransfer.MaximumBytes+1), string(endpointstream.CleanClose), nil, true},
		{"missing terminal", valid, "", nil, false},
		{"failed terminal", valid, "interrupted", nil, false},
		{"cleanup failure", valid, string(endpointstream.CleanClose), io.ErrClosedPipe, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			stream := &responseStream{input: bytes.NewReader(test.response), done: make(chan endpointstream.Outcome, 1), closeErr: test.cleanup}
			if test.outcome != "" {
				stream.done <- endpointstream.Outcome{Class: endpointstream.OutcomeClass(test.outcome)}
			}
			close(stream.done)
			var body bytes.Buffer
			err := filetransfer.ReceiveFile(context.Background(), stream, &body)
			if (err == nil) != test.want {
				t.Fatalf("read = %d provisional bytes, %v", body.Len(), err)
			}
			if !stream.closed || !stream.inputClosed || stream.request.Len() != 0 {
				t.Fatal("one-request/cleanup contract was lost")
			}
			if test.want && !bytes.Equal(body.Bytes(), test.response) {
				t.Fatal("returned different content")
			}
		})
	}
}

func TestCancelledReadCreatesNoRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stream := &responseStream{input: bytes.NewReader(nil), done: make(chan endpointstream.Outcome)}
	err := filetransfer.ReceiveFile(ctx, stream, io.Discard)
	if !errors.Is(err, context.Canceled) || stream.request.Len() != 0 || !stream.closed {
		t.Fatalf("cancelled read = %v", err)
	}
}

func TestReceiveFileRetainsTerminalOutcomeClass(t *testing.T) {
	const privateReason = "private fixture detail"
	for _, class := range []endpointstream.OutcomeClass{
		endpointstream.LocalTimeout, endpointstream.CapacityUnavailable,
		endpointstream.IndeterminateFailure, "unrecognized fixture class", "",
	} {
		name := string(class)
		if class == "" {
			name = "missing terminal outcome"
		}
		t.Run(name, func(t *testing.T) {
			stream := &responseStream{input: strings.NewReader("abc"), done: make(chan endpointstream.Outcome, 1)}
			if class != "" {
				stream.done <- endpointstream.Outcome{Class: class, Reason: privateReason}
			}
			close(stream.done)
			err := filetransfer.ReceiveFile(t.Context(), stream, io.Discard)
			failure, typed := errors.AsType[filetransfer.TerminalFailure](err)
			if err == nil || typed != (class != "") || failure.Class != class {
				t.Fatalf("ReceiveFile outcome: error=%v, typed=%v, class=%q, want %q", err, typed, failure.Class, class)
			}
			if strings.Contains(err.Error(), privateReason) {
				t.Fatal("ReceiveFile error includes the peer's Reason")
			}
		})
	}
}
