package durable

import (
	"context"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/publication"
)

// Pair identifies the configured local paths across reopen. It is neither a
// floor nor authority to adopt a moved root or a restored disk snapshot.
func (root *Root) Pair(instancePath string) [32]byte {
	return pair(instancePath, root.path)
}

func pair(instancePath, historyPath string) [32]byte {
	return sha256.Sum256([]byte(instancePath + "\x00" + historyPath))
}

// OpenRetired never initializes missing history. The original lease remains
// held across the caller's private transition.
func OpenRetired(ctx context.Context, path, instancePath string, expected [32]byte, previous publication.Credential) (*Root, error) {
	value := previous.Delegation()
	if ctx == nil || path == "" || value.Generation == 0 || ctx.Err() != nil {
		return nil, errors.New("publication history unavailable")
	}
	absolute, err := filepath.Abs(path)
	if err != nil || pair(instancePath, absolute) != expected {
		return nil, errors.New("publication root pair differs")
	}
	root, err := openRoot(ctx, Config{Root: absolute, Target: value.Target, Network: value.Network}, syncDirectory, false)
	if err != nil {
		return nil, err
	}
	if err = root.CheckRetired(ctx, previous); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	return root, nil
}

// CheckRetired compares the authenticated predecessor with withdrawn history.
// A future start time alone cannot establish expiry.
func (root *Root) CheckRetired(ctx context.Context, previous publication.Credential) error {
	root.mu.Lock()
	defer root.mu.Unlock()
	return root.checkRetired(ctx, previous)
}

func (root *Root) checkRetired(ctx context.Context, previous publication.Credential) error {
	if err := root.check(ctx); err != nil {
		return err
	}
	value := previous.Delegation()
	floor, exists, err := readFloor(root.path)
	if err != nil || !exists || floor != root.floor || floor != value.Generation || root.current || root.reserved != nil ||
		value.Network != root.config.Network || value.Target != root.config.Target || time.Now().Before(value.NotAfter) ||
		root.predecessor.Generation != 0 && root.predecessor != value {
		return errors.Join(errors.New("publication predecessor unavailable"), err)
	}
	return ctx.Err()
}
