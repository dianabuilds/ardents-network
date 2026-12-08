//go:build linux

package localread_test

import (
	"context"
	"errors"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/document"
	"github.com/dianabuilds/ardents-network/internal/application/document/localread"
	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
)

func TestDocumentReadLocalContextDiagnosticPrecedesDeliveredOutcome(t *testing.T) {
	for _, outcome := range []error{
		endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.CapacityUnavailable, Reason: privateOutcomeReason}),
		document.TerminalFailure{Class: endpointstream.CapacityUnavailable},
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
