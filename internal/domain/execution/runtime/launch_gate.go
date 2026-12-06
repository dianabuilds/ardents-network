package runtime

import "context"

// All worker profiles share one inventory slot across local owners.
var launchGate = newWorkerLaunchGate()

type workerLaunchGate struct {
	slot    chan struct{}
	failed  chan struct{}
	failure error // Published once, before failed closes.
}

func newWorkerLaunchGate() *workerLaunchGate {
	return &workerLaunchGate{slot: make(chan struct{}, 1), failed: make(chan struct{})}
}

func (gate *workerLaunchGate) acquire(ctx context.Context) error {
	select {
	case gate.slot <- struct{}{}:
		return nil
	case <-gate.failed:
		return gate.failure
	case <-ctx.Done():
		// Prefer the physical cause if the owner has already published it.
		select {
		case <-gate.failed:
			return gate.failure
		default:
			return ctx.Err()
		}
	}
}

// Only the slot holder completes it, after a qualified handoff or after it
// joins the physical cleanup it owes. A failed cleanup keeps the slot for the
// process lifetime and wakes every waiter with the original cause.
func (gate *workerLaunchGate) complete(physical error) {
	if physical == nil {
		<-gate.slot
		return
	}
	gate.failure = physical
	close(gate.failed)
}
