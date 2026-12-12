package instance

import (
	"context"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/publication"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/durable"
)

// Only the immediately preceding public ceremony is needed. Consumption
// replaces it with the new signed response, never a chain of private states.
type predecessor struct {
	Request  []byte `json:"request"`
	Response []byte `json:"response"`
}

func (p *predecessor) verify() (publication.Credential, error) {
	request, err := publication.ParseServiceRequest(p.Request)
	if err != nil {
		return publication.Credential{}, err
	}
	return publication.VerifyServiceResponse(p.Response, request)
}

func (value generationState) validateSuccession() error {
	if value.previous == nil {
		if value.pair != [32]byte{} && value.phase != Consumed {
			return ErrInvalid
		}
		return nil
	}
	if value.pair == [32]byte{} || value.phase == Consumed || value.phase == Withdrawn {
		return ErrInvalid
	}
	previous, err := value.previous.verify()
	prior := previous.Delegation()
	if err != nil || prior.Network != value.request.NetworkID || prior.Instance == value.request.InstancePublic || prior.NotAfter.Unix() > value.request.NotBefore {
		return ErrInvalid
	}
	if len(value.response) != 0 {
		current, err := publication.VerifyServiceResponse(value.response, value.request)
		next := current.Delegation()
		if err != nil || next.Authority != prior.Authority || next.Target != prior.Target || next.Generation <= prior.Generation {
			return ErrInvalid
		}
	}
	return nil
}

// SuccessorRequest acquires both original owners afresh. A still live binding
// retains at least one lease until its borrowers have physically joined.
func SuccessorRequest(ctx context.Context, config Config, historyPath string, target [32]byte) ([]byte, error) {
	root, err := Open(ctx, config.Root)
	if err != nil {
		return nil, err
	}
	raw, err := root.prepareSuccessor(ctx, config, historyPath, target)
	if err = errors.Join(err, root.Close(), ctx.Err()); err != nil {
		return nil, err
	}
	return raw, nil
}

func (root *Root) prepareSuccessor(ctx context.Context, config Config, historyPath string, target [32]byte) (raw []byte, result error) {
	state := root.state
	if !canonicalTime(config.NotBefore) || !canonicalTime(config.NotAfter) || !config.NotAfter.After(config.NotBefore) || config.NotAfter.Sub(config.NotBefore) > 24*time.Hour || state.pair == [32]byte{} {
		return nil, ErrInvalid
	}
	prior := state.previous
	switch state.phase {
	case Consumed:
		prior = &predecessor{Request: publication.EncodeServiceRequest(state.request), Response: append([]byte(nil), state.response...)}
	case Pending, Accepted:
		if prior == nil || state.request.NotBefore != config.NotBefore.Unix() || state.request.NotAfter != config.NotAfter.Unix() {
			return nil, ErrUnavailable
		}
	default:
		return nil, ErrUnavailable
	}
	previous, err := prior.verify()
	value := previous.Delegation()
	if err != nil || value.Network != config.NetworkID || value.Target != target || config.NotBefore.Before(value.NotAfter) || value.Generation == ^uint64(0) {
		return nil, ErrInvalid
	}
	history, err := durable.OpenRetired(ctx, historyPath, root.path, root.state.pair, previous)
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, history.Close()) }()
	if history.Pair(root.path) != state.pair {
		return nil, ErrUnavailable
	}
	if state.phase == Consumed {
		if !time.Now().Before(config.NotAfter) {
			return nil, ErrInvalid
		}
		next, err := generateState(config.NetworkID, config.NotBefore.Unix(), config.NotAfter.Unix())
		if err != nil {
			return nil, err
		}
		next.pair, next.previous = state.pair, prior
		if err = history.CheckRetired(ctx, previous); err == nil {
			err = root.writeState(ctx, next)
		}
		if err != nil {
			next.erase()
			return nil, err
		}
		root.replace(next)
	}
	if err = history.CheckRetired(ctx, previous); err != nil {
		return nil, err
	}
	return root.Request(ctx)
}
