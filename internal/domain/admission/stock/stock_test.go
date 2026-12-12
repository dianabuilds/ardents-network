package stock

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
)

func TestBatchExhaustionLeavesIssuanceAllocationUntouched(t *testing.T) {
	perm := permission{
		accepted: admission.Permission{Maxima: [3]uint32{4, 4}},
		reserved: [3]uint32{3, 3},
	}
	for _, test := range []struct {
		class admission.Class
		cause error
	}{
		{admission.ControlClass, admission.ErrControlIssuanceExhausted},
		{admission.ForwardClass, admission.ErrForwardIssuanceExhausted},
	} {
		class := test.class
		challenge := token.ClosedTokenContext{Class: uint8(class)}
		batch, err := perm.reserveBatch(admission.AuthorityFacts{}, time.Time{},
			[]token.ClosedTokenContext{challenge, challenge}, ExchangeBinding{}, false, false)
		if batch != nil || !errors.Is(err, test.cause) {
			t.Fatalf("class %d returned an unexpected batch or refusal: %v", class, err)
		}
		if perm.HasPending() || perm.Remaining(uint8(class)) != 1 || perm.BootstrapAllowance() != 2 {
			t.Fatalf("refused class %d batch changed the signed allocation or bootstrap", class)
		}
	}
}
