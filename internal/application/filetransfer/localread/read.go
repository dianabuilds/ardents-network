package localread

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	endpointclient "github.com/dianabuilds/ardents-network/internal/application/endpointstream/client"
	"github.com/dianabuilds/ardents-network/internal/application/endpointstream/targetlink"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
)

// ErrOpenPresentationStage identifies failure to open private document storage.
var ErrOpenPresentationStage = errors.New("private document presentation storage unavailable")

var errReadTargetLink = errors.New("could not read Target Link input")

// Run owns the input and output until the single document read and any
// cancellation-driven closure have joined.
func Run(ctx context.Context, socket string, input io.ReadCloser, output io.WriteCloser) (outcome error) {
	return run(ctx, socket, input, output, false)
}

// RunInteractive accepts a terminal line as soon as Enter is pressed.
func RunInteractive(ctx context.Context, socket string, input io.ReadCloser, output io.WriteCloser) error {
	return run(ctx, socket, input, output, true)
}

func run(ctx context.Context, socket string, input io.ReadCloser, output io.WriteCloser, interactive bool) (outcome error) {
	if ctx == nil || !filepath.IsAbs(socket) || input == nil || output == nil {
		return endpointstream.ErrInvalidLocalInput
	}
	var closeErr error
	closed := make(chan struct{})
	closeIO := func() error { return errors.Join(input.Close(), output.Close()) }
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
	if err := ctx.Err(); err != nil {
		return err
	}
	readLink := targetlink.Read
	if interactive {
		readLink = targetlink.ReadLine
	}
	link, err := readLink(input)
	if err != nil {
		if err == endpointstream.ErrInvalidLocalInput {
			return err
		}
		return errors.Join(errReadTargetLink, err)
	}
	setupDeadline := time.Now().Add(endpointstream.ReaderTimeout)
	stage, err := openPresentationStage()
	if err != nil {
		return err
	}
	defer func() { outcome = errors.Join(outcome, stage.Close()) }()
	stream, err := endpointclient.DialWithSetupDeadline(ctx, socket, endpointstream.Request{Destination: endpointstream.TargetLink, Value: link}, setupDeadline)
	if err != nil {
		return err
	}
	if err := filetransfer.ReceiveFile(ctx, stream, stage); err != nil {
		return err
	}
	return presentStaged(ctx, output, stage)
}
