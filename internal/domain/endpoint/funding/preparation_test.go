package funding

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// Real Stock preparation supplies only exclusion, never successful permission,
// issuance or transport. The installed pair exercises the actual presentations.
func TestRouteTokenConcurrentPreparationWaitsAndRetainsCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		flow := &Flow{holder: &stock.Owner{}}
		release, err := flow.beginPresentation(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		first, err := flow.holder.Prepare(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		canceled, cancel := context.WithCancel(t.Context())
		outcome := make(chan error, 1)
		go func() {
			unlock, err := flow.beginPresentation(canceled)
			if err == nil {
				unlock()
			}
			outcome <- err
		}()
		synctest.Wait()
		select {
		case err := <-outcome:
			t.Fatal("concurrent presentation did not wait for original preparation", err)
		default:
		}
		cancel()
		if err := <-outcome; !errors.Is(err, context.Canceled) {
			t.Fatal("queued presentation lost original cancellation", err)
		}
		go func() {
			unlock, err := flow.beginPresentation(t.Context())
			if err == nil {
				defer unlock()
				var next *stock.Preparation
				next, err = flow.holder.Prepare(t.Context())
				if err == nil {
					err = next.Close()
				}
			}
			outcome <- err
		}()
		synctest.Wait()
		select {
		case err := <-outcome:
			t.Fatal("canceled sibling released the active Stock preparation", err)
		default:
		}
		if err := first.Close(); err != nil {
			t.Fatal(err)
		}
		release()
		if err := <-outcome; err != nil {
			t.Fatal("next presentation failed after original preparation joined", err)
		}
	})
}

func TestOpeningPresentationChecksRetainedInteriorOnLaterEntryRefill(t *testing.T) {
	interiorRefused := errors.New("original Interior observation refused")
	presentationRefused := errors.New("original presentation refused")
	flow := &Flow{authority: Authority{
		current: func(context.Context) (network.RuntimeView, error) {
			return network.RuntimeView{}, interiorRefused
		},
		presentation: func(stock.Presentation) error {
			return presentationRefused
		},
	}}
	leg := selection.Leg{Entry: network.RetainedDuty{NodeID: [32]byte{1}},
		Interior: network.RetainedDuty{NodeID: [32]byte{2}}}
	present := flow.OpeningPresentation(leg)
	entry := ardp.Hello{Purpose: ardp.PurposeForwarding, RecipientNodeID: leg.Entry.NodeID}
	for _, phase := range []string{"initial", "refill"} {
		if raw, err := present(t.Context(), entry); raw != nil || !errors.Is(err, interiorRefused) {
			t.Fatalf("%s Entry did not preserve the retained Interior refusal: %v", phase, err)
		}
	}
	unrelated := entry
	unrelated.RecipientNodeID = [32]byte{3}
	if raw, err := present(t.Context(), unrelated); raw != nil || !errors.Is(err, presentationRefused) {
		t.Fatalf("unrelated presentation did not use its original gate: %v", err)
	}
}
