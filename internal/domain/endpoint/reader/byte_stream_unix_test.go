//go:build linux || darwin

package reader

import (
	"errors"
	"io"
	"os"
	"testing"
)

func TestByteStreamFailureReasonRequiresServiceOrigin(t *testing.T) {
	for _, test := range []struct {
		cause  error
		reason string
	}{
		{io.ErrUnexpectedEOF, "Service Connection was truncated"},
		{os.ErrDeadlineExceeded, "Service Connection transport deadline reached"},
	} {
		t.Run(test.reason, func(t *testing.T) {
			port := serviceByteStreamPort{ByteStreamPort: failedServiceRead{cause: test.cause}}
			_, err := port.Read(nil)
			if !errors.Is(err, test.cause) {
				t.Fatalf("Service read lost original cause: %v", err)
			}
			if got := byteStreamFailureReason(err); got != test.reason {
				t.Fatalf("Service failure reason = %q, want %q", got, test.reason)
			}
			if got := byteStreamFailureReason(test.cause); got != "byte-stream worker handoff or exchange failed" {
				t.Fatalf("Unmarked exchange failure reason = %q", got)
			}
		})
	}
	port := serviceByteStreamPort{ByteStreamPort: failedServiceRead{cause: io.EOF}}
	if _, err := port.Read(nil); err != io.EOF {
		t.Fatalf("orderly EOF changed: %v", err)
	}
}

type failedServiceRead struct {
	serviceByteStreamPort
	cause error
}

func (port failedServiceRead) Read([]byte) (int, error) { return 0, port.cause }
