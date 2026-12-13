package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection"
)

func TestInitialQueueLeavesReplacementWithOriginalStream(t *testing.T) {
	p := &Publisher{initialWake: make(chan struct{}, 1), initialDeliveries: make(map[[32]byte]*initialDelivery)}
	first := &initialDelivery{nonce: [32]byte{1}, wireJoined: true, ctx: t.Context(), opening: &IntroductionOpening{}}
	replacement := &initialDelivery{nonce: [32]byte{2}, wireJoined: true, ctx: t.Context(), opening: &IntroductionOpening{stream: new(connection.Stream)}}
	p.initialDeliveries[first.nonce] = first
	p.initialDeliveries[replacement.nonce] = replacement

	p.queueInitial(replacement)
	if len(p.readyInitial) != 0 || len(p.initialWake) != 0 {
		t.Fatal("replacement entered or woke the initial authentication queue")
	}
	p.queueInitial(first)
	if len(p.readyInitial) != 1 || p.readyInitial[0] != first || len(p.initialWake) != 1 {
		t.Fatal("joined initial delivery did not enter and wake its queue")
	}
	if p.initialDeliveries[replacement.nonce] != replacement {
		t.Fatal("initial queue changed the original replacement retention")
	}
}

func TestCompactReadyInitialKeepsOriginalOrder(t *testing.T) {
	p := &Publisher{initialDeliveries: make(map[[32]byte]*initialDelivery)}
	makeState := func(id byte) *initialDelivery {
		state := &initialDelivery{nonce: [32]byte{id}, wireJoined: true, ctx: t.Context(), opening: &IntroductionOpening{}}
		p.initialDeliveries[state.nonce] = state
		return state
	}
	first, second, claimed, pending, stale, canceled := makeState(1), makeState(2), makeState(3), makeState(4), makeState(5), makeState(6)
	claimed.serviceClaimed = true
	pending.wireJoined = false
	delete(p.initialDeliveries, stale.nonce)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	canceled.ctx = ctx
	queue := []*initialDelivery{pending, second, stale, claimed, first, canceled}
	p.readyInitial = queue
	p.compactReadyInitial()
	if len(p.readyInitial) != 2 || p.readyInitial[0] != second || p.readyInitial[1] != first {
		t.Fatal("compaction did not keep the eligible candidates in queue order")
	}
	for _, state := range queue[2:] {
		if state != nil {
			t.Fatal("compaction retained an obsolete queue reference")
		}
	}
}

// Exercise only Publication's two linearization points. No owner here
// supplies authentication, payment or authority to write a Service record.
func TestRegistrationSwitchAndRetentionChooseOneDelivery(t *testing.T) {
	for _, order := range []string{"retain-before-ack", "ack-before-retain"} {
		t.Run(order, func(t *testing.T) {
			now := time.Now()
			old := &registrationPair{firstACK: now, cutoff: now.Add(time.Minute)}
			next := &registrationPair{}
			p := &Publisher{current: old, pending: next, connections: make(map[[32]byte]*connection.Stream)}
			stream := new(connection.Stream)
			var live []*connection.Stream
			var candidate *registrationPair
			var err error
			barrier := make(chan struct{})
			complete := make(chan struct{})
			go func() {
				defer close(complete)
				if order == "ack-before-retain" {
					<-barrier
				}
				p.mu.Lock()
				candidate, err = p.retainStream([32]byte{1}, stream)
				p.mu.Unlock()
				if order == "retain-before-ack" {
					close(barrier)
				}
			}()
			if order == "retain-before-ack" {
				<-barrier
			}
			p.mu.Lock()
			live = p.switchPairLocked(next, now, now.Add(10*time.Minute))
			p.mu.Unlock()
			if order == "ack-before-retain" {
				close(barrier)
			}
			<-complete
			if err != nil {
				t.Fatal(err)
			}
			defer p.connectionUsers.Done()
			if order == "retain-before-ack" {
				if candidate != old || len(live) != 1 || live[0] != stream {
					t.Fatal("pending pair surfaced or existing stream missed ACK")
				}
			} else if candidate != next || len(live) != 0 {
				t.Fatal("late retention missed current or duplicated ACK")
			}
			if !p.acceptingPair(candidate, now) && candidate != old {
				t.Fatal("invalid acknowledged pair")
			}
		})
	}
}
func TestRegistrationRetentionExcludesUnacknowledgedOrStoppedPair(t *testing.T) {
	for _, mode := range []string{"pending", "no-ack", "expired", "withdrawn"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Now()
			p := &Publisher{pending: &registrationPair{}, connections: make(map[[32]byte]*connection.Stream)}
			switch mode {
			case "no-ack":
				p.current = &registrationPair{cutoff: now.Add(time.Minute)}
			case "expired":
				p.current = &registrationPair{firstACK: now.Add(-time.Minute), cutoff: now}
			case "withdrawn":
				p.closed = true
			}
			p.mu.Lock()
			pair, err := p.retainStream([32]byte{1}, new(connection.Stream))
			p.mu.Unlock()
			if err == nil {
				p.connectionUsers.Done()
			}
			if pair != nil || (err != nil) != p.closed {
				t.Fatal("unauthorized registration proposed", err)
			}
		})
	}
}
