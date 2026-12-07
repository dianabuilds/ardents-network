//go:build linux || darwin

package reader

import (
	"context"
	"errors"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/publication"
)

func TestReaderChecksTargetLinkBeforeObservingState(t *testing.T) {
	networkID := [32]byte{1}
	target := [32]byte{3}
	localLink, err := publication.TargetLink(networkID, target)
	if err != nil {
		t.Fatal(err)
	}
	foreignLink, err := publication.TargetLink([32]byte{2}, target)
	if err != nil {
		t.Fatal(err)
	}
	unavailable := endpointstream.Refuse(endpointstream.Outcome{
		Class: endpointstream.ServiceUnavailable, Reason: "Endpoint could not open the selected Target Link",
	})
	stateFailure := errors.New("controlled State observation failure")
	for _, test := range []struct {
		name, link   string
		wantObserved int
		wantError    error
	}{
		{"malformed", "ardents-target:v3:typo", 0, unavailable},
		{"foreign network", foreignLink, 0, unavailable},
		{"configured network", localLink, 1, stateFailure},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			observed := 0
			authority := funding.ObserveContext(func(caller context.Context) (network.RuntimeView, error) {
				if caller != ctx {
					t.Fatal("State observation lost the original Open caller")
				}
				observed++
				return network.RuntimeView{}, stateFailure
			}, nil, nil)
			reader := New(Config{Local: &executionruntime.Owner{}, Holder: &stock.Owner{}, NetworkID: networkID,
				Authority: authority, Check: ctx.Err})
			stream, err := reader.Open(ctx, endpointstream.Request{Destination: endpointstream.TargetLink, Value: test.link})
			if stream != nil || err != test.wantError || observed != test.wantObserved {
				t.Fatalf("Open: stream present=%t, error=%v, State observations=%d; want no stream, %v, %d",
					stream != nil, err, observed, test.wantError, test.wantObserved)
			}
		})
	}
}

func TestReaderRechecksCallerAfterAdmittedObservation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	networkID := [32]byte{1}
	link, err := publication.TargetLink(networkID, [32]byte{2})
	if err != nil {
		t.Fatal(err)
	}
	observed := 0
	authority := funding.ObserveContext(func(caller context.Context) (network.RuntimeView, error) {
		if caller != ctx {
			t.Fatal("State observation lost the original Open caller")
		}
		observed++
		// An admitted State read can complete successfully after cancellation.
		cancel()
		return network.RuntimeView{}, nil
	}, nil, nil)
	reader := New(Config{Local: &executionruntime.Owner{}, Holder: &stock.Owner{}, NetworkID: networkID,
		Authority: authority, Check: t.Context().Err})
	stream, err := reader.Open(ctx, endpointstream.Request{Destination: endpointstream.TargetLink, Value: link})
	if stream != nil || err != context.Canceled || observed != 1 {
		t.Fatalf("cancellation before worker admission: stream present=%t, error=%v, State observations=%d", stream != nil, err, observed)
	}
}
