package funding

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// Real Stock preparation supplies only exclusion, never successful permission,
// issuance or transport. The installed pair exercises the actual presentations.
func TestRouteTokenConcurrentPreparationWaitsAndRetainsCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		flow := &Flow{holder: &stock.Owner{}}
		turn, err := flow.beginPresentation(t.Context())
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
			nextTurn, err := flow.beginPresentation(canceled)
			if err == nil {
				nextTurn.release()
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
			nextTurn, err := flow.beginPresentation(t.Context())
			if err == nil {
				defer nextTurn.release()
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
		turn.release()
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

func TestReaderWorkUntil(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now().UTC()
		long := now.Add(time.Hour)
		early := now.Add(time.Minute + time.Millisecond).In(time.FixedZone("caller", 3600))
		for _, tc := range []struct {
			name                      string
			requested, leg, operation time.Time
		}{
			{"plan", early, long, long},
			{"leg", long, early, long},
			{"operation", long, long, early},
		} {
			ctx, cancel := context.WithDeadline(t.Context(), tc.operation)
			end, err := readerWorkUntil(ctx, tc.requested, tc.leg)
			cancel()
			if err != nil || end != now.Add(time.Minute) {
				t.Errorf("%s: got %v, %v", tc.name, end, err)
			}
		}
		for _, remaining := range []time.Duration{5*time.Second + time.Nanosecond, 6 * time.Second} {
			end, err := readerWorkUntil(t.Context(), long, now.Add(remaining))
			if remaining < 6*time.Second {
				if err == nil {
					t.Fatal("rounding left no time before the recovery cutoff")
				}
			} else if err != nil || end != now.Add(remaining) {
				t.Fatal("first admissible whole second refused", end, err)
			}
		}
	})
}

// A paid grant spends one Authorization Control, or two when the first
// response was lost. The following issuance must leave another such pair.
func TestPaidControlRefill(t *testing.T) {
	auth := [32]byte{1}
	issuer := [32]byte{2}
	for _, tc := range []struct {
		name     string
		need     [3]uint32
		held     int
		want     [3]uint32
		requests [][32]byte
	}{
		{"route", [3]uint32{5, 3, 0}, 2, [3]uint32{7, 3, 0}, [][32]byte{auth, auth}},
		{"forward", [3]uint32{2, 1, 0}, 3, [3]uint32{3, 1, 0}, [][32]byte{auth}},
		{"after replay", [3]uint32{2, 1, 0}, 2, [3]uint32{4, 1, 0}, [][32]byte{auth, auth}},
		{"only authorization", [3]uint32{0, 1, 0}, 2, [3]uint32{3, 1, 0}, [][32]byte{auth, auth, issuer}},
		{"registration", [3]uint32{0, 0, 1}, 3, [3]uint32{2, 0, 1}, [][32]byte{auth, issuer}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var absent []token.ClosedTokenContext
			if tc.held == 2 {
				absent = []token.ClosedTokenContext{{ReceiverNodeID: auth}}
			}
			plan := planRenewal(tc.need, auth, issuer, absent, nil)
			if len(plan.bootstrap) != 0 {
				t.Fatal("unexpected Bootstrap")
			}
			need, replacements := plan.maxima, plan.replacements
			if need != tc.want || !slices.Equal(replacements, tc.requests) {
				t.Fatalf("grant %v, replacements %v", need, replacements)
			}
			for _, used := range []int{1, 2} {
				left := tc.held - used
				for _, id := range replacements {
					if id == auth {
						left++
					}
				}
				if left < 2 || left > 3 {
					t.Fatalf("after %d presentations, retained %d", used, left)
				}
			}
		})
	}
}

func TestIssuerPreparationCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	authority := ObserveContext(func(caller context.Context) (network.RuntimeView, error) {
		cancel()
		return network.RuntimeView{}, caller.Err()
	}, nil, nil)
	prepare := IssuerPreparation(ctx, authority, nil, selection.Leg{}, 1, nil, nil, nil)
	if _, err := prepare(prefix.IssuerBinding{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost caller during issuer observation: %v", err)
	}
}

func TestControlDeficitAndColdRenewal(t *testing.T) {
	auth, issuer, store := [32]byte{1}, [32]byte{2}, [32]byte{3}
	if len(controlBatch(nil, issuer)) != 0 {
		t.Fatal("empty demand spent Control")
	}
	missing := []token.ClosedTokenContext{{ReceiverNodeID: store}, {ReceiverNodeID: issuer}, {ReceiverNodeID: store}}
	batch := controlBatch(missing, issuer)
	if !slices.Equal(batch, [][32]byte{store, issuer, store, issuer}) {
		t.Fatal("changed deficit or issuer cost", batch)
	}
	for _, absent := range [][]token.ClosedTokenContext{
		{{ReceiverNodeID: issuer}},
		{{ReceiverNodeID: auth}, {ReceiverNodeID: auth}},
		{{ReceiverNodeID: auth}, {ReceiverNodeID: issuer}},
	} {
		grant := planRenewal([3]uint32{uint32(len(batch)), 3}, auth, issuer, absent, missing)
		if grant.maxima != [3]uint32{7, 3} || len(grant.replacements) != 0 || !slices.Equal(grant.bootstrap, [][32]byte{auth, auth, issuer, issuer}) {
			t.Fatal("wrong cold allocation", grant)
		}
	}
}

func TestOpeningControlRecipients(t *testing.T) {
	issuer, auth, store := [32]byte{1}, [32]byte{2}, [32]byte{3}
	publisher := sourceOpening{controls: PublisherIssuerControls, resolution: true}
	if got := publisher.controlReceivers(issuer, auth, store, true); !slices.Equal(got, [][32]byte{issuer, issuer, issuer, issuer, auth, auth, store}) {
		t.Fatal(got)
	}
	reader := sourceOpening{controls: 1, resolution: true, reader: true}
	if got := reader.controlReceivers(issuer, auth, store, true); !slices.Equal(got, [][32]byte{issuer, auth, auth, store}) {
		t.Fatal(got)
	}
	if got := reader.controlReceivers(issuer, auth, store, false); !slices.Equal(got, [][32]byte{issuer, store}) {
		t.Fatal(got)
	}
}

func TestRenewalChargesOnlyOutstandingControl(t *testing.T) {
	auth, issuer, store := [32]byte{1}, [32]byte{2}, [32]byte{3}
	absent := []token.ClosedTokenContext{{ReceiverNodeID: issuer}}
	for _, tc := range []struct {
		recipients [][32]byte
		cost       uint32
	}{
		{[][32]byte{issuer, issuer}, 4},
		{[][32]byte{issuer, issuer, issuer}, 6},
		{[][32]byte{store, issuer, store, issuer}, 7},
		{[][32]byte{store}, 6},
	} {
		var deficit []token.ClosedTokenContext
		for _, id := range tc.recipients {
			deficit = append(deficit, token.ClosedTokenContext{ReceiverNodeID: id})
		}
		grant := planRenewal([3]uint32{uint32(len(controlBatch(deficit, issuer))), 1}, auth, issuer, absent, deficit)
		if grant.maxima != [3]uint32{tc.cost, 1} || len(grant.bootstrap) != 4 {
			t.Errorf("%d missing, charged %v, want %d Control", len(deficit), grant.maxima, tc.cost)
		}
	}
}
