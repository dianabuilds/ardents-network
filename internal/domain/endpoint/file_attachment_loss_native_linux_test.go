//go:build linux && endpoint_pair_native && document_worker_installed

package endpoint_test

import (
	"errors"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	endpointfixture "github.com/dianabuilds/ardents-network/tests/e2e/endpoint"
)

// Losing the real Rendezvous after a paid refill puts the cut inside the
// installed read. Neither Endpoint nor its CLI receives a fault-control call.
func readThroughAttachmentLoss(t *testing.T, loss *installedFileAttachmentLoss, proof *installedRecoverySpends, read func() endpointfixture.PairMessage) endpointfixture.PairMessage {
	t.Helper()
	if loss.original == nil {
		t.Fatal("missing original file Rendezvous")
	}
	finished := make(chan struct{})
	joined := make(chan error, 1)
	go func() {
		select {
		case <-proof.firstJoinRefill:
		case <-finished:
			joined <- errors.New("file read returned before a paid JOIN refill")
			return
		case <-t.Context().Done():
			joined <- t.Context().Err()
			return
		}
		if proof.joinAccepted.Load() != 2 {
			joined <- errors.New("file lost its original two JOIN admissions before injection")
			return
		}
		at := time.Now()
		loss.originalClose = loss.original.Close()
		next, err := receiver.Listen(t.Context(), loss.config)
		if err == nil {
			t.Cleanup(func() {
				if err := next.Close(); err != nil {
					t.Error("replacement Rendezvous cleanup", err)
				}
			})
			t.Logf("reopened original Rendezvous duty after %s; retained original close result: %v", time.Since(at), loss.originalClose)
		}
		joined <- err
	}()
	defer func() {
		close(finished)
		if err := <-joined; err != nil {
			t.Error("installed file Attachment interruption", err)
		}
	}()
	return read()
}
