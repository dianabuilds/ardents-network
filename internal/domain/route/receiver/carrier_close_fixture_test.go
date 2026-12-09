package receiver

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// heldCloseConn holds the physical Close of one outgoing Carrier at a barrier.
// It reports the first Close and counts every attempt.
type heldCloseConn struct {
	*lifecycleConn
	started chan struct{}
	arrived chan struct{}
	before  <-chan struct{}
	hold    <-chan struct{}
	closes  atomic.Int32
	once    sync.Once
}

func (conn *heldCloseConn) Close() error {
	conn.closes.Add(1)
	conn.once.Do(func() {
		if conn.arrived != nil {
			close(conn.arrived)
		}
		if conn.before != nil {
			<-conn.before
		}
		close(conn.started)
		<-conn.hold
	})
	return conn.lifecycleConn.Close()
}

// stopBound detects a stalled machine; it is not a measured duration.
const stopBound = 5 * time.Second

// beforeBarrierRelease fails when one stop step does not finish while the
// outgoing Close is held at its barrier.
func beforeBarrierRelease(t *testing.T, done <-chan struct{}, step string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(stopBound):
		t.Fatalf("%s waited for the outgoing Close", step)
	}
}

// afterBarrierRelease fails when one stop step does not finish once the
// barrier was released.
func afterBarrierRelease(t *testing.T, done <-chan struct{}, step string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(stopBound):
		t.Fatalf("%s did not finish", step)
	}
}
