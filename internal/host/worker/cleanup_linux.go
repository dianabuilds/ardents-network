//go:build linux

package worker

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"time"

	cgroupevents "github.com/dianabuilds/ardents-network/internal/host/cgroup/events"
)

// Cleanup owns only one observed invocation and its pinned cgroup.
// Possession does not establish stop permission or qualify a launch. The launch
// owner must establish installed cleanup authority before exposing any Grant.
// Close retains its first failure; a retry cannot make a failed cleanup green.
// Its caller must retire the job and close the worker attachment before Close.
// Private roots are shared immutable artifacts, never writable job state.
// No system permission is installed or elevated by this owner.
type Cleanup struct {
	instance     Instance
	events       *os.File
	lifetime     *net.UnixConn
	lifetimeErr  error
	once         sync.Once
	err          error
	failureOnce  sync.Once
	firstFailure func(error)
}

// NewCleanup pins the original scope and binds its first physical failure to
// the concrete launch owner. Reporting precedes further waiting; it grants no
// cleanup completion and must not wait for Close or start another worker.
// If lifetime acquisition fails after pinning, the returned owner still owes
// Close. The caller must close the worker attachment before joining it.
func NewCleanup(instance Instance, firstFailure func(error)) (*Cleanup, error) {
	if instance.PID == 0 || instance.UID == 0 || instance.Invocation == [16]byte{} || firstFailure == nil {
		return nil, errors.New("document worker cleanup identity is unavailable")
	}
	events, err := pinCgroup(instance)
	if err != nil {
		return nil, err
	}
	return bindCleanup(instance, events, firstFailure, retainLifetime)
}

func bindCleanup(instance Instance, events *os.File, firstFailure func(error), retain func(context.Context, Instance) (*net.UnixConn, error)) (*Cleanup, error) {
	owner := &Cleanup{instance: instance, events: events, firstFailure: firstFailure}
	if instance.inv == applicationInventory {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		var err error
		owner.lifetime, err = retain(ctx, instance)
		if err != nil {
			owner.lifetimeErr = err
			owner.reportFailure(err)
			return owner, err
		}
	}
	return owner, nil
}

func (owner *Cleanup) reportFailure(err error) {
	if err != nil {
		owner.failureOnce.Do(func() {
			if owner.firstFailure != nil {
				owner.firstFailure(err)
			}
		})
	}
}

func (owner *Cleanup) Close() error {
	if owner == nil {
		return errors.New("document worker cleanup owner is absent")
	}
	owner.once.Do(func() {
		owner.err = owner.join()
		owner.reportFailure(owner.err)
		if owner.events != nil {
			closeErr := owner.events.Close()
			owner.reportFailure(closeErr)
			owner.err = errors.Join(owner.err, closeErr)
		}
	})
	return owner.err
}

func (owner *Cleanup) join() error {
	// Cleanup must survive cancellation of the job's context. The manager's
	// selected two-second stop is inside this independent finite join bound.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	// Only the qualification inventory uses a manager stop. The protected
	// worker holds a connection to its original lifetime service. Release it
	// even when the manager can no longer resolve the original invocation.
	var releaseErr error
	var stop func(context.Context, string, string) error
	if owner.instance.inv == applicationInventory {
		if owner.lifetime == nil {
			if owner.lifetimeErr == nil {
				return errLifetime
			}
			// No lifetime connection was retained. Closing the worker
			// attachment may retire the worker, but only removal of the
			// original pinned cgroup establishes completion here.
			return owner.waitOriginalCgroup(ctx, cgroupevents.Read, nil, nil, true)
		}
		releaseErr = owner.lifetime.Close()
		owner.reportFailure(releaseErr)
	} else {
		stop = func(ctx context.Context, name, role string) error {
			return stopInstance(ctx, owner.instance.inv, name, role)
		}
	}
	joined := owner.joinObserved(ctx, cgroupevents.Read, func(ctx context.Context, _, _ string) (properties, properties, error) {
		return readCleanupProperties(ctx, owner.instance, managerCall)
	}, stop)
	return errors.Join(releaseErr, joined)
}

func (owner *Cleanup) joinObserved(
	ctx context.Context,
	read func(*os.File) (bool, bool, error),
	properties func(context.Context, string, string) (properties, properties, error),
	stop func(context.Context, string, string) error,
) error {
	removed, _, initialErr := read(owner.events)
	owner.reportFailure(initialErr)
	if removed && initialErr == nil {
		return nil
	}
	unit, service, err := properties(ctx, owner.instance.Name, owner.instance.Role)
	if err != nil {
		// The manager may disappear while the original cgroup is still live.
		// Keep observing its pinned descriptor without stopping another unit.
		return owner.waitOriginalCgroup(ctx, read, initialErr,
			errors.New("document worker cleanup invocation is unavailable"), true)
	}
	if !sameCleanupInstance(owner.instance, unit, service) {
		identityErr := errors.New("document worker cleanup invocation changed")
		owner.reportFailure(identityErr)
		return owner.waitOriginalCgroup(ctx, read, initialErr,
			identityErr, false)
	}
	// A failed manager Stop is not an original-descendant join. Preserve that
	// failure while continuing to observe only the pinned kernel object.
	var stopErr error
	if stop != nil {
		stopErr = stop(ctx, owner.instance.Name, owner.instance.Role)
		owner.reportFailure(stopErr)
	}
	return owner.waitOriginalCgroup(ctx, read, errors.Join(initialErr, stopErr), nil, false)
}

// waitOriginalCgroup observes only the cgroup pinned before worker readiness.
// A manager identity mismatch cannot authorize a stop of the replacement.
func (owner *Cleanup) waitOriginalCgroup(
	ctx context.Context,
	read func(*os.File) (bool, bool, error),
	initialErr, identityErr error,
	requireRemoval bool,
) error {
	deadline, bounded := ctx.Deadline()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		gone, populated, err := read(owner.events)
		if err != nil {
			result := errors.Join(initialErr, identityErr, err)
			owner.reportFailure(result)
			return result
		}
		// An empty subtree can still exist after the manager loses the unit.
		joined := gone || (!requireRemoval && !populated)
		if joined && ctx.Err() == nil && (!bounded || time.Now().Before(deadline)) {
			if requireRemoval && initialErr == nil {
				return nil
			}
			result := errors.Join(initialErr, identityErr)
			owner.reportFailure(result)
			return result
		}
		select {
		case <-ctx.Done():
			result := errors.Join(initialErr, identityErr, errors.New("document worker cgroup cleanup did not complete"))
			owner.reportFailure(result)
			return result
		case <-ticker.C:
		}
	}
}
