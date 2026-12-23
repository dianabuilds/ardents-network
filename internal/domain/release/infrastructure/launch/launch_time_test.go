package launch

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/release"
)

type closingInputs struct {
	delay time.Duration
	err   error
	count int
}

func (f *closingInputs) Close() error {
	f.count++
	time.Sleep(f.delay)
	return f.err
}

type launchDeadline struct{ start, end time.Time }

func (d launchDeadline) CoversTimeRange(from, through time.Time) bool {
	return from.Equal(d.start) && !through.Before(from) && through.Before(d.end)
}

func TestFinishLaunchIncludesInputClosure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, delay := range []time.Duration{time.Second - time.Nanosecond, time.Second, time.Second + time.Nanosecond} {
			start := time.Now()
			limits := launchDeadline{start, start.Add(time.Second)}
			files := &closingInputs{delay: delay}
			if err := checkLaunchTime(limits, start, time.Now()); err != nil {
				t.Fatal(err)
			}
			err := finishLaunch(nil, files, false, limits, start)
			if files.count != 1 || (delay < time.Second && err != nil) ||
				(delay >= time.Second && !errors.Is(err, release.ErrTrustUnavailable)) {
				t.Fatalf("delay %s, closes %d, error %v", delay, files.count, err)
			}
		}
	})
}

func TestFinishLaunchRetainsErrorsAndTimeFreeRendering(t *testing.T) {
	prior, closeErr := errors.New("inspection"), errors.New("inputs")
	files := &closingInputs{err: closeErr}
	err := finishLaunch(prior, files, false, nil, time.Time{})
	if files.count != 1 || !errors.Is(err, prior) || !errors.Is(err, closeErr) {
		t.Fatal("lost failure during closure", err)
	}
	render := &closingInputs{}
	if err := finishLaunch(nil, render, true, nil, time.Time{}); err != nil || render.count != 1 {
		t.Fatal("rendering must close without time authority", err)
	}
	if !errors.Is(finishLaunch(nil, &closingInputs{}, false, nil, time.Now()), release.ErrTrustUnavailable) {
		t.Fatal("missing signed time limits")
	}
}

func TestLaunchUpperBoundChargesElapsedAndCalendarAdvance(t *testing.T) {
	ref := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		wall    time.Time
		elapsed time.Duration
		want    time.Time
	}{
		{"frozen", ref, time.Second, ref.Add(time.Second)},
		{"partial-rollback", ref.Add(time.Second), 3 * time.Second, ref.Add(3 * time.Second)},
		{"forward", ref.Add(time.Hour), time.Second, ref.Add(time.Hour)},
		{"before-reference", ref.Add(-time.Nanosecond), time.Second, time.Time{}},
		{"negative-elapsed", ref.Add(time.Hour), -1, time.Time{}},
		{"missing", time.Time{}, time.Second, time.Time{}},
		{"same-instant", ref.In(time.FixedZone("Colombo", 19800)), 0, ref},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := launchUpperBound(ref, tc.wall, tc.elapsed); !got.Equal(tc.want) {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
	if !launchUpperBound(time.Time{}, ref, 0).IsZero() {
		t.Fatal("missing original sample")
	}
}
