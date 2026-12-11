//go:build linux || darwin

package reader

import (
	"context"
	"errors"
	"io"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/connection"
)

type localByteStreamPort struct {
	input  *io.PipeReader
	output *io.PipeWriter
}

func (port localByteStreamPort) Read(body []byte) (int, error)  { return port.input.Read(body) }
func (port localByteStreamPort) Write(body []byte) (int, error) { return port.output.Write(body) }
func (port localByteStreamPort) CloseInput() error              { return port.output.Close() }
func (port localByteStreamPort) Close() error {
	return errors.Join(port.input.Close(), port.output.Close())
}

// serviceByteStreamPort marks failed I/O on the Service side of the bridge.
// The local worker transport can return the same underlying errors.
type serviceByteStreamPort struct{ filetransfer.ByteStreamPort }

func (port serviceByteStreamPort) Read(body []byte) (int, error) {
	n, err := port.ByteStreamPort.Read(body)
	if err == io.EOF {
		return n, err
	}
	return n, markServiceByteStreamFailure(err)
}

func (port serviceByteStreamPort) Write(body []byte) (int, error) {
	n, err := port.ByteStreamPort.Write(body)
	return n, markServiceByteStreamFailure(err)
}

func (port serviceByteStreamPort) CloseInput() error {
	return markServiceByteStreamFailure(port.ByteStreamPort.CloseInput())
}

type serviceByteStreamFailure struct{ cause error }

func (failure serviceByteStreamFailure) Error() string { return "Service Connection I/O failed" }
func (failure serviceByteStreamFailure) Unwrap() error { return failure.cause }

func markServiceByteStreamFailure(err error) error {
	if err == nil {
		return nil
	}
	return serviceByteStreamFailure{cause: err}
}

// The Reader can identify its own holder's typed refusal. Use the original
// Attachment cause because a later attempt can fail for a different reason.
func admissionFailureReason(err error) string {
	cause := connection.RecoveryAttachmentCause(err)
	switch {
	case errors.Is(cause, admission.ErrControlIssuanceExhausted):
		return "Service Connection recovery bound reached after its Admission Control budget was exhausted"
	case errors.Is(cause, admission.ErrForwardIssuanceExhausted):
		return "Service Connection recovery bound reached after its Admission Forward budget was exhausted"
	}
	return ""
}

func byteStreamFailureReason(err error) string {
	if failure, ok := errors.AsType[serviceByteStreamFailure](filetransfer.ByteStreamCause(err)); ok {
		if reason := admissionFailureReason(failure.cause); reason != "" {
			return reason
		}
		if reason := connection.StreamFailureReason(failure.cause); reason != "" {
			return reason
		}
	}
	return filetransfer.ByteStreamFailure(err)
}

// Late failures have a stable client-safe priority; the complete result retains
// every cause separately. A full retirement error alone is not a physical receipt.
func lateByteStreamFailureReason(physical, canceled, admission, retirement error) string {
	switch {
	case physical != nil:
		return "byte-stream joined cleanup failed"
	case canceled != nil:
		return "byte-stream Reader context cancelled"
	case admission != nil:
		return "byte-stream final admission check failed"
	case retirement != nil:
		return "byte-stream retirement failed"
	default:
		return ""
	}
}

func newByteStreamResult(original context.Context, check func() error, pending *preparedRead) *resultStream {
	ctx, cancel := context.WithCancel(original)
	request, input := io.Pipe()
	output, response := io.Pipe()
	stream := &resultStream{input: input, output: output, cancel: cancel, joined: make(chan struct{}), done: make(chan endpointstream.Outcome, 1)}
	go func() {
		defer close(stream.joined)
		defer cancel()
		local := localByteStreamPort{input: request, output: response}
		op := pending.read.operation
		reason := "byte stream lost local admission"
		err := errors.Join(ctx.Err(), check())
		if err == nil {
			service := serviceByteStreamPort{ByteStreamPort: pending.service}
			err = op.ExchangeByteStream(ctx, pending.read.contract, local, service)
			if err != nil {
				reason = byteStreamFailureReason(err)
			}
		}
		if err == nil {
			reason = "Service Connection did not authenticate terminal completion"
			select {
			case outcome, open := <-pending.service.Done():
				if !open || outcome.Class != endpointstream.CleanClose {
					err = errors.New("authenticated byte stream did not complete")
					if open && outcome.Reason != "" {
						reason = outcome.Reason
					}
					if joinedReason := admissionFailureReason(pending.service.Close()); joinedReason != "" {
						reason = joinedReason
					}
				}
			case <-ctx.Done():
				err = ctx.Err()
			}
		}
		retirement := pending.close()
		canceled, admission := ctx.Err(), check()
		// The joined worker receipt carries only actual physical retirement;
		// the full request outcome above stays with the client. A missing
		// original join still fails.
		cleanup, complete := pending.read.worker.CleanupResult()
		if !complete {
			cleanup = errors.Join(cleanup, errors.New("original Reader worker cleanup did not join"))
		}
		if err == nil {
			reason = lateByteStreamFailureReason(cleanup, canceled, admission, retirement)
		}
		err = errors.Join(err, retirement, canceled, admission, cleanup)
		stream.err = err
		stream.cleanup = cleanup
		_ = request.CloseWithError(err)
		_ = response.CloseWithError(err)
		if err == nil {
			stream.done <- endpointstream.Outcome{Class: endpointstream.CleanClose}
		} else {
			stream.done <- endpointstream.Outcome{Class: endpointstream.IndeterminateFailure, Reason: reason}
		}
		close(stream.done)
	}()
	return stream
}
