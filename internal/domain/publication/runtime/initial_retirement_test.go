package runtime

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
)

// Isolate the queue after wire completion. No accepting authority or physical
// prefixes are supplied, so the real watcher must retain a cleanup failure.
func queuePublisher(t *testing.T) *Publisher {
	ctx, cancel := context.WithCancel(t.Context())
	p := &Publisher{
		ctx: ctx, cancel: cancel, cancelPhysical: func() {},
		stopLifetime: func() bool { return true }, stopOperation: func() bool { return true },
		retirement: make(chan struct{}), watcherDone: make(chan struct{}), schedulerDone: make(chan struct{}),
		initialWake: make(chan struct{}, 1), initialDeliveries: make(map[[32]byte]*initialDelivery),
	}
	p.self = p
	close(p.schedulerDone)
	go p.watch()
	return p
}

func enqueueJoined(p *Publisher, id byte, ttl time.Duration) *initialDelivery {
	ctx, cancel := context.WithTimeout(p.ctx, ttl)
	s := &initialDelivery{publisher: p, nonce: [32]byte{id}, ctx: ctx, cancel: cancel, wireJoined: true,
		opening: &IntroductionOpening{publisher: p}, stopCaller: func() bool { return true }}
	p.mu.Lock()
	p.initialUsers.Add(1)
	p.flights.Add(1)
	p.initialDeliveries[s.nonce] = s
	p.initialMetric.Add(1)
	p.queueInitial(s)
	p.mu.Unlock()
	go func() { <-s.ctx.Done(); s.close() }()
	return s
}

func checkQueueReferences(t *testing.T, p *Publisher, want ...*initialDelivery) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for i, s := range p.readyInitial[:cap(p.readyInitial)] {
		if s == nil {
			continue
		}
		if i >= len(p.readyInitial) || n >= len(want) || want[n] != s {
			t.Errorf("unexpected reference at slot %d", i)
		}
		n++
	}
	if n != len(want) || len(p.initialDeliveries) != len(want) {
		t.Errorf("queue references=%d retained=%d want=%d", n, len(p.initialDeliveries), len(want))
	}
}

func TestInitialQueueExpiryAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := queuePublisher(t)
		first := enqueueJoined(p, 1, time.Hour)
		for id := byte(2); id <= 5; id++ {
			enqueueJoined(p, id, time.Second)
		}
		last := enqueueJoined(p, 6, time.Hour)
		time.Sleep(time.Second)
		synctest.Wait()
		checkQueueReferences(t, p, first, last)
		first.cancel()
		synctest.Wait()
		checkQueueReferences(t, p, last)
		if err := p.Close(); err == nil || p.Close() != err {
			t.Error("missing or changed physical cleanup failure")
		}
		checkQueueReferences(t, p)
		if p.readyInitial != nil {
			t.Errorf("closed Publisher kept queue len=%d cap=%d", len(p.readyInitial), cap(p.readyInitial))
		}
	})
}

// Exercise the same locked claim as NextAuthentication, without attempting
// to mint a Service attachment from a queue fixture.
func claimQueued(p *Publisher) *initialDelivery {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	return p.claimInitial()
}

func TestInitialQueueCompactionAndClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := queuePublisher(t)
		defer p.Close()
		first := enqueueJoined(p, 1, time.Hour)
		if claimQueued(p) != first {
			t.Fatal("first claim lost")
		}
		defer p.flights.Done()
		second := enqueueJoined(p, 2, time.Hour)
		for range 2*maximumInitialDeliveries - 2 {
			enqueueJoined(p, 3, time.Hour).close()
		}
		last := enqueueJoined(p, 4, time.Hour)
		if len(p.readyInitial) != 2 {
			t.Errorf("queue did not compact at bound: %d", len(p.readyInitial))
		}
		// first's old index now belongs to second.
		first.close()
		checkQueueReferences(t, p, second, last)
		last.close()
		checkQueueReferences(t, p, second)
		if claimQueued(p) != second {
			t.Fatal("live candidate lost after compaction")
		}
		p.flights.Done()
		second.close()
		checkQueueReferences(t, p)
	})
}

func TestInitialQueueConcurrentClaimAndStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := queuePublisher(t)
		expired := enqueueJoined(p, 1, time.Hour)
		live := enqueueJoined(p, 2, time.Hour)
		expired.cancel()
		results := make(chan *initialDelivery, 2)
		for range 2 {
			go func() { results <- claimQueued(p) }()
		}
		a, b := <-results, <-results
		if a == nil {
			a, b = b, a
		}
		if a != live || b != nil {
			t.Fatal("expected one exclusive live claim")
		}
		done := make(chan error, 1)
		go func() { done <- p.Close() }()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("Close returned before authentication joined")
		default:
		}
		if stream, err := p.NextStream(t.Context(), executionruntime.StreamContract{}); stream != nil || !p.StreamAcquisitionStopped(err) {
			t.Error("stopped Publisher admitted stream acquisition", err)
		}
		live.close()
		p.flights.Done()
		if <-done == nil {
			t.Fatal("missing physical cleanup failure")
		}
		checkQueueReferences(t, p)
	})
}
