package state

import (
	"context"
	"errors"
	"time"
)

var errRefreshUnavailable = errors.New("finite sources are temporarily unavailable")
var errClockUncertain = errors.New("clock confidence is outside the two-second bound")
var errRefreshActive = errors.New("network state refresh is already active")
var errRejectedSourceWave = errors.New("authenticated Source wave was rejected")

func (s *State) runAutomaticRefresh(ctx context.Context, ticks <-chan time.Time, results chan<- error) {
	defer s.work.Done()
	if s.initialRefreshDone != nil {
		select {
		case <-ctx.Done():
			return
		case <-s.initialRefreshDone:
		}
	}
	if ticks == nil {
		ticker := time.NewTicker(s.config.automatic)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			_, err := s.Refresh(ctx)
			// Close refuses new work before its cancellation reaches this loop.
			// A tick selected in that interval is orderly owner retirement.
			if errors.Is(err, errStateClosed) {
				return
			}
			if results != nil {
				select {
				case results <- err:
				case <-ctx.Done():
					return
				}
			}
			if terminalAutomaticRefresh(err) {
				s.mu.Lock()
				s.automaticErr = err
				s.invalidateRuntime()
				s.mu.Unlock()
				return
			}
		}
	}
}

func terminalAutomaticRefresh(err error) bool {
	return err != nil && (errors.Is(err, errRejectedSourceWave) || (!errors.Is(err, errRefreshUnavailable) &&
		!errors.Is(err, errClockUncertain) && !errors.Is(err, errRefreshActive) && !errors.Is(err, context.Canceled)))
}
