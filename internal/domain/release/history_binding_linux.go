package release

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

// CheckHistoryPath matches a composition's canonical history declaration to
// this original verifier's directory and lease, then reobserves its floors.
// It lends no directory, lease or authorization. Installation retains its own native path custody;
// CheckAuthorizations separately checks the genuine exact-target results.
func (v *Verifier) CheckHistoryPath(ctx context.Context, path string) error {
	work, leave, err := v.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	if !pathsyntax.IsCleanAbsolute(path) || path != v.store.path {
		return ErrTrustUnavailable
	}
	if err = v.store.checkHistoryIdentity(); err != nil {
		return err
	}
	if _, err = v.store.ReadFloors(); err != nil {
		return err
	}
	if err = v.store.checkHistoryIdentity(); err != nil {
		return err
	}
	err = errors.Join(ctx.Err(), work.Err())
	v.mu.Lock()
	if v.closed {
		err = errors.Join(err, ErrClosed)
	}
	v.mu.Unlock()
	return err
}
