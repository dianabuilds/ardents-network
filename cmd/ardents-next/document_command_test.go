package main

import (
	"context"
	"testing"
)

func TestDocumentCommandReportsTheTimedOutOperation(t *testing.T) {
	for _, test := range []struct {
		operation string
		cause     error
		want      string
	}{
		{"link", context.DeadlineExceeded, "link timed out"},
		{"link", context.Canceled, "link cancelled"},
		{"read", context.DeadlineExceeded, "read timed out"},
	} {
		if got := documentCommandFailure(test.operation, test.cause); got != test.want {
			t.Errorf("%s with %v: got %q, want %q", test.operation, test.cause, got, test.want)
		}
	}
}
