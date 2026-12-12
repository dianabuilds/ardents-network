package receiver

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// These are pool-mechanism oracles, with injected validation and gated physical
// failure. Successful Network/Admission authority is covered by command tests.
func TestNodePoolOneOpeningAndIndependentWaiterCancellation(t *testing.T) {
	var p nodePool
	a := role.Authority{}
	a.Duty.NodeID = [32]byte{1}
	entered, gate := make(chan struct{}), make(chan struct{})
	var opened, released atomic.Int32
	physical := newLifecycleConn(false)
	finished := make(chan struct{})
	close(finished)
	owner := &heldCloseConn{lifecycleConn: physical, started: make(chan struct{}), hold: finished}
	open := func(context.Context) (*framing.Session, <-chan struct{}, func(), error) {
		opened.Add(1)
		close(entered)
		<-gate
		session := framing.Prepare(context.Background(), owner, time.Now().Add(5*time.Second), 32<<20, nil, false, framing.NewBudget(64<<20), framing.Handlers{})
		session.Start()
		return session, owner.started, func() { released.Add(1) }, nil
	}
	validate := func() error { return nil }
	firstResult := make(chan *pooledCarrier, 1)
	go func() {
		c, err := p.borrow(t.Context(), a, validate, open)
		if err != nil {
			t.Error(err)
		}
		firstResult <- c
	}()
	<-entered
	waiter, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.borrow(waiter, a, validate, open); !errors.Is(err, context.Canceled) {
		t.Fatal("waiter cancellation lost", err)
	}
	close(gate)
	first := <-firstResult
	second, err := p.borrow(t.Context(), a, validate, open)
	if err != nil || first != second || opened.Load() != 1 {
		t.Fatal("directed pair opened twice", err, opened.Load())
	}
	if err := first.release(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-physical.closed:
		t.Fatal("first borrower erased healthy sibling")
	default:
	}
	if released.Load() != 0 {
		t.Fatal("shared control reserve released early")
	}
	if err := second.release(); err != nil {
		t.Fatal(err)
	}
	if released.Load() != 1 {
		t.Fatal("last joined borrower did not release once")
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNodePoolWithdrawalJoinsUnpublishableLateDial(t *testing.T) {
	var p nodePool
	a := role.Authority{}
	a.Duty.NodeID = [32]byte{1}
	entered, gate := make(chan struct{}), make(chan struct{})
	physical := newLifecycleConn(false)
	finished := make(chan struct{})
	close(finished)
	owner := &heldCloseConn{lifecycleConn: physical, started: make(chan struct{}), hold: finished}
	late := errors.New("late physical retirement failed")
	physical.closeFailure = late
	var released atomic.Int32
	result := make(chan error, 1)
	go func() {
		_, err := p.borrow(t.Context(), a, func() error { return nil }, func(context.Context) (*framing.Session, <-chan struct{}, func(), error) {
			close(entered)
			<-gate
			session := framing.Prepare(context.Background(), owner, time.Now().Add(5*time.Second), 32<<20, nil, false, framing.NewBudget(64<<20), framing.Handlers{})
			session.Start()
			return session, owner.started, func() { released.Add(1) }, nil
		})
		result <- err
	}()
	<-entered
	p.interrupt()
	joined := make(chan error, 1)
	go func() { joined <- p.Close() }()
	select {
	case <-joined:
		t.Fatal("Close did not join owned dial")
	default:
	}
	close(gate)
	if err := lifecycleResult(t, result); !errors.Is(err, late) {
		t.Fatal("late failed Carrier published or error lost", err)
	}
	if err := lifecycleResult(t, joined); !errors.Is(err, late) {
		t.Fatal("pool lost late physical failure", err)
	}
	if released.Load() != 1 {
		t.Fatal("late result reservation leaked")
	}
}

func TestNodePoolRetainsLateWriterFailureAfterBorrowerJoin(t *testing.T) {
	var p nodePool
	late := errors.New("late pooled physical write failed")
	physical := newLifecycleConn(true)
	finished := make(chan struct{})
	close(finished)
	owner := &heldCloseConn{lifecycleConn: physical, started: make(chan struct{}), hold: finished}
	physical.writeIgnoresClose, physical.partial = true, late
	var released atomic.Int32
	var l *framing.Lane
	c, err := p.borrow(t.Context(), role.Authority{}, func() error { return nil }, func(context.Context) (*framing.Session, <-chan struct{}, func(), error) {
		s, lane, err := newJoinedSession(context.Background(), owner, time.Now().Add(5*time.Second), 32<<20, nil, framing.NewBudget(64<<20))
		l = lane
		return s, owner.started, func() { released.Add(1) }, err
	})
	if err != nil {
		t.Fatal(err)
	}
	written := make(chan error, 1)
	go func() { _, err := l.Write([]byte("started")); written <- err }()
	<-physical.writes
	joined := make(chan error, 1)
	go func() { joined <- c.release() }()
	<-physical.closed
	if released.Load() != 0 {
		t.Fatal("released before writer joined")
	}
	close(physical.writeGate)
	if err := lifecycleResult(t, written); !errors.Is(err, late) {
		t.Fatal(err)
	}
	if err := lifecycleResult(t, joined); !errors.Is(err, late) {
		t.Fatal(err)
	}
	for range 2 {
		if err := p.Close(); !errors.Is(err, late) {
			t.Fatal("pool discarded joined write failure", err)
		}
	}
}

func TestNodePoolRejectsMissingCloseWitness(t *testing.T) {
	var p nodePool
	physical := newLifecycleConn(false)
	released := false
	_, err := p.borrow(t.Context(), role.Authority{}, func() error { return nil }, func(context.Context) (*framing.Session, <-chan struct{}, func(), error) {
		s := framing.Prepare(context.Background(), physical, time.Now().Add(time.Minute), 32<<20, nil, false, framing.NewBudget(64<<20), framing.Handlers{})
		return s, nil, func() { released = true }, nil
	})
	if err == nil || !released {
		t.Fatalf("missing witness accepted or owner leaked: %v, released=%v", err, released)
	}
	if len(p.entries) != 0 {
		t.Fatal("missing witness published")
	}
}

func TestNodePoolJoinsCloseAlreadyStartedBySessionContext(t *testing.T) {
	var p nodePool
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	defer release()
	owner := &heldCloseConn{lifecycleConn: newLifecycleConn(false), started: make(chan struct{}), hold: hold}
	entry, err := p.borrow(t.Context(), role.Authority{}, func() error { return nil }, func(context.Context) (*framing.Session, <-chan struct{}, func(), error) {
		s := framing.PrepareNodeCarrier(ctx, owner, transport.ClosedCarrierTCP, time.Now().Add(time.Minute), nil, false, framing.NewBudget(64<<20), framing.Handlers{})
		s.Start()
		return s, owner.started, func() {}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	beforeBarrierRelease(t, owner.started, "context-owned Close")
	returned := make(chan (<-chan struct{}), 1)
	go func() { returned <- p.interrupt() }()
	var joined <-chan struct{}
	select {
	case joined = <-returned:
	case <-time.After(stopBound):
		t.Fatal("pool waited for Close completion instead of its witness")
	}
	select {
	case <-joined:
		t.Fatal("pool lost physical join")
	default:
	}
	release()
	afterBarrierRelease(t, joined, "pool physical join")
	_ = entry.release()
}
