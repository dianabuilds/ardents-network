package channel

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"
)

// ErrTrafficRefillSealed reports that orderly JOIN retirement denied a new
// funding request before it started. A selected refill retains its own result.
var ErrTrafficRefillSealed = fmt.Errorf("JOIN traffic funding sealed: %w", net.ErrClosed)

// TrafficRefill owns one live JOIN funding request across its successive parent
// exchanges. Only a selected physical ADMIT may finish during voluntary closure.
type TrafficRefill struct {
	context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	sealed   bool
	selected *parentExchange
	refusal  error
}

// NewTrafficRefill retains the original acquisition's cancellation and horizon.
func NewTrafficRefill(parent context.Context, end time.Time) (*TrafficRefill, context.CancelFunc) {
	ctx, cancel := context.WithDeadline(parent, end)
	return &TrafficRefill{Context: ctx, cancel: cancel}, cancel
}

func (r *TrafficRefill) selectExchange(exchange *parentExchange) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sealed {
		return context.Canceled
	}
	if err := r.Err(); err != nil {
		return err
	}
	r.selected = exchange
	return nil
}

func (r *TrafficRefill) finishExchange(exchange *parentExchange) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refusal = nil
	if r.selected == exchange {
		r.refusal = exchange.refusal
		r.selected = nil
		if r.sealed {
			r.cancel()
		}
	}
}

// ConfirmedForwardRefusal recognizes only this attempt's last selected
// exchange. A preparation error, even a previous receipt, cannot qualify.
func ConfirmedForwardRefusal(caller context.Context, err error) bool {
	r, ok := caller.(*TrafficRefill)
	if !ok || err == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return err == r.refusal
}

// Seal denies a subsequent ADMIT. An already selected exchange retains its
// original currentness checks through the ACK handoff, bounded by both the
// original context and cleanup time. The caller still joins the actual work.
func (r *TrafficRefill) Seal(end time.Time) {
	r.mu.Lock()
	r.sealed = true
	if r.selected == nil {
		r.cancel()
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	timer := time.NewTimer(time.Until(end))
	select {
	case <-r.Done():
	case <-timer.C:
	}
	timer.Stop()
	r.cancel()
}
