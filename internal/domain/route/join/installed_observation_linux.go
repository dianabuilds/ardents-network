//go:build linux && join_platform_native

package join

import "context"

// WaitInstalledRefill observes the attempt attached to this exact holder at the
// end of the installed workload. Only the driver is built with this tag.
func (j *Joined) WaitInstalledRefill(ctx context.Context) (bool, error) {
	if err := j.checkPublished(); err != nil {
		return false, err
	}
	j.acquisition.mu.Lock()
	attempt := j.funding
	j.acquisition.mu.Unlock()
	if attempt == nil {
		return false, nil
	}
	select {
	case <-attempt.Done():
		return true, attempt.Err()
	case <-ctx.Done():
		return true, ctx.Err()
	}
}

// WaitInstalledPeerClose verifies the original lane's decoded peer CLOSE once
// its dedicated reader has finished. Directional EOF alone cannot satisfy it.
func (j *Joined) WaitInstalledPeerClose(ctx context.Context) error {
	if err := j.checkPublished(); err != nil {
		return err
	}
	select {
	case <-j.session.Done():
		proof, err := j.DecodedPeerClose()
		if err != nil {
			return err
		}
		return proof.CheckOriginal(j)
	case <-ctx.Done():
		return ctx.Err()
	}
}
