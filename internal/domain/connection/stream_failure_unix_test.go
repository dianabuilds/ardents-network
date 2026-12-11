//go:build linux || darwin

package connection

import (
	"errors"
	"testing"
)

func TestRecoveryAttachmentCauseExcludesReplacementRefusal(t *testing.T) {
	original := errors.New("original attachment refused")
	err := recoveryFailure(original, errRecoveryExhausted)
	if !errors.Is(err, original) || !errors.Is(err, errRecoveryExhausted) || RecoveryAttachmentCause(err) != original {
		t.Fatal(err)
	}
	attempt := errors.New("replacement attempt refused")
	err = recoveryFailure(original, errors.Join(errRecoveryExhausted, attempt))
	if !errors.Is(err, attempt) || RecoveryAttachmentCause(err) != original {
		t.Fatal(err)
	}
	if cause := RecoveryAttachmentCause(errors.Join(errRecoveryExhausted, attempt)); cause != nil {
		t.Fatal("replacement refusal became the original loss", cause)
	}
}
