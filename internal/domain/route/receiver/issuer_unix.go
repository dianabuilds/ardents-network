//go:build linux || darwin

package receiver

import (
	"context"
	"errors"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// holdIssuer retains one active operation and at most one waiting ordinary
// channel. Waiting consumes the original admission interval. The active
// slot survives until physical join.
func (r *Receiver) holdIssuer(ctx context.Context, bootstrap bool) (func(), error) {
	if ctx == nil || (r.config.Issue == nil && r.config.DecidePermission == nil) || r.issuerWork == nil {
		return nil, errors.New("route issuer composition absent")
	}
	select {
	case r.issuerWork <- struct{}{}:
	default:
		if bootstrap {
			return nil, errors.New("route issuer operation busy")
		}
		select {
		case r.issuerWaiting <- struct{}{}:
		default:
			return nil, errors.New("route issuer operation busy")
		}
		defer func() { <-r.issuerWaiting }()
		select {
		case r.issuerWork <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		<-r.issuerWork
		return nil, err
	}
	queues := r.queues
	if bootstrap {
		queues = r.bootstrap.Queues()
	}
	// The request, Admission response, RESULT and encoded output are distinct
	// bounded transport buffers. The shared duty budget counts all four copies.
	release, err := queues.HoldChild(4*(ardp.HeaderSize+ardp.IssuerBodySize) + admission.MaximumBatchTokens*admission.BlindSignatureSize)
	if err != nil {
		<-r.issuerWork
		return nil, err
	}
	return func() { release(); <-r.issuerWork }, nil
}
