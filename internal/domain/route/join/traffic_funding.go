package join

import (
	"context"
	"errors"
	"net"

	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

type trafficFunding struct {
	done chan struct{}
	err  error
}

func (f *trafficFunding) Done() <-chan struct{} { return f.done }
func (f *trafficFunding) Err() error            { return f.err }

func (j *Joined) creditFundingReady() bool {
	if j.trafficReady == nil || !j.trafficReady() {
		return false
	}
	a := j.acquisition
	a.mu.Lock()
	defer a.mu.Unlock()
	return j.funding == nil
}

// prepareTraffic starts at most one refill on the original acquisition.
// Readers can leave that attempt to finish after consuming paid input.
// A completed failure stays available to the next network operation.
func (j *Joined) prepareTraffic() (framing.ReadFunding, error) {
	ready := j.trafficReady != nil && j.trafficReady()
	a := j.acquisition
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stream != j || a.closed || a.ctx.Err() != nil {
		return nil, errors.Join(net.ErrClosed, a.ctx.Err())
	}
	if j.funding != nil {
		return j.funding, nil
	}
	if ready {
		return nil, nil
	}
	attempt := &trafficFunding{done: make(chan struct{})}
	j.funding = attempt
	go func() {
		ctx, cancel := context.WithDeadline(a.ctx, j.end)
		err := j.fund(ctx)
		cancel()
		a.mu.Lock()
		defer a.mu.Unlock()
		attempt.err = err
		if err == nil {
			j.funding = nil
		}
		close(attempt.done)
	}()
	return attempt, nil
}

// Acquisition.Close has already sealed and canceled this owner before joining
// its refill. No attempt can enter while the parent is being returned.
func (j *Joined) joinFunding() {
	a := j.acquisition
	a.mu.Lock()
	attempt := j.funding
	a.mu.Unlock()
	if attempt != nil {
		<-attempt.done
	}
}
