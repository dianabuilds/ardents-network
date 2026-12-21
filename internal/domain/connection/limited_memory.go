//go:build connection_limits

package connection

import (
	"slices"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// One process ceiling for this isolated profile. The base charge lives
// under send.mu. Neither expansion queue can borrow from the other.
var limitedProcess struct{ send, receive endpointMemory }

const limitedBase = transfer.LimitedStorage + recordReserve

// LimitedOwner is shared by all streams of one Reader or Publication.
type LimitedOwner struct {
	self          *LimitedOwner
	send, receive ReplayBudget
}

// An Attachment holds the sole claim through initial authentication.
type limitedClaim struct {
	mu    sync.Mutex
	self  *limitedClaim
	owner *LimitedOwner
}

func (o *LimitedOwner) Reserve() (*limitedClaim, error) {
	m := &limitedProcess.send
	m.mu.Lock()
	defer m.mu.Unlock()
	if o == nil || o.self != nil && o.self != o {
		return nil, transfer.ErrIntegrity
	}
	if m.base >= 320*limitedBase {
		return nil, transfer.ErrBackpressure
	}
	o.self = o
	m.base += limitedBase
	c := &limitedClaim{owner: o}
	c.self = c
	return c, nil
}

func releaseLimitedBase() {
	m := &limitedProcess.send
	m.mu.Lock()
	m.base -= limitedBase
	m.mu.Unlock()
}

// Cancel follows physical join when installation failed.
func (c *limitedClaim) Cancel() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.self != c || c.owner == nil {
		return false
	}
	c.owner = nil
	releaseLimitedBase()
	return true
}

// Install transfers the claim after the initial authentication and
// authority checks. The surrounding Attachment still owns failed claims.
func (c *limitedClaim) Install(role wire.Role, sendBound, receiveBound uint64, continuous bool, cutoff time.Time) (*limitedStream, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.self != c || c.owner == nil || role != wire.RoleInitiator && role != wire.RolePublisher {
		return nil, transfer.ErrIntegrity
	}
	episode, err := transfer.NewRecoveryEpisode(1, time.Now(), cutoff)
	if err != nil {
		return nil, err
	}
	flow, err := transfer.NewLimitedFlow(sendBound, receiveBound, continuous)
	if err != nil {
		return nil, err
	}
	s := &limitedStream{&limitedState{role: role, flow: flow, continuous: continuous, episode: episode, changed: make(chan struct{})}}
	s.send = limitedWindow{pool: &limitedProcess.send, owner: &c.owner.send}
	s.receive = limitedWindow{pool: &limitedProcess.receive, owner: &c.owner.receive}
	c.owner = nil
	return s, nil
}

// Under the Stream lock, each direction holds at most one request. Only
// the pool lock can move a queued request into the granted state. Once
// used by a ring it stays charged until the entire Stream retires.
type limitedWindow struct {
	pool    *endpointMemory
	owner   *ReplayBudget
	request *replayRequest
	used    bool
}

func (w *limitedWindow) wait() <-chan struct{} {
	m, b := w.pool, w.owner
	m.mu.Lock()
	defer m.mu.Unlock()
	if w.request == nil {
		w.request = &replayRequest{}
		if m.available(b) {
			m.take(b)
			w.request.granted = true
		} else {
			w.request.ready = make(chan struct{})
			if len(b.waiting) == 0 {
				m.owners = append(m.owners, b)
			}
			b.waiting = append(b.waiting, w.request)
		}
	}
	if w.request.granted {
		return nil
	}
	return w.request.ready
}

func (w *limitedWindow) release() {
	r := w.request
	if r == nil {
		return
	}
	w.request = nil
	m, b := w.pool, w.owner
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.granted {
		m.giveBack(b)
		return
	}
	i := slices.Index(b.waiting, r)
	b.waiting = slices.Delete(b.waiting, i, i+1)
	if len(b.waiting) == 0 {
		i = slices.Index(m.owners, b)
		m.owners = slices.Delete(m.owners, i, i+1)
	}
}
