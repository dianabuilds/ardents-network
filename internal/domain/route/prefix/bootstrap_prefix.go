package prefix

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// BootstrapConfig retains one genuine Domain-1 leg and physical reservation.
// It has no presentation callback: bootstrap cannot acquire private admission.
type BootstrapConfig struct {
	Leg      selection.Leg
	Current  func() (network.RuntimeView, error)
	Deadline time.Time
	Release  func() error
}

// BootstrapPrefix is a separate, finite issuer-only lifetime. It shares the
// framing/generation machinery, but never exposes an admitted Prefix or upgrades
// its children. The holder must join it before opening fresh admitted channels.
type BootstrapPrefix struct{ lifetime *Prefix }

func OpenBootstrap(ctx context.Context, config BootstrapConfig) (*BootstrapPrefix, error) {
	p, err := openPrefix(ctx, ctx, Config{Leg: config.Leg, Current: config.Current, Deadline: config.Deadline, Release: config.Release}, nil, true)
	if err != nil {
		return nil, err
	}
	return &BootstrapPrefix{lifetime: p}, nil
}

func (p *BootstrapPrefix) Issue(ctx context.Context, end time.Time, begin func(IssuerBinding) (IssuerBatch, error)) error {
	if p == nil {
		return net.ErrClosed
	}
	return p.lifetime.Issue(ctx, end, begin)
}

// Permission requests one decision from the exact State-pinned authorization
// duty under the original finite Bootstrap Prefix.
func (p *BootstrapPrefix) Permission(ctx context.Context, end time.Time, proof role.PermissionProof) ([]byte, error) {
	if p == nil {
		return nil, net.ErrClosed
	}
	return p.lifetime.Permission(ctx, end, proof)
}

// Permission uses an already paid Source and its original Control presentation.
func (h *SourceHandle) Permission(ctx context.Context, end time.Time, proof role.PermissionProof) ([]byte, error) {
	if err := h.Check(); err != nil {
		return nil, err
	}
	raw, err := h.generation.physical.Permission(ctx, end, proof)
	if err = errors.Join(err, h.Check()); err != nil {
		clear(raw)
		return nil, err
	}
	return raw, nil
}

func (p *Prefix) Permission(ctx context.Context, end time.Time, proof role.PermissionProof) ([]byte, error) {
	if proof == nil {
		return nil, errors.New("Permission intent absent")
	}
	var response []byte
	err := p.exchangePermissionOrBatch(ctx, end, ardp.PurposeAuthorization, func(b IssuerBinding) (IssuerBatch, error) {
		return IssuerBatch{Deadline: b.Deadline, Complete: func(raw []byte, err error, current func() error) error {
			if err = errors.Join(err, current()); err != nil {
				return err
			}
			response = bytes.Clone(raw)
			return nil
		}}, nil
	}, proof)
	if err != nil {
		clear(response)
		return nil, err
	}
	return response, nil
}

func (p *BootstrapPrefix) Close() error {
	if p == nil {
		return nil
	}
	return p.lifetime.Close()
}

func (p *BootstrapPrefix) Done() <-chan struct{} { return p.lifetime.Done() }

// CleanupResult reports only the original joined physical retirement.
func (p *BootstrapPrefix) CleanupResult() (error, bool) {
	if p == nil {
		return nil, true
	}
	return p.lifetime.CleanupResult()
}

// The two typed lifetimes share transport setup, without manufacturing a token
// presentation or inferring a mode from peer bytes.
func presentForwardingParent(ctx, caller context.Context, conn net.Conn, authority role.Authority, hello ardp.Hello, present role.Presentation, receive *framing.ForwardingReceive) error {
	if receive == nil {
		return presentPrefixRole(ctx, caller, conn, authority, hello, present, true)
	}
	return role.PresentForwarding(ctx, caller, conn, authority, hello, present, receive)
}

func presentPrefixRole(ctx, caller context.Context, conn net.Conn, authority role.Authority, hello ardp.Hello, present role.Presentation, bootstrap bool) error {
	if !bootstrap {
		return role.Present(ctx, caller, conn, authority, hello, present)
	}
	check := func() error {
		_, err := authority.Hello(hello, false)
		return errors.Join(err, ctx.Err(), caller.Err())
	}
	if err := check(); err != nil {
		return err
	}
	flight, err := bootstrapFlight(hello)
	if err != nil {
		return err
	}
	// Both canonical records are already available. Submit them together so
	// nested TLS does not create a separate credit exchange for each record.
	// Both fresh authority checks precede output; ACCEPT still has its own
	// post-I/O check below.
	if err := check(); err != nil {
		return err
	}
	if _, err := io.Copy(conn, bytes.NewReader(flight)); err != nil {
		return err
	}
	return errors.Join(framing.Accepted(conn), check())
}

// bootstrapFlight encodes only already available records. It grants no role
// authority and adds no buffering delay or new wire envelope.
func bootstrapFlight(hello ardp.Hello) ([]byte, error) {
	body, err := ardp.EncodeHello(hello)
	if err != nil {
		return nil, err
	}
	helloFrame, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindHello, Body: body})
	if err != nil {
		return nil, err
	}
	bootstrapFrame, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindBootstrap, Body: []byte{2}})
	if err != nil {
		return nil, err
	}
	return append(helloFrame, bootstrapFrame...), nil
}
