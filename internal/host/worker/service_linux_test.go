//go:build linux

package worker

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestAwaitTextEndpointServiceObservationRetriesTransientFailure(t *testing.T) {
	attempts := 0
	err := awaitServiceObservation(t.Context(), func(context.Context) error {
		attempts++
		if attempts < 3 {
			return errors.New("transient manager observation")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if attempts != 3 {
		t.Fatalf("got %d observations, want 3", attempts)
	}
}

func TestAwaitTextEndpointServiceObservationRemainsFailClosed(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer cancel()
	attempts := 0
	err := awaitServiceObservation(ctx, func(context.Context) error {
		attempts++
		return errors.New("permanent manager observation failure")
	})
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want bounded fail-closed result", err)
	}
	if attempts < 2 {
		t.Fatalf("got %d observations, want a retry", attempts)
	}
}

func TestWorkerManagerVersionReply(t *testing.T) {
	for _, test := range []struct {
		value value
		want  bool
	}{
		{value{Type: "v", Data: json.RawMessage(`[{"type":"s","data":"255.4-1ubuntu8.17"}]`)}, true},
		{value{Type: "v", Data: json.RawMessage(`[{"type":"s","data":"249.11-0ubuntu3.23"}]`)}, true},
		{value{Type: "v", Data: json.RawMessage(`[{"type":"s","data":"249.11"}]`)}, true},
		{value{Type: "v", Data: json.RawMessage(`[{"type":"s","data":"256.4"}]`)}, true},
		{value{Type: "v", Data: json.RawMessage(`[{"type":"s","data":"248.1"}]`)}, false},
		{value{Type: "v", Data: json.RawMessage(`[{"type":"s","data":"0255.4"}]`)}, false},
		{value{Type: "v", Data: json.RawMessage(`[{"type":"s","data":"249x.4"}]`)}, false},
		{value{Type: "v", Data: json.RawMessage(`[{"type":"u","data":255}]`)}, false},
		{value{Type: "v", Data: json.RawMessage(`null`)}, false},
	} {
		if (decodeManagerVersion(test.value) != 0) != test.want {
			t.Fatalf("manager version admission wrong for %s", test.value.Data)
		}
	}
}
