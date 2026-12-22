//go:build linux || darwin

package instance

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/publication/durable"
)

// waitQueued blocks until exactly n callers are waiting in the coalescing queue,
// proving they were admitted while the current physical round holds its native
// read. The binding's local fence is real-time credential validity, so the oracle
// uses real channels rather than a fake-time bubble.
func waitQueued(t *testing.T, binding *Binding, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		binding.observeMu.Lock()
		got := 0
		if round := binding.pendingObservation; round != nil {
			got = round.waiters
		}
		binding.observeMu.Unlock()
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued callers = %d, want %d", got, n)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestBindingObservationCoalescesFreshRounds proves the rework §4.1 single-flight
// contract for the publication physical observation (audit DD-1): callers admitted
// before a round's native read share that one fresh round; a caller arriving during
// I/O waits for the next complete round; no positive result is retained across
// rounds. The held physical callback controls completion only — it is not a
// successful native custody observation. Mirrors the installation
// startup_check_observation freshness oracle.
func TestBindingObservationCoalescesFreshRounds(t *testing.T) {
	root, config := acceptedNativeRoot(t)
	history, err := durable.Open(context.Background(), config)
	if err != nil {
		_ = root.Close()
		t.Fatal(err)
	}
	binding, err := root.Bind(context.Background(), history)
	if err != nil {
		_ = root.Close()
		_ = history.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = binding.Close(); _ = root.Close(); _ = history.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan int, 3)
	releases := []chan struct{}{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	rounds := 0
	binding.observePhysical = func(context.Context, rootLease) error {
		rounds++
		started <- rounds
		<-releases[rounds-1]
		return nil
	}
	check := func() <-chan error {
		done := make(chan error, 1)
		go func() { done <- binding.observe(ctx) }()
		return done
	}
	first := check()
	if got := <-started; got != 1 {
		t.Fatal("first original round", got)
	}
	// These callers are admitted while round 1 holds its native read; they must
	// share the next fresh round, not borrow round 1's result.
	second, third := check(), check()
	waitQueued(t, binding, 2)
	close(releases[0])
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if got := <-started; got != 2 {
		t.Fatal("queued callers borrowed an earlier round", got)
	}
	for _, done := range []<-chan error{second, third} {
		select {
		case err := <-done:
			t.Fatal("queued caller escaped the held fresh round", err)
		default:
		}
	}
	// A caller admitted during round 2's I/O needs round 3.
	fourth := check()
	waitQueued(t, binding, 1)
	close(releases[1])
	for _, done := range []<-chan error{second, third} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if got := <-started; got != 3 {
		t.Fatal("caller admitted during I/O reused its result", got)
	}
	select {
	case err := <-fourth:
		t.Fatal("third round did not retain its waiter", err)
	default:
	}
	close(releases[2])
	if err := <-fourth; err != nil || rounds != 3 {
		t.Fatal("complete fresh rounds did not finish", rounds, err)
	}
	if got := binding.observeRoundCount.Load(); got != 3 {
		t.Fatalf("physical round count = %d, want 3", got)
	}
}

// TestBindingObservationCoalescingPreservesRevocation proves coalescing does not
// weaken the local gates: a revoked binding refuses every caller, and a canceled
// caller is refused even when it shares a round with a live caller.
func TestBindingObservationCoalescingPreservesRevocation(t *testing.T) {
	root, config := acceptedNativeRoot(t)
	history, err := durable.Open(context.Background(), config)
	if err != nil {
		_ = root.Close()
		t.Fatal(err)
	}
	binding, err := root.Bind(context.Background(), history)
	if err != nil {
		_ = root.Close()
		_ = history.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = binding.Close(); _ = root.Close(); _ = history.Close() })

	// A canceled caller shares the batch with a live caller but must still be
	// refused by its own cancellation gate.
	liveCtx, liveCancel := context.WithCancel(context.Background())
	defer liveCancel()
	deadCtx, deadCancel := context.WithCancel(context.Background())
	deadCancel()
	physical := make(chan struct{})
	binding.observePhysical = func(context.Context, rootLease) error {
		<-physical
		return nil
	}
	liveDone := make(chan error, 1)
	deadDone := make(chan error, 1)
	go func() { liveDone <- binding.observe(liveCtx) }()
	go func() { deadDone <- binding.observe(deadCtx) }()
	close(physical)
	if err := <-liveDone; err != nil {
		t.Fatal("live caller refused", err)
	}
	if err := <-deadDone; err == nil {
		t.Fatal("canceled caller accepted through a shared round")
	}

	// After revoke, every caller is refused at the local gate.
	if err := binding.Close(); err != nil {
		t.Fatal(err)
	}
	if err := binding.observe(context.Background()); err == nil {
		t.Fatal("revoked binding accepted an observation")
	}
}

func TestAdmittedCanceledCallerJoinsSharedObservation(t *testing.T) {
	root, config := acceptedNativeRoot(t)
	t.Cleanup(func() { _ = root.Close() })
	history, err := durable.Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = history.Close() })
	binding, err := root.Bind(t.Context(), history)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = binding.Close() })
	starts := make(chan struct{}, 2)
	releases := []chan struct{}{make(chan struct{}), make(chan struct{})}
	var once [2]sync.Once
	release := func(round int) { once[round].Do(func() { close(releases[round]) }) }
	defer release(0)
	defer release(1)
	var index int
	binding.observePhysical = func(context.Context, rootLease) error {
		round := index
		index++
		starts <- struct{}{}
		<-releases[round]
		return nil
	}
	start := func(ctx context.Context) <-chan error {
		done := make(chan error, 1)
		go func() { done <- binding.observe(ctx) }()
		return done
	}
	barrier := func() {
		t.Helper()
		select {
		case <-starts:
		case <-time.After(3 * time.Second):
			t.Fatal("round did not start")
		}
	}
	result := func(done <-chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(3 * time.Second):
			t.Fatal("admitted caller did not join")
			return nil
		}
	}
	first := start(t.Context())
	barrier()
	live := start(t.Context())
	waitQueued(t, binding, 1)
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := start(caller)
	waitQueued(t, binding, 2)
	release(0)
	if err := result(first); err != nil {
		t.Fatal(err)
	}
	barrier()
	cancel()
	select {
	case err := <-canceled:
		t.Fatalf("canceled caller left before current round joined: %v", err)
	default:
	}
	release(1)
	if err := result(live); err != nil {
		t.Fatal("live caller was refused", err)
	}
	if err := result(canceled); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled caller did not retain original refusal", err)
	}
	if rounds := binding.observeRoundCount.Load(); rounds != 2 {
		t.Fatal("unexpected number of rounds", rounds)
	}
}

func TestQueuedBindingObservationReadsCurrentFloor(t *testing.T) {
	root, config := acceptedNativeRoot(t)
	t.Cleanup(func() { _ = root.Close() })
	history, err := durable.Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = history.Close() })
	binding, err := root.Bind(t.Context(), history)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = binding.Close() })
	if err = binding.Consume(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := binding.observeRoundCount.Load()

	// Hold the first completed physical check before its result is delivered.
	// The queued observers must open floor again after the original read.
	checked, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	original := binding.observePhysical
	var first sync.Once
	binding.observePhysical = func(ctx context.Context, lease rootLease) error {
		err := original(ctx, lease)
		first.Do(func() { close(checked); <-release })
		return err
	}
	start := func() <-chan error {
		done := make(chan error, 1)
		go func() { done <- binding.observe(t.Context()) }()
		return done
	}
	leader := start()
	select {
	case <-checked:
	case <-time.After(3 * time.Second):
		t.Fatal("first physical check did not run")
	}
	a, b := start(), start()
	waitQueued(t, binding, 2)
	floor := filepath.Join(config.Root, "floor")
	if err = os.WriteFile(floor, []byte("8\n"), 0600); err != nil {
		t.Fatal(err)
	}
	resume()
	if err = <-leader; err != nil {
		t.Fatal(err)
	}
	for _, done := range []<-chan error{a, b} {
		if err = <-done; err == nil {
			t.Fatal("queued check reused the original floor")
		}
	}
	if rounds := binding.observeRoundCount.Load() - before; rounds != 2 {
		t.Fatalf("physical rounds = %d, want 2", rounds)
	}
	if err = os.WriteFile(floor, []byte("7\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = binding.observe(t.Context()); err != nil {
		t.Fatal("failed observation retained", err)
	}
	if err = os.Remove(floor); err != nil {
		t.Fatal(err)
	}
	if err = binding.observe(t.Context()); err == nil {
		t.Fatal("missing floor accepted")
	}
}
