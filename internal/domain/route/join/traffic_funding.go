package join

import (
	"errors"
	"net"

	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

type trafficFunding struct {
	request *framing.TrafficRefill
	done    chan struct{}
	err     error
	stop    error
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
	a := j.acquisition
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stream == j && j.fundingSealed {
		return nil, framing.ErrTrafficRefillSealed
	}
	if a.stream != j || a.closed || a.ctx.Err() != nil {
		return nil, errors.Join(net.ErrClosed, a.ctx.Err())
	}
	if j.funding != nil {
		return j.funding, nil
	}
	if j.trafficReady != nil && j.trafficReady() {
		return nil, nil
	}
	request, cancel := framing.NewTrafficRefill(a.ctx, j.end)
	attempt := &trafficFunding{request: request, done: make(chan struct{})}
	if j.limited == nil {
		j.lane.SetJoinFunding(attempt.done)
	}
	j.funding = attempt
	go func() {
		err := j.fund(request)
		stop := request.Err()
		cancel()
		a.mu.Lock()
		defer a.mu.Unlock()
		if _, local := err.(*framing.RefillShortage); local && stop != nil {
			err = errors.Join(err, stop)
		}
		attempt.err = err
		attempt.stop = stop
		if err == nil {
			if j.limited == nil {
				j.lane.SetJoinFunding(nil)
			}
			j.funding = nil
		}
		close(attempt.done)
	}()
	return attempt, nil
}

// startLimitedFunding begins at most one parent replenishment for the
// isolated JOIN without delaying already accepted reads.
func (j *Joined) startLimitedFunding() error {
	if j.fund == nil || j.trafficReady == nil || j.trafficReady() {
		return nil
	}
	_, err := j.prepareTraffic()
	return err
}

// fundLimited joins the current parent replenishment before an isolated JOIN
// write consumes the remaining allowance. A local shortage is temporary.
func (j *Joined) fundLimited() error {
	if j.fund == nil || j.trafficReady == nil || j.trafficReady() {
		return nil
	}
	funding, err := j.prepareTraffic()
	if err != nil || funding == nil {
		return err
	}
	<-funding.Done()
	if _, local := funding.Err().(*framing.RefillShortage); local {
		return nil
	}
	return funding.Err()
}

// Acquisition.Close has already sealed and canceled this owner before joining
// its refill. No attempt can enter while the parent is being returned.
func (j *Joined) joinFunding() error {
	a := j.acquisition
	a.mu.Lock()
	attempt := j.funding
	a.mu.Unlock()
	if attempt != nil {
		<-attempt.done
		// A refusal before presentation made no physical cleanup necessary.
		if _, local := attempt.err.(*framing.RefillShortage); local {
			return nil
		}
		if !framing.OnlyCancellation(attempt.err, attempt.stop) {
			return attempt.err
		}
	}
	return nil
}
