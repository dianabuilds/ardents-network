package state

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state/journal"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
)

// The domain adapter returns its original sequence sentinel for an empty
// reconciliation. Compare with that independent refusal without duplicating
// or interpreting the domain error text.
func sequenceRefusal(t *testing.T) error {
	t.Helper()
	_, _, err := (&State{}).selectEpochHistory(nil)
	if err == nil {
		t.Fatal("empty Epoch reconciliation unexpectedly succeeded")
	}
	return err
}

func newSequenceGapState(t *testing.T, expectedClose ...error) (*State, networkfixture.Epoch, networkfixture.Epoch) {
	t.Helper()
	baseTime := time.Now()
	now := baseTime.UTC().Truncate(time.Second)
	clock := func() time.Time { return now.Add(time.Since(baseTime)) }
	networkID := sha256.Sum256([]byte("review network"))
	signer := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x69}, ed25519.SeedSize))
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x47}, ed25519.SeedSize))
	public := signer.Public().(ed25519.PublicKey)
	record, err := networkfixture.BuildRecord(networkfixture.RecordSpec{
		NetworkID: networkID, NodeID: [32]byte{0x47}, Generation: 1,
		ValidFrom: now.Add(-time.Minute), ValidUntil: now.Add(time.Hour),
		Family: "fixture-node", Endpoint: "127.0.0.1:4101", Carrier: "ardents-carrier-tcp-tls-v2", Capability: 2, Capacity: 3, PrivateKey: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	build := func(number uint64, previous [32]byte) networkfixture.Epoch {
		t.Helper()
		result, err := networkfixture.BuildEpoch(networkfixture.EpochSpec{
			NetworkID: networkID, Number: number, Previous: previous,
			ValidFrom: now.Add(-time.Minute), ValidUntil: now.Add(30 * time.Minute),
			Inputs: [][]byte{record.Raw}, Accepted: []networkfixture.Record{record},
			AssignmentSeed: [32]byte{0x12}, Domains: []string{"initiator", "introduction", "rendezvous", "responder"},
			Profile: "ardents-route-v3", Version: 3, Authorities: []ed25519.PrivateKey{signer},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := build(1, [32]byte{})
	second := build(2, first.Digest)
	third := build(3, second.Digest)
	owner, err := Open(Config{Root: t.TempDir(), LocalRoleStateRoot: filepath.Join(t.TempDir(), "roles"), NetworkID: networkID,
		Threshold: 1, Authorities: map[[32]byte]ed25519.PublicKey{sha256.Sum256(public): public}, ClosedProfileAuthority: public,
		Clock: clock, ObserveClock: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := owner.Close(); err != nil && (len(expectedClose) == 0 || !errors.Is(err, expectedClose[0])) {
			t.Error(err)
		}
	})
	if _, err := owner.AcceptEpoch(t.Context(), first.Raw, first.Inputs, first.Materials[:1]); err != nil {
		t.Fatal(err)
	}
	owner.config.sourceInfo = source.Details{Configured: true, OrderSeed: [32]byte{2}, Identities: [2][32]byte{{1}, {2}},
		Exposures: [2][32]byte{{3}, {4}}, Families: [2]string{"fixture-one", "fixture-two"}, EndpointHandles: [2]string{"one", "two"},
	}
	return owner, first, third
}

func sequenceGapResponse(t *testing.T, value networkfixture.Epoch) source.Message {
	t.Helper()
	payload, err := source.EncodeBundle(source.Bundle{Epoch: value.Raw, Inputs: value.Inputs, Materials: value.Materials[:1]})
	if err != nil {
		t.Fatal(err)
	}
	return source.Message{Status: "ok", ObjectDigest: value.Digest, Payload: payload}
}

func reopenSequenceGapState(t *testing.T, config config) *State {
	t.Helper()
	storage, err := openTestDurableRoot(config.root)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := activateState(config, storage, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := owner.Close(); err != nil {
			t.Error(err)
		}
	})
	return owner
}

func TestRejectedSequenceWavePersistsObservationsAndBackoff(t *testing.T) {
	owner, first, third := newSequenceGapState(t)
	response := sequenceGapResponse(t, third)
	var calls atomic.Int32
	owner.config.fetchSourceOperation = func(context.Context, int, source.Message) (source.Message, error) { calls.Add(1); return response, nil }
	start := owner.config.clock().Unix()
	if _, err := owner.Refresh(t.Context()); !errors.Is(err, sequenceRefusal(t)) {
		t.Fatalf("Refresh result = %v", err)
	}
	end := owner.config.clock().Unix()
	_, raw, err := owner.storage.LoadControl()
	if err != nil {
		t.Fatal(err)
	}
	before, err := journal.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || before.CycleActive || before.Attempts != [4]byte{journal.AttemptCompleted, journal.AttemptCompleted, 0, 0} || before.Outcomes != [4]byte{journal.OutcomeValid, journal.OutcomeValid, 0, 0} || before.ObservedEpochs != [4]uint64{3, 3, 0, 0} || before.ObservedDigests != [4][32]byte{third.Digest, third.Digest, {}, {}} || before.ConsecutiveFailures != 1 || before.BackoffLevel != 0 || before.NextAutomatic < start+30 || before.NextAutomatic > end+30 {
		t.Fatalf("rejected wave did not retain its real observations and original backoff: calls=%d journal=%+v", calls.Load(), before)
	}
	if current, err := owner.Current(); err != nil || current.Epoch != 1 || current.Digest != first.Digest {
		t.Fatalf("sequence gap changed current Epoch: %+v, %v", current, err)
	}
	if _, err := owner.Refresh(t.Context()); !errors.Is(err, errRefreshUnavailable) || calls.Load() != 2 {
		t.Fatalf("premature retry: calls=%d err=%v", calls.Load(), err)
	}
	config := owner.config
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := reopenSequenceGapState(t, config)
	after := reopened.distribution
	if after.CycleActive || after.Attempts != before.Attempts || after.Outcomes != before.Outcomes || after.ObservedEpochs != before.ObservedEpochs || after.ObservedDigests != before.ObservedDigests || after.NextAutomatic != before.NextAutomatic || after.ConsecutiveFailures != before.ConsecutiveFailures {
		t.Fatalf("reopened wave changed: before=%+v after=%+v", before, after)
	}
	if _, err := reopened.Refresh(t.Context()); !errors.Is(err, errRefreshUnavailable) || calls.Load() != 2 {
		t.Fatalf("reopened premature retry: calls=%d err=%v", calls.Load(), err)
	}
}

func TestRejectedSequenceWaveAwaitsTrustedTime(t *testing.T) {
	owner, _, third := newSequenceGapState(t)
	started, results := prepareSequenceGapWave(t, owner, third)
	owner.config.observe = nil
	_, err := owner.completeSourceWave(started, owner.current, results)
	if !errors.Is(err, sequenceRefusal(t)) || !errors.Is(err, errClockUncertain) {
		t.Fatalf("selection and clock errors = %v", err)
	}
	if owner.distribution.CycleActive || owner.distribution.NextAutomatic != math.MaxInt64 || owner.distribution.Outcomes != [4]byte{journal.OutcomeValid, journal.OutcomeValid} {
		t.Fatalf("uncertain clock did not retain conservative terminal wave: %+v", owner.distribution)
	}
	snapshot := owner.snapshotWithDistribution(started)
	if !snapshot.NextAutomatic.IsZero() {
		t.Fatalf("unknown retry instant projected as %v", snapshot.NextAutomatic)
	}
	if _, err := json.Marshal(snapshot); err != nil {
		t.Fatalf("snapshot is not serializable: %v", err)
	}
}

func TestRejectedSequenceWaveBackoffStartsAfterLateJoin(t *testing.T) {
	owner, _, third := newSequenceGapState(t)
	started, results := prepareSequenceGapWave(t, owner, third)
	owner.config.observe = nil
	if _, err := owner.completeSourceWave(started, owner.current, results); !errors.Is(err, errClockUncertain) {
		t.Fatalf("clock error = %v", err)
	}
	if owner.distribution.NextAutomatic != math.MaxInt64 {
		t.Fatalf("backoff did not wait for trusted time: next=%d", owner.distribution.NextAutomatic)
	}
	var calls atomic.Int32
	owner.config.fetchSourceOperation = func(context.Context, int, source.Message) (source.Message, error) {
		calls.Add(1)
		return source.Message{}, nil
	}
	owner.config.clock = func() time.Time { return started.Add(60 * time.Second) }
	owner.config.observe = owner.config.clock
	if _, err := owner.Refresh(t.Context()); !errors.Is(err, errRefreshUnavailable) || calls.Load() != 0 {
		t.Fatalf("late join allowed premature contact: calls=%d err=%v", calls.Load(), err)
	}
	if owner.distribution.NextAutomatic != started.Add(90*time.Second).Unix() || owner.distribution.ConsecutiveFailures != 1 {
		t.Fatalf("restored clock did not start original backoff: %+v", owner.distribution)
	}
	if _, err := owner.Refresh(t.Context()); !errors.Is(err, errRefreshUnavailable) || calls.Load() != 0 {
		t.Fatalf("second attempt bypassed backoff: calls=%d err=%v", calls.Load(), err)
	}
}

func TestRejectedSequenceWaveDeferredBackoffSurvivesReopen(t *testing.T) {
	owner, _, third := newSequenceGapState(t)
	started, results := prepareSequenceGapWave(t, owner, third)
	owner.config.observe = nil
	if _, err := owner.completeSourceWave(started, owner.current, results); !errors.Is(err, errClockUncertain) {
		t.Fatalf("clock error = %v", err)
	}
	config := owner.config
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	config.clock = func() time.Time { return started.Add(time.Hour) }
	config.observe = config.clock
	var calls atomic.Int32
	config.fetchSourceOperation = func(context.Context, int, source.Message) (source.Message, error) {
		calls.Add(1)
		return source.Message{}, nil
	}
	reopened := reopenSequenceGapState(t, config)
	if reopened.distribution.NextAutomatic != math.MaxInt64 {
		t.Fatalf("reopen lost deferred backoff: %+v", reopened.distribution)
	}
	if _, err := reopened.Refresh(t.Context()); !errors.Is(err, errRefreshUnavailable) || calls.Load() != 0 {
		t.Fatalf("reopen allowed premature contact: calls=%d err=%v", calls.Load(), err)
	}
	if reopened.distribution.NextAutomatic != started.Add(time.Hour+30*time.Second).Unix() || reopened.distribution.ConsecutiveFailures != 1 {
		t.Fatalf("reopen did not persist original backoff: %+v", reopened.distribution)
	}
}

func TestDeferredSourceBackoffCommitFailureKeepsMarker(t *testing.T) {
	owner, _, third := newSequenceGapState(t)
	started, results := prepareSequenceGapWave(t, owner, third)
	owner.config.observe = nil
	if _, err := owner.completeSourceWave(started, owner.current, results); !errors.Is(err, errClockUncertain) {
		t.Fatalf("clock error = %v", err)
	}
	failure := errors.New("injected backoff commit failure")
	if err := owner.startDeferredSourceBackoffWithCommit(started.Add(time.Hour), func(string, []byte) error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("backoff commit error = %v", err)
	}
	if owner.distribution.NextAutomatic != math.MaxInt64 || owner.distribution.ConsecutiveFailures != 1 {
		t.Fatalf("failed commit lost deferred marker: %+v", owner.distribution)
	}
}

func TestRejectedSequenceWaveRetainsGuardDuringClockJump(t *testing.T) {
	owner, _, third := newSequenceGapState(t)
	started, results := prepareSequenceGapWave(t, owner, third)
	identity := owner.config.sourceInfo.Identities[0]
	family := sha256.Sum256([]byte(owner.config.sourceInfo.Families[0]))
	stable := func() time.Time { return started }
	owner.config.clock = func() time.Time { return started.Add(2 * time.Hour) }
	owner.config.observe = nil
	if _, err := owner.completeSourceWave(started, owner.current, results); !errors.Is(err, errClockUncertain) {
		t.Fatalf("clock error = %v", err)
	}
	if held, err := duty.ReadConflict(owner.config.localRoles, stable, identity, family); err != nil || !held {
		t.Fatalf("untrusted time released the live guard: held=%t err=%v", held, err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	if held, err := duty.ReadConflict(owner.config.localRoles, stable, identity, family); err != nil || !held {
		t.Fatalf("Close released the live guard under untrusted time: held=%t err=%v", held, err)
	}
}

func TestRejectedSequenceWaveRefusesUntrustedGuardRecovery(t *testing.T) {
	owner, _, third := newSequenceGapState(t)
	started, results := prepareSequenceGapWave(t, owner, third)
	owner.config.observe = nil
	if _, err := owner.completeSourceWave(started, owner.current, results); !errors.Is(err, errClockUncertain) {
		t.Fatalf("clock error = %v", err)
	}
	config := owner.config
	config.retainedHistory = true
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(config.localRoles); err != nil {
		t.Fatal(err)
	}
	storage, err := openTestDurableRoot(config.root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = activateState(config, storage, nil, nil)
	var recovery *RecoveryRequiredError
	if !errors.As(err, &recovery) || !errors.Is(err, errClockUncertain) {
		t.Fatalf("missing guard with untrusted clock opened: %v", err)
	}
}

func TestRejectedAutomaticWaveRetainsTerminalResult(t *testing.T) {
	owner, _, third := newSequenceGapState(t, errRejectedSourceWave)
	response := sequenceGapResponse(t, third)
	var count atomic.Int32
	var uncertain atomic.Bool
	clock := owner.config.clock
	owner.config.observe = func() time.Time {
		if uncertain.Load() {
			return time.Time{}
		}
		return clock()
	}
	owner.config.fetchSourceOperation = func(context.Context, int, source.Message) (source.Message, error) {
		if count.Add(1) == 2 {
			uncertain.Store(true)
		}
		return response, nil
	}
	ticks := make(chan time.Time, 1)
	owner.automaticDone = make(chan struct{})
	owner.work.Add(1)
	go func() { defer close(owner.automaticDone); owner.runAutomaticRefresh(owner.workContext, ticks, nil) }()
	ticks <- time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := owner.Wait(ctx); !errors.Is(err, sequenceRefusal(t)) || !errors.Is(err, errClockUncertain) {
		t.Fatalf("automatic wave Wait = %v", err)
	}
	if _, err := owner.Current(); !errors.Is(err, sequenceRefusal(t)) {
		t.Fatalf("Current hid rejected wave: %v", err)
	}
	if err := owner.Close(); !errors.Is(err, sequenceRefusal(t)) {
		t.Fatalf("Close hid rejected wave: %v", err)
	}
}

func TestRejectedSequenceWaveCommitFailureKeepsWaveActive(t *testing.T) {
	owner, _, third := newSequenceGapState(t)
	started, results := prepareSequenceGapWave(t, owner, third)
	failure := errors.New("injected journal failure")
	_, err := owner.completeSourceWaveWithConflictCommit(started, owner.current, results, func(string, []byte) error { return failure })
	if !errors.Is(err, sequenceRefusal(t)) || !errors.Is(err, failure) {
		t.Fatalf("selection and commit errors = %v", err)
	}
	if !owner.distribution.CycleActive || owner.distribution.Attempts != [4]byte{journal.AttemptInFlight, journal.AttemptInFlight} {
		t.Fatalf("failed commit falsely completed the wave: %+v", owner.distribution)
	}
}

func TestRejectedSequenceWaveUncertainCommitRetainsGuard(t *testing.T) {
	owner, _, third := newSequenceGapState(t, durable.ErrPointerSyncUncertain)
	started, results := prepareSequenceGapWave(t, owner, third)
	_, err := owner.completeSourceWaveWithConflictCommit(started, owner.current, results, func(string, []byte) error { return durable.ErrPointerSyncUncertain })
	if !errors.Is(err, sequenceRefusal(t)) || !errors.Is(err, durable.ErrPointerSyncUncertain) || !owner.closed {
		t.Fatalf("uncertain commit did not retain terminal failure: closed=%t err=%v", owner.closed, err)
	}
	identity := owner.config.sourceInfo.Identities[0]
	family := sha256.Sum256([]byte(owner.config.sourceInfo.Families[0]))
	if held, err := duty.ReadConflict(owner.config.localRoles, func() time.Time { return started }, identity, family); err != nil || !held {
		t.Fatalf("uncertain commit released guard: held=%t err=%v", held, err)
	}
}

func prepareSequenceGapWave(t *testing.T, owner *State, third networkfixture.Epoch) (time.Time, []sourceResult) {
	t.Helper()
	response := sequenceGapResponse(t, third)
	owner.config.fetchSourceOperation = func(context.Context, int, source.Message) (source.Message, error) { return response, nil }
	started, err := trustedNow(owner.config, owner.distribution)
	if err != nil {
		t.Fatal(err)
	}
	order, _, err := owner.startSourceWave(started)
	if err != nil {
		t.Fatal(err)
	}
	results := make([]sourceResult, 0, len(order))
	for _, index := range order {
		if started, _, err := owner.beginLatestAttempt(index); err != nil || !started {
			t.Fatalf("start Source attempt %d: started=%t err=%v", index, started, err)
		}
		results = append(results, owner.fetchAndVerify(t.Context(), index, owner.current, owner.expiredClosedEpoch(started)))
	}
	return started, results
}

func TestExpiryDoesNotRetryPermanentSourceFailure(t *testing.T) {
	owner, _, third := newSequenceGapState(t)
	started, results := prepareSequenceGapWave(t, owner, third)
	expiry := owner.current.Header.ValidUntil
	owner.config.clock = func() time.Time { return expiry }
	owner.config.observe = owner.config.clock
	index := results[1].index
	results[1] = failedSourceResult(index, index, [4]byte{}, source.ErrAuthentication)
	_, err := owner.completeSourceWave(started, owner.current, results)
	if !errors.Is(err, errRejectedSourceWave) || owner.distribution.Outcomes[index] != journal.OutcomeAuthentication || owner.current.Header.Number != 1 {
		t.Fatalf("permanent refusal at expiry: %v, outcomes %v", err, owner.distribution.Outcomes)
	}
}
