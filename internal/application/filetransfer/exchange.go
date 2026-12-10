package filetransfer

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

const MaximumBytes = 4 << 20

// These errors identify the failed side of a provisional document transfer.
var (
	ErrReadResponse  = errors.New("read document response")
	ErrWriteResponse = errors.New("write provisional document")
)

// TerminalFailure retains the class of an unsuccessful stream outcome.
type TerminalFailure struct{ Class endpointstream.OutcomeClass }

func (TerminalFailure) Error() string { return "document Connection did not complete" }

// ReceiveFile writes to a provisional sink. It succeeds after authenticated
// terminal completion and joined cleanup, without buffering the whole file.
func ReceiveFile(ctx context.Context, stream endpointstream.Stream, output io.Writer) (resultErr error) {
	if ctx == nil || stream == nil || output == nil {
		return errors.New("document read is unavailable")
	}
	callbackDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(callbackDone)
		_ = stream.Close()
	})
	defer func() {
		stopped := stop()
		resultErr = errors.Join(resultErr, stream.Close(), ctx.Err())
		if !stopped {
			<-callbackDone
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := stream.CloseInput(); err != nil {
		return err
	}
	var scratch [16 << 10]byte
	defer clear(scratch[:])
	for {
		read, readErr := stream.Read(scratch[:])
		if read > 0 {
			written, writeErr := output.Write(scratch[:read])
			if writeErr == nil && written != read {
				writeErr = io.ErrShortWrite
			}
			if writeErr != nil {
				return fmt.Errorf("%w: %w", ErrWriteResponse, writeErr)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fmt.Errorf("%w: %w", ErrReadResponse, readErr)
		}
	}
	select {
	case outcome, ok := <-stream.Done():
		if !ok || outcome.Class == "" {
			return errors.New("document Connection did not complete")
		}
		if outcome.Class != endpointstream.CleanClose {
			return TerminalFailure{Class: outcome.Class}
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}
