package join

import (
	"context"
	"errors"
	"net"
	"time"

	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

type trafficFunding struct {
	until   time.Time // Zero for a byte refill.
	request *framing.TrafficRefill
	done    chan struct{}
	err     error
	stop    error
	refused bool
}

func (f *trafficFunding) Done() <-chan struct{} { return f.done }

func (f *trafficFunding) Err() error { return f.err }

// A byte refill may have occupied the same slot. Its refusal is not
// a decision on a later request for time.
func (f *trafficFunding) refusedThrough(until time.Time) bool {
	return f.refused && !until.IsZero() && f.until.Equal(until)
}

// Only consumers of already paid traffic can continue after a confirmed
// refusal. Coverage and observations retain the actual decision. Keep the
// attempt latched so another frame cannot start another exchange.
type paidTraffic struct{ *trafficFunding }

func (f paidTraffic) Err() error {
	if f.refused {
		return nil
	}
	return f.err
}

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
	attempt, err := j.prepareFunding(time.Time{})
	if attempt == nil {
		return nil, err
	}
	return paidTraffic{attempt}, err
}

// RetentionEnd is the immutable ceiling of the actual OPEN. It proves
// neither payment nor mutual acceptance of a later Service deadline.
func (j *Joined) RetentionEnd() time.Time {
	if j == nil {
		return time.Time{}
	}
	if j.retention.IsZero() {
		return j.end
	}
	return j.retention
}

// CoverThrough shares the one outstanding refill and its retirement with
// traffic. A preceding byte refill is joined, never treated as a time receipt.
// Refused is true only for this JOIN's confirmed no-grant decision. The
// error remains observable even when previously covered work can continue.
func (j *Joined) CoverThrough(ctx context.Context, until time.Time) (refused bool, err error) {
	if ctx == nil || j == nil || j.channel == nil || until != until.UTC().Truncate(time.Second) || until.After(j.retention) || !until.After(j.end) {
		return false, errors.New("invalid JOIN renewal bound")
	}
	for {
		if err := errors.Join(ctx.Err(), j.CheckOriginal()); err != nil {
			return false, err
		}
		attempt, err := j.prepareFunding(until)
		if err != nil || attempt == nil {
			return false, err
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-attempt.done:
			if attempt.err != nil {
				if !attempt.refusedThrough(until) {
					return false, attempt.err
				}
				if current := errors.Join(ctx.Err(), j.CheckOriginal()); current != nil {
					return false, errors.Join(attempt.err, current)
				}
				a := j.acquisition
				a.mu.Lock()
				live := a.stream == j && !a.closed && !j.fundingSealed && j.funding == attempt
				a.mu.Unlock()
				return live && j.session.Live(), attempt.err
			}
		}
	}
}

func (j *Joined) prepareFunding(until time.Time) (*trafficFunding, error) {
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
	end := j.end
	if j.retention.After(j.end) {
		end = j.session.PaidUntil()
	}
	if !until.IsZero() {
		if !time.Now().Before(end) {
			return nil, context.DeadlineExceeded
		}
		if !until.After(end) {
			return nil, nil
		}
	} else if j.trafficReady != nil && j.trafficReady() {
		return nil, nil
	}
	request, cancel := framing.NewTrafficRefill(a.ctx, end)
	attempt := &trafficFunding{until: until, request: request, done: make(chan struct{})}
	j.funding = attempt
	go func() {
		var err error
		if until.IsZero() {
			err = j.fund(request)
		} else {
			err = j.channel.PayThrough(request, until)
			if err == nil && j.session.PaidUntil().Before(until) {
				err = errors.New("JOIN time receipt missing")
			}
		}
		stop := request.Err()
		refused := framing.ConfirmedForwardRefusal(request, err)
		if stop != nil && refused {
			err = errors.Join(err, stop)
		}
		cancel()
		a.mu.Lock()
		defer a.mu.Unlock()
		attempt.err = err
		attempt.stop = stop
		attempt.refused = refused && stop == nil
		if err == nil {
			j.funding = nil
		}
		close(attempt.done)
	}()
	return attempt, nil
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
		if !framing.OnlyCancellation(attempt.err, attempt.stop) {
			return paidTraffic{attempt}.Err()
		}
	}
	return nil
}

// Covers compares the confirmed original JOIN payment at a local commit.
// This local comparison cannot replace CheckOriginal.
func (j *Joined) Covers(end time.Time) bool {
	return j != nil && j.session != nil && !end.IsZero() && !end.After(j.retention) && !end.After(j.session.PaidUntil()) && time.Now().Before(end)
}
