package connection

import "sync"

const replayWindowsPerOwner = 4

// ReplayBudget limits expanded send windows across one Reader or Publication.
// Its zero value is ready. A busy budget leaves the original window available.
type ReplayBudget struct {
	mu      sync.Mutex
	windows int
}

func (budget *ReplayBudget) available() bool {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	return budget.windows < replayWindowsPerOwner
}

func (budget *ReplayBudget) reserve() bool {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if budget.windows == replayWindowsPerOwner {
		return false
	}
	budget.windows++
	return true
}

func (budget *ReplayBudget) release() {
	budget.mu.Lock()
	budget.windows--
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
