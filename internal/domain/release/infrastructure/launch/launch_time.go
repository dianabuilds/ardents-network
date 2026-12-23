package launch

import (
	"errors"
	"io"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/release"
)

type launchTimeLimits interface {
	CoversTimeRange(from, through time.Time) bool
}

// Called last, after the verifier and any Source inspection have joined.
// Closing the platform inputs can itself consume the remaining lifetime.
func finishLaunch(result error, files io.Closer, renderOnly bool, limits launchTimeLimits, started time.Time) error {
	result = errors.Join(result, files.Close())
	if result != nil || renderOnly {
		return result
	}
	return checkLaunchTime(limits, started, time.Now())
}

func checkLaunchTime(limits launchTimeLimits, started, now time.Time) error {
	through := launchUpperBound(started.UTC(), now.UTC(), now.Sub(started))
	if limits == nil || through.IsZero() || !limits.CoversTimeRange(started.UTC(), through) {
		return release.ErrTrustUnavailable
	}
	return nil
}

// An earlier wall reading cannot recover time already spent in the check.
// Forward corrections can only shorten the remaining validity. This guard
// does not establish the accuracy of the original calendar reading.
func launchUpperBound(reference, wall time.Time, elapsed time.Duration) time.Time {
	if reference.IsZero() || wall.IsZero() || elapsed < 0 || wall.Before(reference) {
		return time.Time{}
	}
	projected := reference.Add(elapsed)
	if wall.After(projected) {
		return wall
	}
	return projected
}
