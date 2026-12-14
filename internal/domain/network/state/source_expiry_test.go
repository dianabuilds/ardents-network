package state

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
)

// Exercise both response orders against the two TLS Sources. Advance the
// independently observed clock exactly to expiry before one or both replies.
func CheckExpiryForTest(t *testing.T, s *State, scenario string, expiry time.Time, height uint64) {
	t.Helper()
	started, err := trustedNow(s.config, s.distribution)
	if err != nil || !started.Before(expiry) {
		t.Fatal(started, err)
	}

	order := [2]int{0, 1}
	if scenario == "expiry-second" {
		order = [2]int{1, 0}
	}
	fetch := s.config.fetchSourceOperation
	var operations []string
	var mu sync.Mutex
	var expired atomic.Bool
	var replies sync.WaitGroup
	replies.Add(2)
	before := s.config.clock
	s.config.clock = func() time.Time {
		if expired.Load() {
			return expiry
		}
		return before()
	}
	s.config.observe = s.config.clock
	both := scenario != "expiry-first" && scenario != "expiry-second"
	s.config.fetchSourceOperation = func(ctx context.Context, index int, msg source.Message) (source.Message, error) {
		mu.Lock()
		operations = append(operations, msg.Operation)
		mu.Unlock()
		response, err := fetch(ctx, index, msg)
		if both && (msg.Operation == "latest" || msg.Operation == "latest-profile") {
			replies.Done()
			replies.Wait()
		}
		if both || index == order[1] {
			expired.Store(true)
		}
		return response, err
	}
	if both {
		_, err = s.Refresh(t.Context())
	} else {
		if _, _, err := s.startSourceWave(started); err != nil {
			t.Fatal(err)
		}
		s.refreshing = true
		var results []sourceResult
		for _, i := range order {
			if ok, _, err := s.beginLatestAttempt(i); err != nil || !ok {
				t.Fatal(err)
			}
			result := s.fetchAndVerify(t.Context(), i, s.current, s.expiredClosedEpoch(started))
			if result.err != nil {
				t.Fatal(result.err)
			}
			results = append(results, result)
		}
		_, err = s.completeSourceWave(started, s.current, results)
	}
	if scenario == "expiry-bare" {
		if err != nil || s.current.Header.Number != 2 {
			t.Fatalf("bare successor: %v", err)
		}
		if _, err := s.CurrentRuntime(); err == nil {
			t.Fatal("bare successor granted authority")
		}
		return
	}
	if _, ok := err.(sourceRetryAfter); !ok || s.current.Header.Number != 1 || s.distribution.NextAutomatic <= expiry.Unix() || len(operations) != 2 || operations[0] != "latest" || operations[1] != "latest" {
		t.Fatalf("operations=%v current=E%d retry=%d err=%v", operations, s.current.Header.Number, s.distribution.NextAutomatic, err)
	}

	s.config.fetchSourceOperation = fetch
	retry := time.Unix(s.distribution.NextAutomatic, 0)
	s.config.clock = func() time.Time { return retry }
	s.config.observe = s.config.clock
	if view, err := s.Refresh(t.Context()); err != nil || view.Epoch != height {
		t.Fatalf("retry E%d: %v", view.Epoch, err)
	}
	if _, err := s.CurrentRuntime(); err != nil {
		t.Fatal(err)
	}
}
