package runtime

import (
	"context"
	"testing"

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
