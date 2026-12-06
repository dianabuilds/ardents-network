//go:build linux || darwin

package stock

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

func TestPreparationDiscardsOnlyJoinedBootstrapBatch(t *testing.T) {
	o, host, _ := issuedStockFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	preparation, err := o.Prepare(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer preparation.Close()
	intent := nextIntent(host)
	attempt, err := preparation.Begin(intent)
	if err != nil {
		t.Fatal(err)
	}
	raw, end, err := attempt.Request()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	if preparation.DiscardJoinedBootstrapBatch(intent.Selection) == nil {
		t.Fatal("retirement accepted while the exchange was active")
	}
	failure := errors.New("transport interrupted")
	if err := attempt.Complete(nil, failure); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	reserved := o.Status()
	if !reserved.Pending || reserved.Busy {
		t.Fatal("failed exchange did not retain its pending batch", reserved)
	}
	foreign := intent.Selection
	foreign.ID[0]++
	if err := preparation.DiscardJoinedBootstrapBatch(foreign); err != nil || o.Status() != reserved {
		t.Fatal("a different opening affected original Stock", err, o.Status())
	}
	intent.Deadline = end.Add(time.Minute)
	retry, err := preparation.Begin(intent)
	if err != nil {
		t.Fatal(err)
	}
	again, unchangedEnd, err := retry.Request()
	if err != nil || !bytes.Equal(raw, again) || !end.Equal(unchangedEnd) {
		t.Fatal("live original opening lost its exact request or deadline", err)
	}
	clear(again)
	if err := retry.Complete(nil, failure); !errors.Is(err, failure) || o.Status() != reserved {
		t.Fatal("retry changed the original reservation", err, o.Status())
	}
	cancel()
	if err := preparation.DiscardJoinedBootstrapBatch(intent.Selection); err != nil {
		t.Fatal("caller cancellation prevented joined cleanup", err)
	}
	reserved.Pending = false
	if status := o.Status(); status != reserved {
		t.Fatal("retirement failed to discard only pending material", status)
	}
}
