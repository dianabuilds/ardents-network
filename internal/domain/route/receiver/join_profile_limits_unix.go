//go:build join_limits && (linux || darwin)

package receiver

import (
	"context"
	"crypto/tls"
	"errors"
	"net"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/join/pairing"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// joinProfile retains the isolated JOIN's initial frame capacity through
// physical join and any lifecycle cleanup registered by the receiving role
// composition. Both return exactly once after the pair has joined.
type joinProfile struct {
	initial  *pairing.InitialCapacity
	cleanups []func() error
}

func (p *joinProfile) drain() []func() error {
	cleanup := p.cleanups
	p.cleanups = nil
	return cleanup
}

// prepareJoinAdmission reserves the initial class-2 frame capacity before the
// receiver reads or spends any Admission token for this channel.
func prepareJoinAdmission(ctx context.Context, h ardp.Hello, capacity *admissionRetirement) error {
	if h.Purpose != ardp.PurposeDataJoin {
		return nil
	}
	if capacity == nil || capacity.joinQueues == nil {
		return errors.New("route JOIN initial capacity unavailable")
	}
	if err := admissionWaitErr(ctx); err != nil {
		return err
	}
	if capacity.joinProfile.initial != nil {
		return errors.New("route JOIN initial capacity already held")
	}
	initial, err := pairing.ReserveInitialCapacity(capacity.joinQueues, admission.ForwardClass.ByteLimit())
	if err != nil {
		return err
	}
	capacity.joinProfile.initial = initial
	return nil
}

func releaseJoinAdmission(capacity *admissionRetirement) error {
	if capacity == nil || capacity.joinProfile.initial == nil {
		return nil
	}
	return capacity.joinProfile.initial.ReleaseJoined()
}

// JoinCapacity exposes the exact pre-admitted Route capacity to the receiving
// Node composition. It carries no admission or token right itself.
func (c Channel) JoinCapacity() *pairing.InitialCapacity {
	if c.capacity == nil {
		return nil
	}
	return c.capacity.joinProfile.initial
}

// HoldJoinLifecycle registers one role-composition cleanup for this exact
// admitted channel. It runs after the pair and its original returns join.
func (c Channel) HoldJoinLifecycle(cleanup func() error) error {
	if c.capacity == nil || cleanup == nil || c.Hello.Purpose != ardp.PurposeDataJoin {
		return errors.New("route JOIN lifecycle capacity unavailable")
	}
	c.capacity.mu.Lock()
	defer c.capacity.mu.Unlock()
	c.capacity.joinProfile.cleanups = append(c.capacity.joinProfile.cleanups, cleanup)
	return nil
}

// retainJoinRoleStream bounds the accepted role TLS writer so one JOIN piece
// fits the enclosing S BYTES limit at Interior and Entry.
func retainJoinRoleStream(secured *tls.Conn) (net.Conn, error) {
	return transport.RetainBoundedTLS(secured, framing.JoinPieceBytes)
}

func (r *Receiver) serveJoin(ctx context.Context, conn net.Conn, h ardp.Hello, limit uint64, check func() error, capacity *admissionRetirement, interruptIO func() error, refill pairing.Refill) error {
	if capacity == nil || capacity.joinProfile.initial == nil {
		return errors.New("route JOIN initial capacity unavailable")
	}
	_, err := r.joins.ServeLimited(ctx, conn, h, limit, check, capacity.joinProfile.initial, interruptIO, refill)
	return err
}
