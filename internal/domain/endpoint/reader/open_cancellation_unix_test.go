//go:build linux || darwin

package reader

import (
	"context"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
)

func TestReaderRechecksCallerAfterAdmittedObservation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	authority := funding.ObserveContext(func(caller context.Context) (network.RuntimeView, error) {
		if caller != ctx {
			t.Fatal("State observation lost the original Open caller")
		}
		// An admitted State read can complete successfully after cancellation.
		cancel()
		return network.RuntimeView{}, nil
	}, nil, nil)
	reader := New(Config{Local: &executionruntime.Owner{}, Holder: &stock.Owner{}, Authority: authority, Check: t.Context().Err})
	stream, err := reader.Open(ctx, endpointstream.Request{Destination: endpointstream.TargetLink})
	if stream != nil || err != context.Canceled {
		t.Fatalf("cancellation before worker admission returned stream %v, error %v", stream, err)
	}
}
