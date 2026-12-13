package prefix

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

// openRoleLane opens one lower lane on the original Interior Session,
// addressed to the exact recipient duty, then arms the setup interruption
// that closes only that lane when ctx ends. The caller retains the lane and
// that interruption; neither supplies role authority.
func (p *Prefix) openRoleLane(ctx, caller context.Context, recipient network.RetainedDuty, purpose ardp.Purpose, end time.Time) (*framing.Lane, prefixSetupInterruption, error) {
	lane, err := p.interior.Open(ctx, caller, ardp.EncodeOpen(ardp.Open{RecipientNodeID: recipient.NodeID, RecipientDutyGeneration: recipient.RecordGeneration, Purpose: uint8(purpose), Deadline: end}, false))
	if err != nil {
		return nil, prefixSetupInterruption{}, err
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		_ = lane.CloseInterrupted(context.Cause(ctx))
	})
	return lane, prefixSetupInterruption{stop: stop, done: done}, nil
}

// presentRoleLane authenticates the lane against the freshly observed member
// key, retains its connection and presents the role HELLO. setup bounds the
// handshake and the retained connection; end bounds the HELLO. A connection is
// returned only once it has been retained, including after a later failure, so
// its owner closes it on every path.
func (p *Prefix) presentRoleLane(ctx, caller context.Context, lane *framing.Lane, authority role.Authority, member network.Member, purpose ardp.Purpose, end, setup, first time.Time, bootstrap bool, presenter ...role.Presentation) (net.Conn, ardp.Hello, error) {
	open := roletls.OpenRole
	if purpose == ardp.PurposeDataJoin {
		open = roletls.OpenJoinRole
	}
	secured, err := open(ctx, lane, member.PublicKey, framing.MinDeadline(setup, time.Now().Add(10*time.Second)))
	if err != nil {
		return nil, ardp.Hello{}, err
	}
	conn := transport.Retain(secured)
	if err := conn.SetDeadline(setup); err != nil {
		return conn, ardp.Hello{}, err
	}
	hello, err := authority.FreshHello(end, purpose, false)
	if err != nil {
		return conn, ardp.Hello{}, err
	}
	if !first.IsZero() {
		if purpose != ardp.PurposeDataJoin || !first.Before(end) || setup.After(first) || p.config.PresentTransfer == nil || p.config.ForwardInterval != 0 {
			return conn, ardp.Hello{}, errors.New("invalid initial JOIN payment")
		}
		hello.FirstUntil = first
	} else if purpose == ardp.PurposeDataJoin && p.config.ForwardInterval != 0 {
		paid := framing.MinDeadline(p.entry.PaidUntil(), p.interior.PaidUntil())
		if paid.Before(end) {
			hello.FirstUntil = paid
		}
		if setup.After(hello.InitialEnd()) {
			return conn, ardp.Hello{}, errors.New("JOIN setup exceeds paid parents")
		}
	}
	present := p.config.Present
	if len(presenter) == 1 && presenter[0] != nil {
		present = presenter[0]
	}
	return conn, hello, presentPrefixRole(ctx, caller, conn, authority, hello, present, bootstrap)
}
