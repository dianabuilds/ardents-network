//go:build linux || darwin

package receiver

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

type interruptListener struct {
	transport.ClosedSharedCarrierListener
	closed chan struct{}
}

type canceledAcceptListener struct {
	transport.ClosedSharedCarrierListener
	started chan struct{}
	cause   error
}

func (listener *canceledAcceptListener) Accept(ctx context.Context, _ time.Duration) (transport.ClosedSharedCarrier, error) {
	close(listener.started)
	<-ctx.Done()
	return transport.ClosedSharedCarrier{}, listener.cause
}
func (*canceledAcceptListener) Close() error { return nil }

func TestReceiverRetainsAcceptFailureDuringCancellation(t *testing.T) {
	independent := errors.New("original physical accept failure")
	for _, tc := range []struct {
		name        string
		cause       error
		wantFailure bool
	}{
		{"local interruption", context.Canceled, false},
		{"independent failure", independent, true},
		{"mixed interruption and failure", errors.Join(context.Canceled, independent), true},
		{"mixed deadline and failure", errors.Join(context.DeadlineExceeded, independent), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			listener := &canceledAcceptListener{started: make(chan struct{}), cause: tc.cause}
			r := &Receiver{ctx: ctx, cancel: cancel, listener: listener, done: make(chan struct{}), connections: make(map[net.Conn]struct{})}
			go r.run()
			<-listener.started
			cancel()
			err := r.Close()
			if errors.Is(err, independent) != tc.wantFailure {
				t.Fatalf("joined accept result = %v", err)
			}
			if !tc.wantFailure && err != nil {
				t.Fatalf("local interruption became failure: %v", err)
			}
		})
	}
}

func (listener *interruptListener) Close() error {
	close(listener.closed)
	return nil
}

type interruptConn struct {
	net.Conn
	started chan<- struct{}
	hold    <-chan struct{}
}

func (conn *interruptConn) Close() error {
	conn.started <- struct{}{}
	if conn.hold != nil {
		<-conn.hold
	}
	return conn.Conn.Close()
}

func TestReceiverInterruptJoinsIndependentConnectionsBeforeListener(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const count = 8
		started := make(chan struct{}, 2*count)
		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		defer release()
		listener := &interruptListener{closed: make(chan struct{})}
		receiver := &Receiver{listener: listener, connections: make(map[net.Conn]struct{}, count)}
		for i := range count {
			conn, peer := net.Pipe()
			t.Cleanup(func() { _ = peer.Close() })
			accepted := &interruptConn{Conn: conn, started: started}
			if i == 0 {
				accepted.hold = hold
			}
			receiver.connections[accepted] = struct{}{}
		}

		finished := make(chan struct{}, 2)
		interrupt := func() {
			receiver.interrupt()
			finished <- struct{}{}
		}
		go interrupt()
		synctest.Wait()
		if got := len(started); got != count {
			t.Errorf("held Close delayed other accepted connections: %d/%d started", got, count)
		}
		if !receiver.mu.TryLock() {
			t.Fatal("held Close prevented recording an independent result")
		}
		receiver.mu.Unlock()
		independent := errors.New("original independent retirement failure")
		receiver.record(independent)
		select {
		case <-listener.closed:
			t.Fatal("listener retired before the held connection")
		case <-finished:
			t.Fatal("interruption did not join the held connection")
		default:
		}

		go interrupt()
		release()
		<-finished
		<-finished
		<-listener.closed
		if got := len(started); got != count {
			t.Errorf("concurrent interruption started %d closes, want %d", got, count)
		}
		if !errors.Is(receiver.err, independent) {
			t.Fatalf("lost independent retirement failure: %v", receiver.err)
		}
	})
}

// requestConn reports the incoming request's first read and completed close.
// Until that read finishes HELLO the accepted Carrier has no framing Session
// cancellation of its own and depends on Receiver's interruption.
type requestConn struct {
	net.Conn
	reading, stopped    chan struct{}
	readOnce, closeOnce sync.Once
}

func (conn *requestConn) Read(p []byte) (int, error) {
	conn.readOnce.Do(func() { close(conn.reading) })
	return conn.Conn.Read(p)
}

func (conn *requestConn) Close() error {
	err := conn.Conn.Close()
	conn.closeOnce.Do(func() { close(conn.stopped) })
	return err
}

// stopOrderListener records its close and retains the accepted-connection order
// result of the shared transport.
type stopOrderListener struct {
	receiverSocketOrderListener
	stopped chan struct{}
}

func (listener stopOrderListener) Close() error {
	err := listener.receiverSocketOrderListener.Close()
	close(listener.stopped)
	return err
}

const escapeGrace = 50 * time.Millisecond

// joinedStep names a stop result that stays pending until the outgoing Close
// joins.
type joinedStep struct {
	done <-chan struct{}
	name string
}

// noneReturnWhileHeld fails when a joined stop result returns while the
// outgoing Close is held at its barrier. The grace only lets a wrongly
// unblocked goroutine show up; a joined result never produces one.
func noneReturnWhileHeld(t *testing.T, steps ...joinedStep) {
	t.Helper()
	escaped := make(chan string, len(steps))
	for _, step := range steps {
		go func() {
			<-step.done
			escaped <- step.name
		}()
	}
	timer := time.NewTimer(escapeGrace)
	defer timer.Stop()
	select {
	case name := <-escaped:
		t.Fatalf("%s returned before joining the outgoing Close", name)
	case <-timer.C:
	}
}

// interruptionSeenConn reports the accepted Carrier at the instant Receiver
// interrupts it.
type interruptionSeenConn struct {
	*requestConn
	seen     func()
	seenOnce sync.Once
}

func (conn *interruptionSeenConn) SetDeadline(end time.Time) error {
	conn.seenOnce.Do(conn.seen)
	return conn.requestConn.SetDeadline(end)
}

// interruptWithOutgoingCarriers runs one joined Receiver interruption with two
// pooled outgoing Carriers and one accepted connection. The first Carrier's
// physical Close waits at its barrier; the second closes at once and reports
// that on prompt.started. seen observes the accepted Carrier at the instant
// Receiver interrupts it, before the barrier is released. The outgoing
// Sessions have contexts of their own, so only the pool's stop seals them.
func interruptWithOutgoingCarriers(t *testing.T, seen func(held, prompt *pooledCarrier, heldOut, promptOut *heldCloseConn)) error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()
	var held, prompt *pooledCarrier
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	defer release()
	heldOut := &heldCloseConn{lifecycleConn: newLifecycleConn(false), started: make(chan struct{}), hold: hold}
	released := make(chan struct{})
	close(released)
	promptOut := &heldCloseConn{lifecycleConn: newLifecycleConn(false), started: make(chan struct{}), hold: released}
	in := &interruptionSeenConn{
		requestConn: &requestConn{Conn: local, reading: make(chan struct{}), stopped: make(chan struct{})},
		seen: func() {
			seen(held, prompt, heldOut, promptOut)
		},
	}
	listenerStopped := make(chan struct{})
	receiver := &Receiver{
		ctx: ctx, cancel: cancel,
		queues:      framing.NewBudget(64 << 20),
		connections: map[net.Conn]struct{}{in: {}},
		listener: stopOrderListener{
			receiverSocketOrderListener: receiverSocketOrderListener{connectionClosed: in.stopped},
			stopped:                     listenerStopped,
		},
	}
	borrow := func(a role.Authority, out *heldCloseConn) (*pooledCarrier, error) {
		return receiver.pool.borrow(ctx, a, func() error { return nil }, func(context.Context) (*framing.Session, <-chan struct{}, func(), error) {
			session := framing.PrepareNodeCarrier(context.Background(), out, transport.ClosedCarrierTCP, time.Now().Add(time.Minute), nil, false, receiver.queues, framing.Handlers{})
			session.Start()
			return session, out.started, func() {}, nil
		})
	}
	second := role.Authority{}
	second.Duty.NodeID[0] = 1
	var err error
	if held, err = borrow(role.Authority{}, heldOut); err != nil {
		return err
	}
	if prompt, err = borrow(second, promptOut); err != nil {
		return err
	}
	interrupted := make(chan struct{})
	go func() {
		receiver.interrupt()
		close(interrupted)
	}()
	beforeBarrierRelease(t, listenerStopped, "listener close")
	release()
	afterBarrierRelease(t, interrupted, "Receiver interruption")
	if held.session.Live() || prompt.session.Live() {
		t.Error("an outgoing Carrier is live after the joined interruption")
	}
	select {
	case <-listenerStopped:
	default:
		t.Error("listener was not closed")
	}
	if err := receiver.closeListener(); err != nil {
		t.Fatalf("listener result lost the accepted-connection order: %v", err)
	}
	if got := heldOut.closes.Load(); got != 1 {
		t.Errorf("held outgoing Carrier closed %d times, want 1", got)
	}
	if got := promptOut.closes.Load(); got != 1 {
		t.Errorf("prompt outgoing Carrier closed %d times, want 1", got)
	}
	_ = held.release()
	_ = prompt.release()
	return nil
}

// The outgoing Carriers are stopped before any accepted connection is
// interrupted and before the listener closes, while a physical Close is still
// held. Teardown that follows an accepted connection's interruption then finds
// every outgoing Carrier already sealed: its output is refused before the
// physical Carrier instead of starting while that Carrier is being closed.
// The interruption is concurrent, so the order is required on every repetition.
func TestReceiverInterruptRetiresOutgoingCarriersFirst(t *testing.T) {
	const interruptions = 100
	var live atomic.Int32
	for range interruptions {
		err := interruptWithOutgoingCarriers(t, func(held, prompt *pooledCarrier, _, _ *heldCloseConn) {
			if held.session.Live() || prompt.session.Live() {
				live.Add(1)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := live.Load(); got != 0 {
		t.Errorf("%d of %d interruptions reached an accepted connection before an outgoing Carrier stopped", got, interruptions)
	}
}

// The physical Close of every outgoing Carrier is requested before an
// accepted connection is interrupted; only its join was moved off that path.
// A held Close of one Carrier does not delay the request of another.
// Both owner witnesses are observed at the first accepted SetDeadline.
func TestReceiverInterruptRequestsOutgoingClosesBeforeAcceptedConnections(t *testing.T) {
	const interruptions = 20
	var unrequested atomic.Int32
	for range interruptions {
		err := interruptWithOutgoingCarriers(t, func(_, _ *pooledCarrier, heldOut, promptOut *heldCloseConn) {
			for _, out := range []*heldCloseConn{heldOut, promptOut} {
				select {
				case <-out.started:
				default:
					unrequested.Add(1)
				}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := unrequested.Load(); got != 0 {
		t.Errorf("%d of %d interruptions reached an accepted connection before an outgoing Close was requested", got, interruptions)
	}
}

// One outgoing Carrier holds its physical Close. The accepted connection and
// the listener must not wait for it; the joined result still must.
func TestReceiverInterruptDoesNotWaitForOutgoingClose(t *testing.T) {
	for _, held := range []bool{false, true} {
		name := "clean-stop"
		if held {
			name = "held-outgoing-close"
		}
		t.Run(name, func(t *testing.T) {
			hold := make(chan struct{})
			release := sync.OnceFunc(func() { close(hold) })
			if !held {
				release()
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			local, peer := net.Pipe()
			defer local.Close()
			defer peer.Close()
			in := &requestConn{Conn: local, reading: make(chan struct{}), stopped: make(chan struct{})}
			listenerStopped := make(chan struct{})
			accepted := transport.ClosedSharedCarrier{Connection: transport.Retain(in)}
			receiver := &Receiver{
				ctx: ctx, cancel: cancel,
				queues:      framing.NewBudget(64 << 20),
				connections: map[net.Conn]struct{}{accepted.Connection: {}},
				listener: stopOrderListener{
					receiverSocketOrderListener: receiverSocketOrderListener{connectionClosed: in.stopped},
					stopped:                     listenerStopped,
				},
			}
			physical := newLifecycleConn(false)
			out := &heldCloseConn{lifecycleConn: physical, started: make(chan struct{}), hold: hold}
			var controls atomic.Int32
			pooled, err := receiver.pool.borrow(ctx, role.Authority{}, func() error { return nil }, func(context.Context) (*framing.Session, <-chan struct{}, func(), error) {
				control, err := receiver.queues.HoldControl()
				if err != nil {
					return nil, nil, nil, err
				}
				session := framing.PrepareNodeCarrier(ctx, out, transport.ClosedCarrierTCP, time.Now().Add(time.Minute), nil, false, receiver.queues, framing.Handlers{})
				session.Start()
				return session, out.started, func() { control(); controls.Add(1) }, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			returnBorrow := sync.OnceFunc(func() { _ = pooled.release() })
			// A failed assertion must not leave the interruption held.
			t.Cleanup(func() {
				release()
				returnBorrow()
			})

			// As in run's worker: the request is followed by the accepted
			// Carrier's own close and unregistration.
			incomingEnd := make(chan struct{})
			go func() {
				_ = receiver.serveOuter(ctx, accepted)
				_ = accepted.Connection.Close()
				receiver.mu.Lock()
				delete(receiver.connections, accepted.Connection)
				receiver.mu.Unlock()
				close(incomingEnd)
			}()
			afterBarrierRelease(t, in.reading, "incoming request's first HELLO read")

			cancel()
			interrupted, returned, repeated := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() {
				receiver.interrupt()
				close(interrupted)
			}()
			// The forwarding borrower returns its Carrier after cancellation.
			go func() {
				returnBorrow()
				close(returned)
			}()
			// A repeated interruption joins the same result.
			go func() {
				receiver.interrupt()
				close(repeated)
			}()
			beforeBarrierRelease(t, out.started, "outgoing Close start")
			beforeBarrierRelease(t, incomingEnd, "incoming request interruption")
			beforeBarrierRelease(t, listenerStopped, "listener close")
			if held {
				noneReturnWhileHeld(t,
					joinedStep{interrupted, "Receiver interruption"},
					joinedStep{repeated, "repeated interruption"},
					joinedStep{returned, "borrower return"},
				)
				if got := controls.Load(); got != 0 {
					t.Fatalf("pool control capacity returned %d times before outgoing physical join", got)
				}
			}
			release()
			afterBarrierRelease(t, interrupted, "Receiver interruption")
			afterBarrierRelease(t, repeated, "repeated interruption")
			afterBarrierRelease(t, returned, "borrower return")
			if got := controls.Load(); got != 1 {
				t.Fatalf("pool control capacity returned %d times, want 1", got)
			}
			if got := out.closes.Load(); got != 1 {
				t.Fatalf("outgoing Carrier closed %d times, want 1", got)
			}
			select {
			case <-physical.closed:
			default:
				t.Fatal("outgoing Carrier was not physically closed")
			}
			select {
			case <-in.stopped:
			default:
				t.Fatal("accepted Carrier was not closed")
			}
			// The listener result retains the CR-080 order.
			if err := receiver.closeListener(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The first owner cannot acknowledge until the test releases it. This forces
// the scheduling window that a goroutine-start notification cannot close.
func TestReceiverWaitsForOwnerCloseWitness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		local, peer := net.Pipe()
		defer local.Close()
		defer peer.Close()
		allow, hold := make(chan struct{}), make(chan struct{})
		held := &heldCloseConn{lifecycleConn: newLifecycleConn(false), arrived: make(chan struct{}), before: allow, started: make(chan struct{}), hold: hold}
		ready := make(chan struct{})
		close(ready)
		prompt := &heldCloseConn{lifecycleConn: newLifecycleConn(false), started: make(chan struct{}), hold: ready}
		observed := make(chan struct{})
		in := &interruptionSeenConn{requestConn: &requestConn{Conn: local, reading: make(chan struct{}), stopped: make(chan struct{})}, seen: func() { close(observed) }}
		listener := make(chan struct{})
		r := &Receiver{ctx: ctx, cancel: cancel, queues: framing.NewBudget(64 << 20), connections: map[net.Conn]struct{}{in: {}}, listener: stopOrderListener{receiverSocketOrderListener: receiverSocketOrderListener{connectionClosed: in.stopped}, stopped: listener}}
		var entries []*pooledCarrier
		for i, out := range []*heldCloseConn{held, prompt} {
			a := role.Authority{}
			a.Duty.NodeID[0] = byte(i)
			entry, err := r.pool.borrow(ctx, a, func() error { return nil }, func(context.Context) (*framing.Session, <-chan struct{}, func(), error) {
				s := framing.PrepareNodeCarrier(context.Background(), out, transport.ClosedCarrierTCP, time.Now().Add(time.Minute), nil, false, r.queues, framing.Handlers{})
				return s, out.started, func() {}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			entries = append(entries, entry)
		}
		done := make(chan struct{})
		go func() { r.interrupt(); close(done) }()
		synctest.Wait()
		select {
		case <-held.arrived:
		default:
			t.Fatal("held owner did not enter Close")
		}
		select {
		case <-prompt.started:
		default:
			t.Fatal("independent owner did not start Close")
		}
		select {
		case <-observed:
			t.Fatal("accepted connection interrupted before owner acknowledgement")
		default:
		}
		close(allow)
		synctest.Wait()
		select {
		case <-observed:
		default:
			t.Fatal("accepted connection not interrupted after acknowledgements")
		}
		select {
		case <-listener:
		default:
			t.Fatal("listener waited for physical Close")
		}
		select {
		case <-done:
			t.Fatal("interrupt returned before physical Close joined")
		default:
		}
		close(hold)
		<-done
		for _, entry := range entries {
			_ = entry.release()
		}
	})
}
