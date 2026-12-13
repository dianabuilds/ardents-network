package state

import "sync"

// stateLock preserves RWMutex writer preference. Only cancellable observations
// need a wakeup when a writer releases State. They share one notification
// without registering a goroutine or retaining individual callers.
type stateLock struct {
	sync.RWMutex
	notify   sync.Mutex
	released chan struct{}
}

func (m *stateLock) lockObservation(done <-chan struct{}) bool {
	if done == nil {
		m.RLock()
		return true
	}
	for !m.TryRLock() {
		// Retry under notify so a writer cannot release State between
		// observing contention and subscribing to its release.
		m.notify.Lock()
		if m.TryRLock() {
			m.notify.Unlock()
			return true
		}
		if m.released == nil {
			m.released = make(chan struct{})
		}
		released := m.released
		m.notify.Unlock()
		select {
		case <-done:
			return false
		case <-released:
		}
	}
	return true
}

func (m *stateLock) Unlock() {
	m.notify.Lock()
	m.RWMutex.Unlock()
	if m.released != nil {
		close(m.released)
		m.released = nil
	}
	m.notify.Unlock()
}
