//go:build linux || darwin

package hosting

import (
	"errors"
	"testing"
)

func TestReleaseStaysWithIssuingBudget(t *testing.T) {
	root, reading, now := hostingFixture(t)
	otherRoot, otherReading, otherNow := hostingFixture(t)
	a := openHostingFixture(t, root, reading, now)
	b := openHostingFixture(t, otherRoot, otherReading, otherNow)
	slot := *a
	p, err := slot.Reserve(t.Context(), confirmationRequest(*now, 100))
	if err != nil {
		t.Fatal(err)
	}
	q, err := b.Reserve(t.Context(), confirmationRequest(*otherNow, 200))
	if err != nil {
		t.Fatal(err)
	}
	end, err := p.DetachTermination()
	if err != nil {
		t.Fatal(err)
	}
	slot = *b
	if err = errors.Join(p.ReleaseJoined(), end(t.Context())); err != nil {
		t.Fatal(err)
	}
	checkBoundCover(t, a, 0)
	checkBoundCover(t, b, 210)
	if err = q.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
}

func TestAdditionalWorkStaysWithIssuingBudget(t *testing.T) {
	root, reading, now := hostingFixture(t)
	a := openHostingFixture(t, root, reading, now)
	other := openHostingFixture(t, root, reading, now)
	slot := *a
	p, err := slot.Reserve(t.Context(), confirmationRequest(*now, 100))
	if err != nil {
		t.Fatal(err)
	}
	copyOfSlot := slot
	if _, e := copyOfSlot.ReserveRefill(t.Context(), p, JointTraffic{Tx: 10, Rx: 10, Total: 10}); !errors.Is(e, ErrUnavailable) {
		t.Fatal("copy gained refill authority", e)
	}
	slot = *other
	if resolve, e := slot.ReserveRefill(t.Context(), p, JointTraffic{Tx: 10, Rx: 10, Total: 10}); resolve != nil || !errors.Is(e, ErrUnavailable) {
		t.Fatal("different open owner granted work", e)
	}
	checkBoundCover(t, a, 110)
	if err = p.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
}

func TestPendingRefillsStayWithTheirOwnConsumers(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	a, err := b.Reserve(t.Context(), confirmationRequest(*now, 100))
	if err != nil {
		t.Fatal(err)
	}
	c, err := b.Reserve(t.Context(), confirmationRequest(*now, 200))
	if err != nil {
		t.Fatal(err)
	}
	slot := *a
	work := JointTraffic{Tx: 10, Rx: 10, Total: 10}
	first, err := b.ReserveRefill(t.Context(), &slot, work)
	if err != nil {
		t.Fatal(err)
	}
	slot = *c
	second, err := b.ReserveRefill(t.Context(), &slot, work)
	if err != nil {
		t.Fatal(err)
	}
	closeSecond, err := second(true)
	if err != nil || closeSecond == nil {
		t.Fatal(err)
	}
	closeFirst, err := first(true)
	if err != nil || closeFirst == nil {
		t.Fatal("lost independent return", err)
	}
	if err = closeSecond(); err != nil {
		t.Fatal(err)
	}
	if err = c.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	checkBoundCover(t, b, 120)
	if err = closeFirst(); err != nil {
		t.Fatal(err)
	}
	if err = a.ReleaseJoined(); err != nil {
		t.Fatal(err)
	}
	checkBoundCover(t, b, 0)
}

func checkBoundCover(t *testing.T, b *Budget, want uint64) {
	t.Helper()
	v, err := b.Observe(t.Context())
	if err != nil || v.ReservedBytes != want {
		t.Fatalf("cover %d, want %d, error %v", v.ReservedBytes, want, err)
	}
}
