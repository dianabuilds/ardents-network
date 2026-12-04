//go:build linux || darwin

package stock

import (
	"context"
	"errors"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"testing"
	"time"
)

func TestPreparationMissingRetainsCancellationDuringObservation(t *testing.T) {
	for _, independent := range []bool{false, true} {
		name := "cancellation"
		if independent {
			name = "independent authority failure"
		}
		t.Run(name, func(t *testing.T) {
			o, host, presentation := issuedStockFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p, err := o.Prepare(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			challenge := token.ClosedTokenContext{NetworkID: host.profile.NetworkID, ProfileDigest: host.profile.Digest,
				IssuerNodeID: host.profile.IssuerNodeID, ReceiverNodeID: presentation.RecipientNodeID,
				ReceiverDutyGeneration: presentation.RecipientDutyGeneration, Class: 2, WindowStart: host.now.Truncate(time.Hour)}
			entered, release := make(chan struct{}), make(chan struct{})
			failure := errors.New("independent authority failure")
			o.observe = func() (admission.AuthorityFacts, time.Time, error) {
				close(entered)
				<-release
				if independent {
					return host.profile, host.now, failure
				}
				return host.profile, host.now, nil
			}
			done := make(chan error, 1)
			go func() { _, err := p.Missing([]token.ClosedTokenContext{challenge}); done <- err }()
			<-entered
			cancel()
			close(release)
			err = <-done
			if independent {
				if !errors.Is(err, failure) {
					t.Fatal("lost independent failure", err)
				}
			} else if err != context.Canceled {
				t.Fatal("cancellation became a stock failure", err)
			}
		})
	}
}
