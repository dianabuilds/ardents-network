//go:build linux || darwin

package stock

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

// Real Stock and journal: cancellation at the observation after durable
// presentation must not restore the token or disguise independent failure.
func TestPresentationCancellationAfterDurableMark(t *testing.T) {
	for _, independent := range []bool{false, true} {
		name := "cancellation"
		if independent {
			name = "independent authority failure"
		}
		t.Run(name, func(t *testing.T) {
			o, host, presentation := issuedStockFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			entered, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			failure := errors.New("independent authority failure")
			original := o.observe
			o.observe = func() (admission.AuthorityFacts, time.Time, error) {
				profile, at, err := original()
				if calls.Add(1) == 2 {
					close(entered)
					<-release
					if independent {
						return profile, at, failure
					}
				}
				return profile, at, err
			}
			done := make(chan error, 1)
			go func() {
				raw, err := o.Take(ctx, presentation, 2)
				if len(raw) != 0 {
					err = errors.Join(err, errors.New("canceled presentation returned token"))
				}
				clear(raw)
				done <- err
			}()
			<-entered
			cancel()
			close(release)
			err := <-done
			o.observe = original
			if independent {
				if !errors.Is(err, failure) || !errors.Is(err, context.Canceled) {
					t.Fatal("lost independent failure or original cancellation", err)
				}
			} else if err != context.Canceled {
				t.Fatal("cancellation became an authority failure", err)
			}
			o.mu.Lock()
			remaining := o.permission.StockCountForDuty(host.profile.Digest, presentation.RecipientNodeID, presentation.RecipientDutyGeneration, 2, host.profile.NotBefore)
			o.mu.Unlock()
			if remaining != 0 {
				t.Fatal("cancellation restored a durably presented token", remaining)
			}
		})
	}
}
