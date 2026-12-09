//go:build linux

package receive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"syscall"
	"testing"
)

func TestJoinedRouteReceiveReport(t *testing.T) {
	independent := errors.New("independent cleanup")
	for _, tc := range []struct {
		name              string
		canceled, peer    bool
		terminal, cleanup error
		code              int
		outcome           string
	}{
		{"ordinary cancellation", true, false, nil, nil, 130, "canceled"},
		{"accepted peer on cancellation", true, true, syscall.EPIPE, nil, 130, "canceled"},
		{"independent physical failure", true, false, independent, nil, 1, "failed"},
		{"mixed peer and failure", true, false, errors.Join(syscall.EPIPE, independent), nil, 1, "failed"},
		{"cleanup after accepted peer", true, true, syscall.EPIPE, independent, 1, "failed"},
		{"peer without cancellation", false, true, syscall.EPIPE, nil, 1, "failed"},
		{"unchanged nil without cancellation", false, false, nil, nil, 130, "canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			if tc.canceled {
				cancel()
			} else {
				defer cancel()
			}
			var output bytes.Buffer
			if got := reportJoinedRouteReceive(ctx, &output, tc.terminal, tc.cleanup, tc.peer); got != tc.code {
				t.Fatalf("code = %d", got)
			}
			var event map[string]string
			decoder := json.NewDecoder(&output)
			if err := decoder.Decode(&event); err != nil || event["phase"] != "joined" || event["outcome"] != tc.outcome || event["operation"] != "route.receive" {
				t.Fatalf("report %v: %v", event, err)
			}
			if decoder.Decode(&event) == nil {
				t.Fatal("duplicate report")
			}
		})
	}
}
