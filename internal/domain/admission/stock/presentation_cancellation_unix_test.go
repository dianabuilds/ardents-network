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
			_, remaining := o.permission.available(presentation.RecipientNodeID, presentation.RecipientDutyGeneration, 2, host.profile.NotBefore)
			o.mu.Unlock()
			if remaining != 0 {
				t.Fatal("cancellation restored a durably presented token", remaining)
			}
		})
	}
}

func TestPresentationShortageOnlyBeforeConsumption(t *testing.T) {
	o, _, p := issuedStockFixture(t)
	take := func(ctx context.Context) (bool, error) {
		raw, missing, err := o.TakeAvailable(ctx, p, 2)
		if len(raw) != 0 || err == nil {
			t.Fatal("unexpected presentation", err)
		}
		return missing, err
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if missing, err := take(ctx); missing || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled before consumption", err)
	}
	p.KeepForward = true
	if missing, err := take(t.Context()); !missing {
		t.Fatal("last Forward not protected", err)
	}
	p.KeepForward = false
	original := o.observe
	calls := 0
	cause := TransferFailureAt("stock", errors.New("independent observation"))
	o.observe = func() (admission.AuthorityFacts, time.Time, error) {
		profile, at, err := original()
		calls++
		if calls == 2 {
			return profile, at, cause
		}
		return profile, at, err
	}
	if missing, err := take(t.Context()); missing || !errors.Is(err, cause) {
		t.Fatal("post-mark failure classified as missing", err)
	}
	o.observe = original
	if missing, err := take(t.Context()); !missing || TransferFailureStage(err) != "stock" {
		t.Fatal("empty stock after irreversible mark", err)
	}
}
