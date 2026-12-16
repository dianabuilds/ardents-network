package connection

import "sync"

const replayWindowsPerOwner = 4

// ReplayBudget limits expanded send and read-ahead windows across one Reader or Publication.
// Its zero value is ready. A busy budget leaves the original window available.
type ReplayBudget struct {
	mu        sync.Mutex
	windows   int
	available chan struct{}
}

// waitAvailable returns nil if a reservation can be attempted now.
func (budget *ReplayBudget) waitAvailable() <-chan struct{} {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	return budget.waitAvailableLocked()
}

func (budget *ReplayBudget) waitAvailableLocked() <-chan struct{} {
	if budget.windows < replayWindowsPerOwner {
		return nil
	}
	if budget.available == nil {
		budget.available = make(chan struct{})
	}
	return budget.available
}

func (budget *ReplayBudget) reserve() bool {
	return budget.reserveOrWait() == nil
}

// reserveOrWait takes one window (nil) or subscribes to the next return
// under the same lock. A wakeup grants no reservation to any waiter.
func (budget *ReplayBudget) reserveOrWait() <-chan struct{} {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if wait := budget.waitAvailableLocked(); wait != nil {
		return wait
	}
	budget.windows++
	return nil
}

func (budget *ReplayBudget) release() {
	budget.mu.Lock()
	budget.windows--
	if budget.available != nil {
		close(budget.available)
		budget.available = nil
	}
	budget.mu.Unlock()
}

// expandReplayLocked runs at Application backpressure, with the original
// Stream's authority and mutex held. The same reservation survives replacement.
func (stream *Stream) expandReplayLocked(size int) bool {
	if stream.replayBudget == nil || stream.replayReserved || !stream.transfer.CanExpandSendReplay(size) ||
		!stream.replayBudget.reserve() {
		return false
	}
	if !stream.transfer.ExpandSendReplay(size) {
		stream.replayBudget.release()
		return false
	}
	stream.replayReserved = true
	return true
}
