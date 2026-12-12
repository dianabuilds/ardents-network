package instance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/publication"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/durable"
)

type Acceptance struct {
	State            State
	Generation       uint64
	CredentialDigest [32]byte
}

// AcceptResponse applies an external response, checks the resulting public
// Credential on the same original root, and joins Close before reporting it.
func AcceptResponse(ctx context.Context, path string, raw []byte) (Acceptance, error) {
	return acceptResponse(ctx, path, raw, "")
}

// AcceptSuccessor requires the same retired Publication through response commit.
func AcceptSuccessor(ctx context.Context, path string, raw []byte, historyPath string) (Acceptance, error) {
	if historyPath == "" {
		return Acceptance{}, ErrInvalid
	}
	return acceptResponse(ctx, path, raw, historyPath)
}

func acceptResponse(ctx context.Context, path string, raw []byte, historyPath string) (Acceptance, error) {
	root, err := Open(ctx, path)
	if err != nil {
		return Acceptance{}, err
	}
	var history *durable.Root
	var accepted Acceptance
	var acceptErr error
	if historyPath != "" {
		if root.state.previous == nil {
			return Acceptance{}, errors.Join(ErrUnavailable, root.Close())
		}
		previous, err := root.state.previous.verify()
		if err != nil {
			return Acceptance{}, errors.Join(err, root.Close())
		}
		history, err = durable.OpenRetired(ctx, historyPath, root.path, root.state.pair, previous)
		if err != nil {
			return Acceptance{}, errors.Join(err, root.Close())
		}
		accepted, acceptErr = root.accept(ctx, raw, history)
		if acceptErr == nil {
			acceptErr = history.CheckRetired(ctx, previous)
		}
	} else {
		accepted, acceptErr = root.Accept(ctx, raw)
	}
	if acceptErr == nil {
		credential, err := root.Credential(ctx)
		if err != nil || credential.Delegation().Generation != accepted.Generation || credential.Digest() != accepted.CredentialDigest {
			acceptErr = errors.Join(ErrUnavailable, err)
		}
	}
	if err := errors.Join(acceptErr, history.Close(), root.Close(), ctx.Err()); err != nil {
		return Acceptance{}, err
	}
	return accepted, nil
}

// Accept consumes one external untrusted response. Identical accepted retries
// are idempotent; a different response cannot retain the original private key.
func (root *Root) Accept(ctx context.Context, raw []byte) (Acceptance, error) {
	return root.accept(ctx, raw, nil)
}

func (root *Root) accept(ctx context.Context, raw []byte, history *durable.Root) (Acceptance, error) {
	if root == nil || ctx == nil {
		return Acceptance{}, ErrUnavailable
	}
	root.mu.Lock()
	defer root.mu.Unlock()
	if err := root.check(ctx); err != nil {
		return Acceptance{}, err
	}
	if root.state.previous != nil {
		if history == nil || history.Pair(root.path) != root.state.pair {
			return Acceptance{}, ErrUnavailable
		}
	} else if history != nil {
		return Acceptance{}, ErrUnavailable
	}
	switch root.state.phase {
	case Accepted:
		if bytes.Equal(raw, root.state.response) {
			return root.acceptance()
		}
		return Acceptance{}, root.terminal(ctx, Conflicting, raw)
	case Pending:
		credential, err := publication.VerifyServiceResponse(raw, root.state.request)
		if err != nil {
			phase := Rejected
			if errors.Is(err, ErrUnavailable) {
				phase = Conflicting
			}
			return Acceptance{}, root.terminal(ctx, phase, raw)
		}
		next := root.state.clone()
		next.phase, next.response = Accepted, append([]byte(nil), raw...)
		if next.validateSuccession() != nil {
			next.erase()
			return Acceptance{}, root.terminal(ctx, Conflicting, raw)
		}
		if err = root.writeState(ctx, next); err != nil {
			next.erase()
			return Acceptance{}, err
		}
		root.replace(next)
		return Acceptance{State: Accepted, Generation: credential.Delegation().Generation, CredentialDigest: credential.Digest()}, nil
	case Consumed:
		result, err := root.acceptance()
		return result, errors.Join(err, ErrSuccessorRequired)
	default:
		return Acceptance{}, ErrUnavailable
	}
}

func (root *Root) terminal(ctx context.Context, phase State, raw []byte) error {
	next := root.state.clone()
	next.phase, next.terminal = phase, sha256.Sum256(raw)
	next.redact()
	if phase == Rejected {
		clear(next.response)
		next.response = nil
	}
	if err := root.writeState(ctx, next); err != nil {
		next.erase()
		return err
	}
	root.replace(next)
	return ErrUnavailable
}

func (root *Root) acceptance() (Acceptance, error) {
	credential, err := publication.VerifyServiceResponse(root.state.response, root.state.request)
	if err != nil {
		return Acceptance{}, err
	}
	return Acceptance{State: root.state.phase, Generation: credential.Delegation().Generation, CredentialDigest: credential.Digest()}, nil
}

func (root *Root) replace(next generationState) { root.state.erase(); root.state = next }
