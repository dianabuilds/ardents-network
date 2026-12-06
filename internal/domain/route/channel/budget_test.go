package channel

import (
	"sync"
	"testing"
)

func TestChildMemoryRefusalDoesNotConsumeChildSlot(t *testing.T) {
	budget := NewBudget(1)
	for range 1024 {
		if release, err := budget.HoldChild(2); err == nil || release != nil {
			t.Fatal("oversized claim accepted")
		}
	}
	releases := make([]func(), 0, 1024)
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	for range 1024 {
		release, err := budget.HoldChild(0)
		if err != nil {
			t.Fatal("failed memory claim consumed a slot", err)
		}
		releases = append(releases, release)
	}
	if release, err := budget.HoldChild(0); err == nil || release != nil {
		t.Fatal("child ceiling exceeded")
	}
	releases[0]()
	replacement, err := budget.HoldChild(1)
	if err != nil {
		t.Fatal("released slot unavailable", err)
	}
	defer replacement()
	// A stale release cannot return the replacement's slot or memory.
	releases[0]()
	if release, err := budget.HoldChild(0); err == nil || release != nil {
		t.Fatal("stale release returned a live replacement slot")
	}
}

func TestChildReleaseReturnsSharedMemoryExactlyOnce(t *testing.T) {
	budget := NewBudget(16 << 10)
	child, err := budget.HoldChild(16 << 10)
	if err != nil {
		t.Fatal(err)
	}
	if release, err := budget.HoldControl(); err == nil || release != nil {
		t.Fatal("control bypassed child's principal memory")
	}
	var joined sync.WaitGroup
	for range 32 {
		joined.Go(child)
	}
	joined.Wait()
	control, err := budget.HoldControl()
	if err != nil {
		t.Fatal("joined child memory unavailable", err)
	}
	defer control()
	child()
	if release, err := budget.HoldChild(1); err == nil || release != nil {
		t.Fatal("stale child release erased live control memory")
	}
}

func TestEvictableJoinOutputPreservesCapacityAndHeadroom(t *testing.T) {
	const limit = 16 << 10
	const idle = 33
	for _, tc := range []struct {
		name string
		hold func(*Budget) (func(), bool)
	}{
		{"headroom", func(q *Budget) (func(), bool) {
			return func() { q.release(limit - 1) }, q.reserveLeaving(limit-1, 1)
		}},
		{"child", func(q *Budget) (func(), bool) {
			release, err := q.HoldChild(limit)
			return release, err == nil
		}},
		{"control", func(q *Budget) (func(), bool) {
			release, err := q.HoldControl()
			return release, err == nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := NewBudget(limit)
			owner := &Session{}
			if !q.reserve(idle) {
				t.Fatal("initial frame charge refused")
			}
			q.finishJoinOutput(owner, idle, make([]byte, idle))
			if q.reserveLeaving(limit, 1) || q.reserve(^uint64(0)) || q.idleJoinOwner != owner {
				t.Fatal("a request above original capacity changed the idle claim")
			}
			release, ok := tc.hold(q)
			if !ok || q.idleJoinOwner != nil {
				t.Fatal("an idle envelope reduced original capacity")
			}
			release()
			if q.used != 0 || q.channels != 0 || q.children != 0 {
				t.Fatal("a claim was not returned")
			}
		})
	}
}
