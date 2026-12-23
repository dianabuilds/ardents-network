package state

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	networkdomain "github.com/dianabuilds/ardents-network/internal/domain/network"

	"github.com/dianabuilds/ardents-network/internal/domain/network/state/durable"
)

func TestRepeatedProfileAuthenticationStillChecksLoadedBytesAndAuthority(t *testing.T) {
	owner, raw := closedProfileStoreFixture(t)
	if _, err := owner.AcceptClosedProfile(raw); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.CurrentRuntime(); err != nil {
		t.Fatal(err)
	}
	owner.mu.RLock()
	_, failedRead := owner.runtimeViewLocked(func([32]byte) (durable.ClosedProfileState, []byte, error) {
		return durable.ClosedProfileState{}, nil, errors.New("original durable read lost")
	})
	_, changedSignature := owner.runtimeViewLocked(func(generation [32]byte) (durable.ClosedProfileState, []byte, error) {
		stored, body, err := owner.storage.LoadClosedProfile(generation)
		body[len(body)-1] ^= 1
		return stored, body, err
	})
	owner.mu.RUnlock()
	if failedRead == nil || changedSignature == nil {
		t.Fatal("retained authentication replaced original durable bytes")
	}
	if _, err := owner.CurrentRuntime(); err != nil {
		t.Fatal("refused loaded input replaced genuine profile", err)
	}
	owner.config.closedProfileAuthority = append([]byte(nil), owner.config.closedProfileAuthority...)
	owner.config.closedProfileAuthority[0] ^= 1
	if _, err := owner.CurrentRuntime(); err == nil {
		t.Fatal("retained verification admitted a different authority")
	}
}

func TestRuntimeExactProfileAndDurableRecordAreBothRequired(t *testing.T) {
	root := t.TempDir()
	owner, signed := closedProfileStoreFixtureAt(t, root)
	if _, err := owner.AcceptClosedProfile(signed); err != nil {
		t.Fatal(err)
	}
	original, err := owner.CurrentRuntimeWitness()
	if err != nil {
		t.Fatal(err)
	}
	binding := original.View().ProfileBinding()
	generation := owner.current.Snapshot.Generation
	statePath := filepath.Join(root, "closed-profile-state-"+generation)
	profilePath := filepath.Join(root, "closed-profile-"+generation+".bin")
	record, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(record) != 112 || string(record[:8]) != "ARDCPST1" {
		t.Fatal("fixture lacks the original durable profile record")
	}
	changedProfile := append([]byte(nil), signed...)
	changedProfile[len(changedProfile)-1] ^= 1
	changedDigest := sha256.Sum256(changedProfile)
	changedRecord := append([]byte(nil), record...)
	const acceptedDigestOffset = 48
	copy(changedRecord[acceptedDigestOffset:], changedDigest[:])
	write := func(path string, contents []byte) {
		t.Helper()
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, profile := range [][]byte{signed[:len(signed)-1], append(append([]byte(nil), signed...), 0), nil} {
		write(profilePath, profile)
		if _, err := owner.CurrentRuntime(); err == nil {
			t.Fatalf("prior valid read masked a profile of length %d", len(profile))
		}
	}
	write(profilePath, signed)
	for _, contents := range [][]byte{record[:len(record)-1], append(append([]byte(nil), record...), 0), nil} {
		write(statePath, contents)
		if _, err := owner.CurrentRuntime(); err == nil {
			t.Fatalf("prior valid read masked a durable record of length %d", len(contents))
		}
	}

	write(statePath, changedRecord)
	if _, err := owner.CurrentRuntime(); err == nil {
		t.Fatal("authenticated original was accepted against the wrong durable digest")
	}
	if err := original.CheckCommit(binding); err == nil {
		t.Fatal("an actual mismatch did not retire the initial witness")
	}
	write(profilePath, changedProfile)
	if _, err := owner.CurrentRuntime(); err == nil {
		t.Fatal("matching durable digest replaced signature authentication")
	}
	write(profilePath, signed)
	write(statePath, record)
	restored, err := owner.CurrentRuntimeWitness()
	if err != nil || restored.SameOriginal(original) {
		t.Fatal("expected a fresh witness after restoring both files", err)
	}
}

func TestClosedProfileRejectsAmbiguousRecordBindingBeforeCommit(t *testing.T) {
	owner, raw := closedProfileStoreFixture(t)
	owner.current.Candidates = append(owner.current.Candidates, owner.current.Candidates[0])
	if _, err := owner.AcceptClosedProfile(raw); err == nil {
		t.Fatal("profile accepted an ambiguous record binding")
	}
	generation, err := closedProfileGeneration(owner.current.Snapshot.Generation)
	if err != nil {
		t.Fatal(err)
	}
	stored, _, err := owner.storage.LoadClosedProfile(generation)
	if err != nil || stored != (durable.ClosedProfileState{}) {
		t.Fatalf("ambiguous membership was durably accepted: %+v / %v", stored, err)
	}
}

func TestClosedRuntimeRejectsExpiryDuringDurableProfileRead(t *testing.T) {
	owner, raw := closedProfileStoreFixture(t)
	if _, err := owner.AcceptClosedProfile(raw); err != nil {
		t.Fatal(err)
	}
	now := owner.config.clock()
	owner.config.clock = func() time.Time { return now }
	owner.config.observe = owner.config.clock
	owner.mu.RLock()
	defer owner.mu.RUnlock()
	if _, err := owner.runtimeViewLocked(owner.loadRuntimeProfile); err != nil {
		t.Fatalf("positive control: %v", err)
	}
	_, err := owner.runtimeViewLocked(func(generation [32]byte) (durable.ClosedProfileState, []byte, error) {
		stored, body, err := owner.loadRuntimeProfile(generation)
		// The durable read completes at the expiry boundary, before State
		// verifies the returned bytes and publishes a usable observation.
		now = owner.current.Snapshot.ValidUntil
		return stored, body, err
	})
	if err == nil {
		t.Fatal("profile expired during I/O was published as current")
	}
}

func TestClosedRuntimeDoesNotReviveMemberUsingCallerTimeBeforeRead(t *testing.T) {
	owner, raw := closedProfileStoreFixture(t)
	beforeRead := owner.config.clock().Add(time.Second)
	observed := beforeRead.Add(time.Minute)
	owner.config.clock = func() time.Time { return observed }
	owner.config.observe = owner.config.clock
	member := &owner.current.Candidates[0]
	member.PublicKey, member.FamilyID, member.Capacity = [32]byte{1}, [32]byte{2}, 1
	member.ValidFrom, member.ValidUntil = beforeRead.Add(-time.Second), beforeRead.Add(time.Second)
	member.AssignmentNotAfter = observed.Add(time.Hour)
	if _, err := owner.AcceptClosedProfile(raw); err != nil {
		t.Fatal(err)
	}
	view, err := owner.CurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := view.Member(member.NodeID, beforeRead); err == nil {
		t.Fatal("caller time revived a member already expired at State observation")
	}
	if view.Members()[0].Current(beforeRead) {
		t.Fatal("inventory revived a member already expired at State observation")
	}
}

func TestClosedRuntimeZeroAndCopiedFacts(t *testing.T) {
	if err := (networkdomain.RuntimeView{}).Check(time.Now()); err == nil {
		t.Fatal("zero view accepted")
	}
	owner, raw := closedProfileStoreFixture(t)
	now := owner.config.clock()
	member := &owner.current.Candidates[0]
	member.PublicKey, member.FamilyID, member.Capacity = [32]byte{1}, [32]byte{2}, 1
	member.ValidFrom, member.ValidUntil, member.AssignmentNotAfter = now.Add(-time.Minute), now.Add(time.Hour), now.Add(time.Hour)
	if _, err := owner.AcceptClosedProfile(raw); err != nil {
		t.Fatal(err)
	}
	view, err := owner.CurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	first, err := view.Member(member.NodeID, now)
	if err != nil {
		t.Fatal(err)
	}
	copy := view.Members()
	copy[0].PublicKey = [32]byte{99}
	second, err := view.Member(member.NodeID, now)
	if err != nil || first != second {
		t.Fatal("returned member mutated owner")
	}
	profile := view.Profile()
	profile.TokenKeys[0].SPKI[0] ^= 1
	if profile.TokenKeys[0] == view.Profile().TokenKeys[0] {
		t.Fatal("profile copy aliases owner")
	}
	if _, err := view.Member(member.NodeID, member.ValidUntil); err == nil {
		t.Fatal("expired member accepted")
	}
	owner.mu.Lock()
	owner.distribution.Conflicting = true
	owner.mu.Unlock()
	if _, err := owner.CurrentRuntime(); err == nil {
		t.Fatal("conflicting State exposed runtime facts")
	}
}

// The wall and independent samples advance on each call. Check both the
// count and the instant used by every returned member.
func TestClosedRuntimeSharesOneObservationWithTheReturnedView(t *testing.T) {
	owner, raw := closedProfileStoreFixture(t)
	if _, err := owner.AcceptClosedProfile(raw); err != nil {
		t.Fatal(err)
	}
	base := owner.config.clock()
	var calls int
	owner.config.clock = func() time.Time { calls++; return base.Add(time.Duration(calls) * time.Second) }
	owner.config.observe = owner.config.clock
	owner.mu.RLock()
	view, err := owner.runtimeViewLocked(owner.storage.LoadClosedProfile)
	owner.mu.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	want := base.Add(time.Second)
	if calls != 2 || !view.ObservedAt().Equal(want) {
		t.Fatal("returned view does not share the single trusted observation")
	}
	participants, err := bindMembership(owner.verifiedProfile.bound.profile, owner.current.Candidates)
	if err != nil {
		t.Fatal(err)
	}
	same := participants.Observe(want).Members()
	returned := view.Members()
	if len(returned) != len(same) {
		t.Fatal("returned view membership differs from the bound observation")
	}
	for i := range same {
		if returned[i] != same[i] {
			t.Fatal("returned view membership differs from the bound observation")
		}
	}
	if err := view.Check(view.ObservedAt()); err != nil {
		t.Fatalf("shared observation is not current: %v", err)
	}
	// The witness path performs exactly one fresh observation (one wall and
	// one independent sample) and shares it with the returned view; a second
	// observation of the same immutable state would double the sample count.
	before := calls
	witness, err := owner.CurrentRuntimeWitness()
	if err != nil {
		t.Fatal(err)
	}
	if calls-before != 2 {
		t.Fatalf("witness path took %d clock samples, want one observation (2)", calls-before)
	}
	if witness.View().ProfileBinding() != view.ProfileBinding() {
		t.Fatal("witness view identity differs from the accepted profile")
	}
	if err := witness.View().Check(witness.View().ObservedAt()); err != nil {
		t.Fatalf("witness view is not current at its own observation: %v", err)
	}
}

func TestClosedRuntimeIncompleteMemberIsLocal(t *testing.T) {
	owner, raw := closedProfileStoreFixture(t)
	if _, err := owner.AcceptClosedProfile(raw); err != nil {
		t.Fatal(err)
	}
	view, err := owner.CurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if err := view.Check(owner.config.clock()); err != nil {
		t.Fatal(err)
	}
	if _, err := view.Member(owner.current.Candidates[0].NodeID, owner.config.clock()); err == nil {
		t.Fatal("incomplete member accepted")
	}
}

func TestClosedRuntimeMemberValidityIsLocal(t *testing.T) {
	for _, future := range []bool{false, true} {
		t.Run(map[bool]string{false: "expired", true: "not yet active"}[future], func(t *testing.T) {
			owner, raw := closedProfileStoreFixture(t)
			now := owner.config.clock()
			member := &owner.current.Candidates[0]
			member.PublicKey, member.FamilyID, member.Capacity = [32]byte{1}, [32]byte{2}, 1
			member.ValidFrom, member.ValidUntil = now.Add(-time.Hour), now
			member.AssignmentNotAfter = now.Add(time.Hour)
			if future {
				member.ValidFrom, member.ValidUntil = now.Add(time.Minute), now.Add(time.Hour)
			}
			if _, err := owner.AcceptClosedProfile(raw); err != nil {
				t.Fatal(err)
			}
			view, err := owner.CurrentRuntime()
			if err != nil || view.Check(now) != nil {
				t.Fatalf("one unavailable member retired the profile: %v", err)
			}
			if _, err := view.Member(member.NodeID, now); err == nil {
				t.Fatal("unavailable member accepted")
			}
		})
	}
}

func TestRuntimeBindsReplacementEpochEvenWithSameSignedProfile(t *testing.T) {
	owner, raw := closedProfileStoreFixture(t)
	if _, err := owner.AcceptClosedProfile(raw); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.CurrentRuntime(); err != nil {
		t.Fatal(err)
	}
	replacement := *owner.current
	replacement.Candidates = nil
	owner.current = &replacement
	if _, err := owner.CurrentRuntime(); err == nil {
		t.Fatal("previous Epoch supplied a retired member")
	}
}

func BenchmarkCurrentRuntime(b *testing.B) {
	owner, raw := closedProfileStoreFixture(b)
	if _, err := owner.AcceptClosedProfile(raw); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := owner.CurrentRuntime(); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRuntimeFromLoadedProfile isolates the checks and value copies after
// loading the durable pair. BenchmarkCurrentRuntime includes both file reads.
func BenchmarkRuntimeFromLoadedProfile(b *testing.B) {
	owner, raw := closedProfileStoreFixture(b)
	receipt, err := owner.AcceptClosedProfile(raw)
	if err != nil {
		b.Fatal(err)
	}
	stored, body, err := owner.storage.LoadClosedProfile(receipt.Generation)
	if err != nil {
		b.Fatal(err)
	}
	load := func([32]byte) (durable.ClosedProfileState, []byte, error) { return stored, body, nil }
	owner.mu.RLock()
	defer owner.mu.RUnlock()
	b.ReportAllocs()
	for b.Loop() {
		view, err := owner.runtimeViewLocked(load)
		if err != nil || view.ObservedAt().IsZero() {
			b.Fatal("runtime unavailable", err)
		}
	}
}

func TestWaitingRuntimeObservationsReadOriginalFilesAfterAdmission(t *testing.T) {
	root := t.TempDir()
	owner, raw := closedProfileStoreFixtureAt(t, root)
	if _, err := owner.AcceptClosedProfile(raw); err != nil {
		t.Fatal(err)
	}
	original, err := owner.CurrentRuntimeWitness()
	if err != nil {
		t.Fatal(err)
	}
	clock := owner.config.observe
	path := filepath.Join(root, "closed-profile-"+owner.current.Snapshot.Generation+".bin")
	synctest.Test(t, func(t *testing.T) {
		var observations, permits atomic.Int32
		first, next := make(chan struct{}), make(chan struct{})
		owner.config.permitWork = func() error { permits.Add(1); return nil }
		owner.config.observe = func() time.Time {
			switch observations.Add(1) {
			case 1:
				<-first
			case 2:
				<-next
			}
			return clock()
		}
		observe := func(result chan<- error) {
			witness, err := owner.CurrentRuntimeWitness()
			if err == nil && (!witness.SameOriginal(original) || witness.View().ObservedAt().IsZero()) {
				err = errors.New("observation lost its original witness or observation time")
			}
			result <- err
		}
		leader := make(chan error, 1)
		go observe(leader)
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		canceled := make(chan error, 1)
		go func() {
			_, err := owner.CurrentRuntimeContext(ctx)
			canceled <- err
		}()
		synctest.Wait()
		reused := owner.pendingRead
		if reused == nil {
			t.Fatal("observation did not queue behind the initial read")
		}
		originalDone := reused.done
		cancel()
		if err := <-canceled; !errors.Is(err, context.Canceled) {
			t.Fatal("queued observation failed to withdraw", err)
		}
		const waiters = 5
		group := make(chan error, waiters)
		for range waiters {
			go observe(group)
		}
		synctest.Wait()
		if owner.pendingRead != reused || reused.done == originalDone {
			t.Fatal("withdrawn round was not reused with a fresh completion signal")
		}
		close(first)
		synctest.Wait()
		if err := <-leader; err != nil {
			t.Fatal(err)
		}
		if observations.Load() != 2 {
			t.Fatalf("expected a fresh read for queued requests, observed %d", observations.Load())
		}
		// The second round already read disk. A later request must see the
		// missing signed bytes even while that valid result has not returned.
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		late := make(chan error, 1)
		go observe(late)
		synctest.Wait()
		close(next)
		for range waiters {
			if err := <-group; err != nil {
				t.Fatal("previous valid observation lost", err)
			}
		}
		if err := <-late; err == nil {
			t.Fatal("late request inherited another request's verified disk bytes")
		}
		if permits.Load() != waiters+3 || observations.Load() != 2 {
			t.Fatalf("permission checks %d, trusted-time samples %d", permits.Load(), observations.Load())
		}
	})
}

func TestCloseJoinsQueuedRuntimeObservations(t *testing.T) {
	owner, raw := closedProfileStoreFixture(t)
	if _, err := owner.AcceptClosedProfile(raw); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		clock := owner.config.observe
		first, queued := make(chan struct{}), make(chan struct{})
		queuedStarted := make(chan struct{})
		var reads int
		owner.config.observe = func() time.Time {
			reads++
			switch reads {
			case 1:
				<-first
			case 2:
				close(queuedStarted)
				<-queued
			}
			return clock()
		}
		observe := func(result chan<- error) {
			_, err := owner.CurrentRuntime()
			result <- err
		}
		firstResult, queuedResult := make(chan error, 1), make(chan error, 1)
		go observe(firstResult)
		synctest.Wait()
		go observe(queuedResult)
		synctest.Wait()
		closed := make(chan error, 1)
		go func() { closed <- owner.Close() }()
		// synctest.Wait does not treat an RWMutex writer as durably blocked.
		// Wait for Close to be the pending writer before releasing the read.
		writerWaiting := false
		for range 10_000 {
			if !owner.mu.TryRLock() {
				writerWaiting = true
				break
			}
			owner.mu.RUnlock()
			runtime.Gosched()
		}
		if !writerWaiting {
			t.Error("Close did not reach the State write lock")
		}
		close(first)
		select {
		case <-queuedStarted:
			if len(closed) != 0 {
				t.Error("Close returned while the queued observation was active")
			}
			close(queued)
			if err := <-queuedResult; err != nil {
				t.Error("queued observation failed:", err)
			}
		case err := <-queuedResult:
			close(queued)
			t.Error("queued observation finished without a fresh clock sample:", err)
		}
		if err := <-firstResult; err != nil {
			t.Error("first observation failed:", err)
		}
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
		if _, err := owner.CurrentRuntime(); err == nil {
			t.Fatal("closed State accepted a new observation")
		}
	})
}
