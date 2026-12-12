package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

// exchangeStream joins both directions and requires an authenticated terminal
// outcome. It owns input, output and stream through interruption and cleanup.
func exchangeStream(ctx context.Context, stream endpointstream.Stream, input io.ReadCloser, output io.WriteCloser) error {
	transfer, cancel := context.WithCancel(ctx)
	defer cancel()
	closeInput := sync.OnceValue(input.Close)
	closeStream := sync.OnceValue(stream.Close)
	sent, received := make(chan error, 1), make(chan error, 1)
	return withStreamIO(transfer, func() error {
		return errors.Join(closeInput(), output.Close(), closeStream())
	}, func() error {
		source := &streamInput{Reader: input}
		go func(result chan<- error) {
			result <- sendStreamInput(stream, source)
		}(sent)
		go func(result chan<- error) {
			_, err := io.Copy(output, stream)
			result <- err
		}(received)

		terminal, canceled := stream.Done(), transfer.Done()
		var sendErr, receiveErr, terminalErr error
		inputInterrupted := false
		for sent != nil || received != nil || terminal != nil {
			select {
			case err := <-sent:
				sent = nil
				// A verified terminal can interrupt an otherwise idle stdin.
				interrupted := inputInterrupted && (errors.Is(err, os.ErrClosed) ||
					errors.Is(err, io.ErrClosedPipe) || errors.Is(err, net.ErrClosed))
				// Output admission can observe the terminal before this select
				// receives Done. Let stdout drain and use the original outcome.
				if interrupted || errors.Is(err, errOutputAfterTerminal) {
					// Receiving sent joins the reader. A refused write must
					// not hide a failure returned with its bytes.
					sendErr = source.failure
				} else if err != nil {
					sendErr = err
					cancel()
				}
			case receiveErr = <-received:
				received = nil
				if receiveErr != nil {
					cancel()
				}
			case outcome, open := <-terminal:
				terminal = nil
				switch {
				case !open:
					terminalErr = errors.New("authenticated stream did not complete")
				case outcome.Class != endpointstream.CleanClose:
					terminalErr = fmt.Errorf("authenticated stream did not complete (%s): %s", outcome.Class, outcome.Reason)
				}
				if sent != nil {
					inputInterrupted = true
					if err := closeInput(); err != nil {
						cancel()
					}
				}
			case <-canceled:
				canceled = nil
				terminal = nil
			}
			// After stdout drains, closing the terminal stream can also
			// interrupt a sender blocked in the transport instead of stdin.
			if terminal == nil && received == nil && sent != nil && canceled != nil {
				if err := closeStream(); err != nil {
					cancel()
				}
			}
		}
		return errors.Join(sendErr, receiveErr, terminalErr)
	})
}

func sendStreamInput(stream endpointstream.Stream, source *streamInput) error {
	_, err := io.Copy(stream, source)
	if err == nil {
		err = stream.CloseInput()
	}
	if _, broken := errors.AsType[socketWriteEPIPE](err); !broken {
		return err
	}
	// The peer closed its receive direction. Leave the response under the
	// caller's context and let the receiver determine the terminal outcome.
	return source.failure
}

type streamInput struct {
	io.Reader
	failure error
}

func (input *streamInput) Read(data []byte) (int, error) {
	n, err := input.Reader.Read(data)
	// io.Copy gives a failed Write precedence over an error returned with
	// the same bytes. Keep that source failure if the socket stops sending.
	if n > 0 && err != nil && err != io.EOF {
		input.failure = err
	}
	return n, err
}

// withStreamIO joins cancellation-driven closure before returning.
func withStreamIO(ctx context.Context, closeIO, exchange func() error) (outcome error) {
	var closeErr error
	closed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(closed)
		closeErr = closeIO()
	})
	defer func() {
		if stop() {
			closeErr = closeIO()
		} else {
			<-closed
		}
		outcome = errors.Join(outcome, closeErr, ctx.Err())
	}()
	return exchange()
}
