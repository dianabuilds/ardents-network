//go:build linux || darwin

package hosting

import (
	"errors"
	"math"
	"testing"
)

func TestMeasuredTrafficDoesNotSettleUnfinishedWork(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	observer := openHostingFixture(t, root, reading, now)
	p, err := b.Reserve(t.Context(), confirmationRequest(*now, 100))
	if err != nil {
		t.Fatal(err)
	}
	check := func(used, held uint64) {
		t.Helper()
		v, e := observer.Observe(t.Context())
		if e != nil || v.UsedBytes != used || v.ReservedBytes != held || v.RemainingBytes != 1000-used-held {
			t.Fatal(v, e)
		}
	}
	var finish func() error
	for i := uint64(1); i <= 3; i++ {
		resolve, e := b.ReserveRefill(t.Context(), p, JointTraffic{Tx: 100, Rx: 100, Total: 100})
		if e != nil {
			t.Fatal(e)
		}
		// An unrelated sender can exactly match a pending amount.
		reading.Interfaces[0].Tx += 100
		check(100+i*100, 110+i*100)
		f, e := resolve(true)
		if e != nil || (i == 1) != (f != nil) {
			t.Fatal(i, e)
		}
		if f != nil {
			finish = f
		}
	}
	if e := finish(); e != nil {
		t.Fatal(e)
	}
	if p.workBytes != 100 || p.terminationBytes != 10 || p.joinedWorkBytes != 300 {
		t.Fatal("return changed original coverage")
	}
	check(400, 410)
	if _, e := p.DetachTermination(); !errors.Is(e, ErrUnavailable) {
		t.Fatal("sealed owner", e)
	}
	if _, e := observer.Reserve(t.Context(), confirmationRequest(*now, 81)); !errors.Is(e, ErrCapacity) {
		t.Fatal("premature credit", e)
	}
	reading.Interfaces[0].Rx += 12
	if e := p.ReleaseJoined(); e != nil {
		t.Fatal(e)
	}
	check(412, 0)
	reading.Interfaces[0].Tx += 17
	if e := errors.Join(finish(), p.ReleaseJoined()); e != nil {
		t.Fatal(e)
	}
	check(429, 0)
	reopened := openHostingFixture(t, root, reading, now)
	if v, e := reopened.Observe(t.Context()); e != nil || v.UsedBytes != 429 || v.ReservedBytes != 0 {
		t.Fatal(v, e)
	}
}

func TestInvalidJoinedShareCannotPartiallyReturnOrEraseUsage(t *testing.T) {
	root, reading, now := hostingFixture(t)
	b := openHostingFixture(t, root, reading, now)
	p, a, c := reserveJoinedReturn(t, b, *now)
	if e := errors.Join(a.ReturnThroughOriginal(), c.ReturnThroughOriginal()); e != nil {
		t.Fatal(e)
	}
	p.joinedWorkBytes = math.MaxUint64
	reading.Interfaces[0].Rx += 13
	e := p.ReleaseJoined()
	if e == nil || p.ReleaseJoined() != e {
		t.Fatal("bad return outcome", e)
	}
	state, err := readCommittedHostingState(b.root)
	if err != nil || state.Used != 113 || state.Reserved != 210 {
		t.Fatal(state, err)
	}
}
