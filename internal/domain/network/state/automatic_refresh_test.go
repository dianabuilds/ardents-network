package state_test

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	state2 "github.com/dianabuilds/ardents-network/internal/domain/network/state"
)

const automaticRefreshTestWait = 5 * time.Second

func TestInitialRefreshPrecedesQueuedAutomaticTick(t *testing.T) {
	genesis := newFixture(t)
	successor := nextFixture(t, genesis)
	config, closeSources := sourceEnvironment(t, genesis, successor, successor)
	t.Cleanup(closeSources)
	first := openGatedRelay(t, config.Source.Sources[0].Address)
	second := openGatedRelay(t, config.Source.Sources[1].Address)
	config.Source.Sources[0].Address = first.listener.Addr().String()
	config.Source.Sources[1].Address = second.listener.Addr().String()
	config.AutomaticRefreshInterval = 100 * time.Millisecond
	config.InitialRefreshBeforeAutomatic = true
	config.ObserveClock = config.Clock
	ticks, results := make(chan time.Time, 1), make(chan error, 1)
	ticks <- time.Now() // The scheduler has a tick before the initial call.
	owner, err := state2.OpenWithAutomaticTicksForTest(config, ticks, results)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := owner.Close(); err != nil {
			t.Error(err)
		}
	})
	initial := make(chan error, 1)
	go func() { _, err := owner.Refresh(t.Context()); initial <- err }()
	first.awaitAccepted(t)
	second.awaitAccepted(t)
	select {
	case err := <-initial:
		t.Fatalf("initial wave returned before its sources: %v", err)
	default:
	}
	first.release()
	second.release()
	awaitRefresh(t, initial)
	if err := awaitAutomaticResult(t, results); err != nil {
		t.Fatalf("queued automatic refresh after initial wave: %v", err)
	}
	if _, err := owner.Refresh(t.Context()); err != nil {
		t.Fatalf("subsequent explicit refresh: %v", err)
	}
	if current, err := owner.Current(); err != nil || current.Epoch != 2 {
		t.Fatalf("current after refreshes = %+v, %v", current, err)
	}
}

func TestCanceledInitialRefreshDoesNotStartAutomaticWork(t *testing.T) {
	genesis := newFixture(t)
	successor := nextFixture(t, genesis)
	config, closeSources := sourceEnvironment(t, genesis, successor, successor)
	t.Cleanup(closeSources)
	first := openGatedRelay(t, config.Source.Sources[0].Address)
	second := openGatedRelay(t, config.Source.Sources[1].Address)
	config.Source.Sources[0].Address = first.listener.Addr().String()
	config.Source.Sources[1].Address = second.listener.Addr().String()
	config.AutomaticRefreshInterval = 100 * time.Millisecond
	config.InitialRefreshBeforeAutomatic = true
	config.ObserveClock = config.Clock
	ticks, results := make(chan time.Time, 1), make(chan error, 1)
	ticks <- time.Now()
	owner, err := state2.OpenWithAutomaticTicksForTest(config, ticks, results)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	initial := make(chan error, 1)
	go func() { _, err := owner.Refresh(ctx); initial <- err }()
	first.awaitAccepted(t)
	second.awaitAccepted(t)
	cancel()
	select {
	case err := <-initial:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("initial cancellation = %v", err)
		}
	case <-time.After(automaticRefreshTestWait):
		t.Fatal("canceled initial wave did not join")
	}
	if err := owner.Close(); err != nil {
		t.Fatalf("close after cancellation: %v", err)
	}
	select {
	case err := <-results:
		t.Fatalf("automatic work ran after failed initial wave: %v", err)
	default:
	}
}

func TestFailedInitialRefreshDoesNotStartAutomaticWork(t *testing.T) {
	genesis := newFixture(t)
	config, _ := sourceClientConfig(t, genesis)
	config.AutomaticRefreshInterval = 100 * time.Millisecond
	config.InitialRefreshBeforeAutomatic = true
	ticks, results := make(chan time.Time, 1), make(chan error, 1)
	ticks <- time.Now()
	owner, err := state2.OpenWithAutomaticTicksForTest(config, ticks, results)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Refresh(t.Context()); err == nil {
		t.Fatal("initial wave succeeded with both Sources unavailable")
	}
	failed, err := owner.Current()
	if closeErr := owner.Close(); closeErr != nil {
		t.Fatalf("close after failed initial wave: %v", closeErr)
	}
	if err != nil || failed.Digest != genesis.epochDigest || failed.SourceAttempts != 2 || failed.NextAutomatic.IsZero() {
		t.Fatalf("initial wave attempts=%d outcomes=%v retry=%v err=%v", failed.SourceAttempts, failed.SourceOutcomes, failed.NextAutomatic, err)
	}
	// A closed loopback port can refuse the dial or exhaust its bound.
	for _, outcome := range failed.SourceOutcomes[:2] {
		if outcome != "unavailable" && outcome != "timeout" {
			t.Fatalf("unexpected Source contact result %q", outcome)
		}
	}
	if len(ticks) != 1 {
		t.Fatal("failed initial wave consumed the queued automatic tick")
	}
	select {
	case err := <-results:
		t.Fatalf("automatic work ran after failed initial wave: %v", err)
	default:
	}
}

func TestCloseJoinsActiveAutomaticWaveWithoutInventingFailure(t *testing.T) {
	genesis := newFixture(t)
	successor := nextFixture(t, genesis)
	config, closeSources := sourceEnvironment(t, genesis, successor, successor)
	t.Cleanup(closeSources)
	firstRelay := openGatedRelay(t, config.Source.Sources[0].Address)
	secondRelay := openGatedRelay(t, config.Source.Sources[1].Address)
	config.Source.Sources[0].Address = firstRelay.listener.Addr().String()
	config.Source.Sources[1].Address = secondRelay.listener.Addr().String()
	config.AutomaticRefreshInterval = 100 * time.Millisecond
	config.ObserveClock = config.Clock
	ticks := make(chan time.Time)
	endpoint, err := state2.OpenWithAutomaticTicksForTest(config, ticks, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = endpoint.Close() })
	triggerAutomaticTick(t, ticks)
	firstRelay.awaitAccepted(t)
	secondRelay.awaitAccepted(t)
	// Both original contacts are active, not a tick arriving after retirement.
	// Close must interrupt and join that wave before releasing its own root.
	closed := make(chan error, 1)
	go func() { closed <- endpoint.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal("ordinary active-wave retirement invented a failure", err)
		}
	case <-time.After(automaticRefreshTestWait):
		t.Fatal("Close did not join its original active wave")
	}
	if _, err := endpoint.Current(); err == nil {
		t.Fatal("retired State regained authority")
	}
}

func TestAutomaticRefreshSkipsAnActiveInitialWave(t *testing.T) {
	genesis := newFixture(t)
	successor := nextFixture(t, genesis)
	config, closeSources := sourceEnvironment(t, genesis, successor, successor)
	t.Cleanup(closeSources)
	firstRelay := openGatedRelay(t, config.Source.Sources[0].Address)
	secondRelay := openGatedRelay(t, config.Source.Sources[1].Address)
	config.Source.Sources[0].Address = firstRelay.listener.Addr().String()
	config.Source.Sources[1].Address = secondRelay.listener.Addr().String()
	config.AutomaticRefreshInterval = 100 * time.Millisecond
	config.ObserveClock = config.Clock
	ticks, automaticResults := make(chan time.Time), make(chan error, 2)
	endpoint, err := state2.OpenWithAutomaticTicksForTest(config, ticks, automaticResults)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := endpoint.Close(); closeErr != nil {
			t.Errorf("close State: %v", closeErr)
		}
	})
	initial := make(chan error, 1)
	go func() {
		_, refreshErr := endpoint.Refresh(context.Background())
		initial <- refreshErr
	}()
	firstRelay.awaitAccepted(t)
	secondRelay.awaitAccepted(t)

	// A test-owned tick reaches the scheduler only while the observed initial
	// wave is still blocked, so its busy result proves the intended overlap.
	triggerAutomaticTick(t, ticks)
	if automaticErr := awaitAutomaticResult(t, automaticResults); automaticErr == nil {
		t.Fatal("automatic tick succeeded while the initial source wave was active")
	}
	firstRelay.release()
	secondRelay.release()
	awaitRefresh(t, initial)
	if current, currentErr := endpoint.Current(); currentErr != nil || current.Epoch != 2 {
		t.Fatalf("Current after active automatic tick = %+v, %v", current, currentErr)
	}
	triggerAutomaticTick(t, ticks)
	firstRelay.awaitAccepted(t)
	secondRelay.awaitAccepted(t)
	if automaticErr := awaitAutomaticResult(t, automaticResults); automaticErr != nil {
		t.Fatalf("automatic refresh after initial wave = %v", automaticErr)
	}
}

func TestInitialRefreshHealthyWithoutAutomaticScheduler(t *testing.T) {
	genesis := newFixture(t)
	successor := nextFixture(t, genesis)
	config, closeSources := sourceEnvironment(t, genesis, successor, successor)
	t.Cleanup(closeSources)
	firstRelay := openGatedRelay(t, config.Source.Sources[0].Address)
	secondRelay := openGatedRelay(t, config.Source.Sources[1].Address)
	config.Source.Sources[0].Address = firstRelay.listener.Addr().String()
	config.Source.Sources[1].Address = secondRelay.listener.Addr().String()
	endpoint, err := state2.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := endpoint.Close(); closeErr != nil {
			t.Errorf("close State: %v", closeErr)
		}
	})
	initial := make(chan error, 1)
	go func() {
		_, refreshErr := endpoint.Refresh(context.Background())
		initial <- refreshErr
	}()
	firstRelay.awaitAccepted(t)
	secondRelay.awaitAccepted(t)
	firstRelay.release()
	secondRelay.release()
	awaitRefresh(t, initial)
	if current, currentErr := endpoint.Current(); currentErr != nil || current.Epoch != 2 {
		t.Fatalf("Current after healthy initial refresh = %+v, %v", current, currentErr)
	}
}

func triggerAutomaticTick(t *testing.T, ticks chan<- time.Time) {
	t.Helper()
	select {
	case ticks <- time.Now():
	case <-time.After(automaticRefreshTestWait):
		t.Fatal("automatic scheduler did not receive its test tick")
	}
}

func awaitAutomaticResult(t *testing.T, results <-chan error) error {
	t.Helper()
	select {
	case result := <-results:
		return result
	case <-time.After(automaticRefreshTestWait):
		t.Fatal("automatic scheduler did not finish its refresh")
		return nil
	}
}

func awaitRefresh(t *testing.T, results <-chan error) {
	t.Helper()
	select {
	case refreshErr := <-results:
		if refreshErr != nil {
			t.Fatalf("initial Refresh = %v", refreshErr)
		}
	// A source exchange alone may take five seconds; the complete refresh
	// additionally joins its contacts and durably publishes the result.
	case <-time.After(30 * time.Second):
		t.Fatal("initial Refresh did not complete after relay release")
	}
}

type gatedRelay struct {
	listener    net.Listener
	target      string
	accepted    chan struct{}
	releaseC    chan struct{}
	releaseOnce sync.Once
	runDone     chan struct{}
	forwards    sync.WaitGroup
}

func openGatedRelay(t *testing.T, target string) *gatedRelay {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	relay := &gatedRelay{listener: listener, target: target, accepted: make(chan struct{}, 8), releaseC: make(chan struct{}), runDone: make(chan struct{})}
	go relay.run()
	t.Cleanup(func() {
		_ = listener.Close()
		relay.release()
		<-relay.runDone
		relay.forwards.Wait()
	})
	return relay
}

func (relay *gatedRelay) run() {
	defer close(relay.runDone)
	for {
		client, err := relay.listener.Accept()
		if err != nil {
			return
		}
		relay.accepted <- struct{}{}
		relay.forwards.Add(1)
		go relay.forward(client)
	}
}

func (relay *gatedRelay) forward(client net.Conn) {
	defer relay.forwards.Done()
	defer client.Close()
	<-relay.releaseC
	upstream, err := net.Dial("tcp", relay.target)
	if err != nil {
		return
	}
	defer upstream.Close()
	finished := make(chan struct{})
	go func() { _, _ = io.Copy(upstream, client); close(finished) }()
	_, _ = io.Copy(client, upstream)
	<-finished
}

func (relay *gatedRelay) awaitAccepted(t *testing.T) {
	t.Helper()
	select {
	case <-relay.accepted:
	case <-time.After(automaticRefreshTestWait):
		t.Fatal("State source did not reach gated relay")
	}
}

func (relay *gatedRelay) release() {
	relay.releaseOnce.Do(func() { close(relay.releaseC) })
}
