package localread

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
)

// Failure projects local document errors without exposing private details.
func Failure(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "read cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "read timed out"
	case errors.Is(err, errReadTargetLink):
		return "could not read Target Link from standard input"
	case errors.Is(err, endpointstream.ErrInvalidLocalInput):
		return "document destination or local input is invalid"
	}
	var class endpointstream.OutcomeClass
	if refusal, ok := errors.AsType[endpointstream.SetupRefusalError](err); ok {
		class = refusal.Outcome().Class
		switch class {
		case endpointstream.LocalCancellation:
			return "read cancelled"
		case endpointstream.LocalFailure:
			return "local connection failed"
		}
	} else if terminal, ok := errors.AsType[filetransfer.TerminalFailure](err); ok {
		class = terminal.Class
	}
	switch class {
	case endpointstream.LocalTimeout:
		return "read timed out"
	case endpointstream.IndeterminateFailure:
		return "connection outcome unknown"
	case endpointstream.CapacityUnavailable:
		return "document capacity unavailable"
	}
	// The client can synthesize a terminal LocalFailure when the peer omits its result.
	return "document operation unavailable"
}
