package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

type observationWriter func([]byte) (int, error)

func (write observationWriter) Write(raw []byte) (int, error) { return write(raw) }

func TestObservationRetainsOriginalResultAndReportsInterruptedSuccess(t *testing.T) {
	operationErr := errors.New("operation failed")
	writerErr := errors.New("diagnostic unavailable")
	for _, tc := range []struct {
		name      string
		failWrite int
		interrupt bool
		operation error
		want      error
	}{
		{name: "success"},
		{name: "interrupted-newline", failWrite: 1, interrupt: true, want: context.Canceled},
		{name: "interrupted-observation", failWrite: 2, interrupt: true, want: context.Canceled},
		{name: "ordinary-writer-error", failWrite: 2},
		{name: "original-operation-error", failWrite: 2, interrupt: true, operation: operationErr, want: operationErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var recorded bytes.Buffer
			writes := 0
			out := observationWriter(func(raw []byte) (int, error) {
				writes++
				if writes != tc.failWrite {
					return recorded.Write(raw)
				}
				if tc.interrupt {
					cancel()
					return 0, ctx.Err()
				}
				return 0, writerErr
			})
			if got := observeResult(ctx, out, "custody.create-admission-authority", tc.operation); got != tc.want {
				t.Fatalf("observation result = %v, want %v", got, tc.want)
			}
			if tc.failWrite == 0 && !strings.HasPrefix(recorded.String(), "\n{\"operation\":\"custody.create-admission-authority\"") {
				t.Fatalf("command observation = %q", &recorded)
			}
		})
	}
}
