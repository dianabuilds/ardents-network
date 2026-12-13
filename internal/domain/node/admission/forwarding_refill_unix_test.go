//go:build linux || darwin

package admission

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
)

func TestForwardReservationOnlyRefusesDefiniteCapacity(t *testing.T) {
	if got := forwardReservationError(hosting.ErrCapacity); got != receiver.ErrSuccessorCapacity {
		t.Fatalf("definite capacity refusal = %v", got)
	}
	for _, failure := range []error{
		errors.Join(hosting.ErrCapacity, nil), // failed handoff, successful return
		errors.Join(hosting.ErrCapacity, io.ErrUnexpectedEOF),
		errors.Join(hosting.ErrUncertain, hosting.ErrCapacity),
		errors.Join(hosting.ErrCapacity, context.Canceled),
		context.DeadlineExceeded,
		hosting.ErrUnavailable,
	} {
		if got := forwardReservationError(failure); got != failure {
			t.Errorf("reservation failure %v changed to %v", failure, got)
		}
	}
}
