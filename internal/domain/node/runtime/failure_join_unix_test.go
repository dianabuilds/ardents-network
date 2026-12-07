//go:build linux || darwin

package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

func TestKnownFirstCauseDoesNotWaitForPhysicalJoin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	original := &forwarding{nodeLifetime: nodeLifetime{caller: ctx, ctx: ctx, cancel: cancel, retired: errors.New("original retired"), done: make(chan struct{}), failure: failureRecord{started: time.Now(), serving: true}}}
	handle := &Forwarding{original: original}
	cancel()
	handle.Stop()
	observed := make(chan *FailureDiagnostic, 1)
	go func() { observed <- handle.FirstFailure() }()
	select {
	case fact := <-observed:
		if fact == nil || fact.Kind != "logical" || fact.Cause != "canceled" || fact.Phase != "serving" {
			t.Error("already known caller cause unavailable", fact)
		}
		close(original.done)
	case <-time.After(50 * time.Millisecond):
		t.Error("known first cause waited for physical join")
		close(original.done)
		<-observed // Join this diagnostic reader even on the RED path.
	}
}

func startupFailureWithProducer(t *testing.T, blockCleanup bool) error {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := duty.Config{Root: filepath.Join(root, "participation"), Clock: time.Now, Create: true}
	end := time.Now().Add(time.Hour)
	facts := duty.NodeParticipation{
		Identity: [32]byte{1}, FamilyID: [32]byte{2}, Assignment: "rendezvous",
		EpochUntil: end, RecordUntil: end,
	}
	producer, err := duty.OpenNodeProducer(t.Context(), config, facts)
	if err != nil {
		t.Fatal(err)
	}
	if err := producer.Live(); err != nil {
		t.Fatal(err)
	}

	original := &forwarding{nodeLifetime: newNodeLifetime(t.Context(), role.Authority{}, "forwarding", config.Root, "", "")}
	original.hooks = original
	original.producer = producer
	first := errors.New("private/startup/marker")
	original.deny(first)

	// A real competing transaction holds the journal lease until the original
	// producer's removal attempt has joined with an acquisition timeout.
	var lease *duty.Store
	if blockCleanup {
		lease, err = duty.OpenOperation(t.Context(), config)
		if err != nil {
			t.Fatal(err)
		}
	}
	joined := original.joinedStartupFailure(first)
	if lease != nil {
		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if !errors.Is(joined, first) || errors.Is(joined, context.DeadlineExceeded) != blockCleanup {
		t.Fatalf("wrong retained cleanup result: %v", errors.Unwrap(joined))
	}
	config.Create = false
	next, err := duty.OpenRetainedNodeProducer(t.Context(), config, facts)
	if blockCleanup {
		if next != nil || !errors.Is(err, duty.ErrLocalRoleConflict) {
			t.Fatalf("original live producer did not fence the next invocation: %v", err)
		}
	} else {
		if err != nil {
			t.Fatalf("clean startup refusal fenced the next invocation: %v", err)
		}
		if err := next.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	return joined
}

func TestStartupFailureRetainsJoinedProducerCleanup(t *testing.T) {
	for _, test := range []struct {
		name         string
		blockCleanup bool
		owner        string
	}{{"clean", false, ""}, {"participation", true, "participation"}} {
		t.Run(test.name, func(t *testing.T) {
			joined := startupFailureWithProducer(t, test.blockCleanup)
			first, owner := StartupFailure(joined)
			if first == nil || first.Kind != "logical" || first.Phase != "startup" || first.Cause != "owner-refusal" {
				t.Fatalf("first failure = %+v, want original startup refusal", first)
			}
			if owner != test.owner {
				t.Fatalf("cleanup owner = %q, want %q", owner, test.owner)
			}
		})
	}
}
