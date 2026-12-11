//go:build linux || darwin

package connection

import "errors"

// RecoveryAttachmentCause returns the original Attachment loss in a failed
// recovery. Attempt and cleanup failures do not establish that original cause.
func RecoveryAttachmentCause(err error) error {
	if errors.Is(err, errRecoveryExhausted) {
		if lost, ok := errors.AsType[originalAttachmentFailure](err); ok {
			return lost.cause
		}
	}
	return nil
}
