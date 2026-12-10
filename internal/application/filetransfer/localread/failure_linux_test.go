//go:build linux

package localread_test

import (
	"context"
	"errors"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer/localread"
)

func TestDocumentReadLocalContextDiagnosticPrecedesDeliveredOutcome(t *testing.T) {
	for _, outcome := range []error{
		endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.CapacityUnavailable, Reason: privateOutcomeReason}),
		filetransfer.TerminalFailure{Class: endpointstream.CapacityUnavailable},
	} {
		for _, test := range []struct {
			contextErr error
			want       string
		}{
			{context.Canceled, "read cancelled"},
			{context.DeadlineExceeded, "read timed out"},
		} {
			if got := localread.Failure(errors.Join(outcome, test.contextErr)); got != test.want {
				t.Errorf("local context diagnostic with %T = %q, want %q", outcome, got, test.want)
			}
		}
	}
}
