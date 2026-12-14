package runtime

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	nodeplan "github.com/dianabuilds/ardents-network/internal/domain/node/plan"
)

func TestNodeStartupWithdrawal(t *testing.T) {
	for _, role := range []string{"receive", "issue"} {
		t.Run(role, func(t *testing.T) {
			key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)).Public().(ed25519.PublicKey)
			held, release, admitted := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var hold, watch atomic.Bool
			owner, err := state.Open(state.Config{Root: t.TempDir(), NetworkID: [32]byte{1}, Threshold: 1,
				Authorities: map[[32]byte]ed25519.PublicKey{sha256.Sum256(key): key}, ClosedProfileAuthority: key,
				Clock: time.Now, ObserveClock: func() time.Time {
					if hold.Swap(false) {
						close(held)
						<-release
					}
					return time.Now()
				}, PermitWork: func() error {
					if watch.Swap(false) {
						close(admitted)
					}
					return nil
				}})
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			// Offline intake samples time under the writer lock before parsing.
			hold.Store(true)
			writer := make(chan error, 1)
			go func() { _, err := owner.AcceptEpoch(t.Context(), nil, nil, nil); writer <- err }()
			<-held
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			watch.Store(true)
			done := make(chan error, 1)
			go func() {
				if role == "receive" {
					_, err := StartReceivingRole(ctx, owner, nodeplan.ForwardingPlan{}, true)
					done <- err
				} else {
					_, err := StartIssuingRole(ctx, owner, nodeplan.IssuerPlan{}, true, issuer.Plan{})
					done <- err
				}
			}()
			<-admitted
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Error(err)
				}
			case <-time.After(time.Second):
				t.Error("startup still waiting for State writer")
				close(release)
				<-done
				<-writer
				return
			}
			close(release)
			if err := <-writer; err == nil {
				t.Error("empty Epoch accepted")
			}
		})
	}
}
