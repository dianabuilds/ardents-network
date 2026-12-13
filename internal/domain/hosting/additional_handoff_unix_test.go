//go:build linux || darwin

package hosting

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting/counters"
)

func TestAdditionalHandoffAcrossSiblingReturn(t *testing.T) {
	for _, offset := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond} {
		t.Run(offset.String(), func(t *testing.T) {
			root, reading, now := hostingFixture(t)
			b := openHostingFixture(t, root, reading, now)
			ctx := t.Context()
			request := confirmationRequest(*now, 110)
			request.HoldUntil = request.WorkUntil.Add(time.Minute)
			original, err := b.Reserve(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			reserve := func(n uint64) (*Reservation, error) {
				return b.ReserveAdditionalJoint(ctx, original, AdditionalReservationRequest{Work: JointTraffic{Tx: n, Total: n}})
			}
			retained, err := reserve(30)
			if err != nil {
				t.Fatal(err)
			}
			returning, err := reserve(40)
			if err != nil {
				t.Fatal(err)
			}
			check := func(want uint64) {
				t.Helper()
				state, err := readCommittedHostingState(b.root)
				if err != nil || state.Reserved != want {
					t.Fatalf("journal reserved=%d, want %d: %v", state.Reserved, want, err)
				}
			}

			// Start a real sibling return only after the 50-byte debit is durable.
			// Its measurement holds both the original mutex and the journal lease.
			measuring := make(chan struct{})
			resume := make(chan struct{})
			returned := make(chan error, 1)
			started := false
			b.now = func() time.Time {
				sampled := *now
				if !started && len(b.gate) != 0 {
					started = true
					check(240)
					measure := b.measure
					b.measure = func([]string) (counters.Reading, error) {
						b.measure = measure
						close(measuring)
						<-resume
						*now = request.WorkUntil.Add(offset)
						return *reading, nil
					}
					go func() { returned <- returning.ReleaseJoined() }()
					<-measuring
					close(resume)
				}
				return sampled
			}
			added, err := reserve(50)
			if !started {
				t.Fatal("missing post-commit observation")
			}
			if e := <-returned; e != nil {
				t.Fatal(e)
			}
			if ctx.Err() != nil || original.sealed {
				t.Fatal("lost live original or context")
			}
			if offset < 0 {
				if err != nil || added == nil || added.request.WorkUntil != request.WorkUntil || added.request.HoldUntil != request.HoldUntil {
					t.Fatalf("early handoff: %v / %v", added, err)
				}
				check(200)
				if err := added.ReleaseJoined(); err != nil {
					t.Fatal(err)
				}
			} else if added != nil || !errors.Is(err, ErrCapacity) {
				t.Fatalf("handoff at WorkUntil%+dns: held=%t err=%v", offset.Nanoseconds(), added != nil, err)
			}
			check(150)
			if err := retained.ReleaseJoined(); err != nil {
				t.Fatal(err)
			}
			check(120)
			if err := original.ReleaseJoined(); err != nil {
				t.Fatal(err)
			}
			check(0)
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
			reopened := openHostingFixture(t, root, reading, now)
			view, err := reopened.Observe(ctx)
			if err != nil || view.ReservedBytes != 0 || view.UsedBytes != 100 {
				t.Fatalf("reopened: %+v / %v", view, err)
			}
		})
	}
}

func TestAdditionalHandoffRefusals(t *testing.T) {
	for _, reason := range []string{"backward", "sealed", "canceled", "uncertain commit", "uncertain return"} {
		t.Run(reason, func(t *testing.T) {
			root, reading, now := hostingFixture(t)
			b := openHostingFixture(t, root, reading, now)
			original, err := b.Reserve(t.Context(), confirmationRequest(*now, 110))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			fault := errors.New("directory sync failed")
			if reason == "uncertain commit" {
				b.syncFile = failPeriodSync(true, fault)
			}
			observations := 0
			b.now = func() time.Time {
				if len(b.gate) != 0 {
					observations++
					if observations == 2 {
						switch reason {
						case "backward":
							return now.Add(-time.Nanosecond)
						case "sealed":
							if err := original.ReleaseJoined(); !errors.Is(err, ErrReservationInUse) {
								t.Fatal(err)
							}
						case "canceled":
							cancel()
						case "uncertain return":
							b.syncFile = failPeriodSync(true, fault)
							return original.request.WorkUntil
						}
					}
				}
				return *now
			}
			held, err := b.ReserveAdditionalJoint(ctx, original, AdditionalReservationRequest{Work: JointTraffic{Tx: 50, Total: 50}})
			if held != nil || err == nil {
				t.Fatalf("handoff: %v / %v", held, err)
			}
			want := uint64(120)
			if reason == "uncertain commit" {
				want = 170
			}
			state, readErr := readCommittedHostingState(b.root)
			if readErr != nil || state.Reserved != want {
				t.Fatalf("reserved=%d, want %d: %v", state.Reserved, want, readErr)
			}
			if errors.Is(err, ErrCapacity) != (reason != "canceled" && reason != "uncertain commit") || errors.Is(err, context.Canceled) != (reason == "canceled") {
				t.Fatalf("wrong refusal: %v", err)
			}
			if reason == "uncertain commit" || reason == "uncertain return" {
				if !errors.Is(err, ErrUncertain) || !errors.Is(err, fault) {
					t.Fatalf("lost uncertainty: %v", err)
				}
				if e := original.ReleaseJoined(); !errors.Is(e, ErrReservationInUse) || !errors.Is(e, fault) {
					t.Fatalf("lost dependency: %v", e)
				}
			} else if e := original.ReleaseJoined(); e != nil {
				t.Fatal(e)
			}
		})
	}
}
