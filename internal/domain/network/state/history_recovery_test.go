package state

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// The two TLS Sources supply E2 and E3. Pause only the selected call, allowing
// independent readers and a competing Refresh to exercise their own admission.
func CheckHistoryPermitForTest(t *testing.T, s *State, scenario string, middle, tip [32]byte) {
	t.Helper()
	stop := int32(3) // Refresh admission, E2, then E3.
	if scenario == "deny-history" {
		stop = 2
	}
	if scenario == "profile-conflict" || scenario == "deny-publication" {
		stop = 4
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	denied := errors.New("publication refused")
	var calls atomic.Int32
	s.config.permitWork = func() error {
		if calls.Add(1) == stop {
			close(entered)
			<-resume
			switch scenario {
			case "deny-history", "deny-tip", "deny-publication":
				return denied
			}
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { _, err := s.Refresh(t.Context()); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("missed permit %d: %v", stop, err)
	case <-entered:
	}
	if !s.mu.TryRLock() {
		close(resume)
		t.Fatalf("reader excluded during permit %d: %v", stop, <-done)
	}
	sequence := s.distribution.Sequence
	base := s.current
	s.mu.RUnlock()
	if view, err := s.Current(); err != nil || view.Epoch != 1 {
		t.Errorf("read during permit: %d, %v", view.Epoch, err)
	}
	if _, err := s.Refresh(t.Context()); !errors.Is(err, errRefreshActive) {
		t.Errorf("second wave: %v", err)
	}
	if _, err := s.storage.ReadGeneration(middle); (err == nil) != (stop > 2) {
		t.Errorf("unexpected E2 staging: %v", err)
	}
	if _, err := s.storage.ReadGeneration(tip); (err == nil) != (stop > 3) {
		t.Errorf("unexpected E3 staging: %v", err)
	}

	// Inject changes under the writer lock to isolate each revalidation rule.
	s.mu.Lock()
	switch scenario {
	case "profile-conflict":
		record, raw, err := s.storage.LoadClosedProfile(base.Header.Digest)
		if err != nil {
			t.Error(err)
		}
		record.Conflict = [32]byte{1}
		if err := s.storage.CommitClosedProfile(record, raw); err != nil {
			t.Error(err)
		}
	case "generation":
		s.current = nil
	case "pending":
		s.pendingDecision = base
	case "conflict":
		s.distribution.Conflicting = true
	case "clock":
		s.config.observe = func() time.Time { return time.Time{} }
	}
	s.mu.Unlock()
	var closed chan error
	if scenario == "close" {
		closed = make(chan error, 1)
		go func() { closed <- s.Close() }()
		<-s.workContext.Done()
		if root, err := openTestDurableRoot(s.config.root); err == nil {
			t.Error("Close released root before Refresh joined")
			root.Close()
		}
	}
	close(resume)
	err := <-done
	if err == nil {
		t.Fatal("published after losing permission or basis")
	}
	switch scenario {
	case "deny-history", "deny-tip", "deny-publication":
		if !errors.Is(err, denied) {
			t.Errorf("lost refusal: %v", err)
		}
	case "close":
		if !errors.Is(err, errStateClosed) {
			t.Errorf("close refusal: %v", err)
		}
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
	case "clock":
		if !errors.Is(err, errClockUncertain) {
			t.Errorf("clock refusal: %v", err)
		}
	case "conflict":
		if !s.distribution.Conflicting {
			t.Error("lost conflict")
		}
	case "pending":
		if s.pendingDecision != base {
			t.Error("consumed changed pending")
		}
	}
	if s.refreshing || s.distribution.Sequence != sequence || s.distribution.EpochFloor != 1 {
		t.Error("failed publication advanced journal or retained wave ownership")
	}
}
