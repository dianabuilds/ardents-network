//go:build linux || darwin

package reader

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/endpointstream"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/connection"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/publication"
)

// Line restricts one Reader request to the original transport generation.
type Line = connection.TerminalBarrier

// Reader uses the Endpoint's original qualified local runtime and
// already imported Stock. The live Network observer belongs to the
// constructing installed participant; it is never supplied by an Application.
type Reader struct {
	local     *executionruntime.Owner
	principal [32]byte
	networkID [32]byte
	plan      funding.Plan
	authority funding.Authority
	holder    *stock.Owner
	check     func() error
	route     *funding.Parents
	replay    connection.ReplayBudget
	memory    connection.MemoryOwner
	line      connection.TerminalBarrier
	finish    func(error)
	claimed   atomic.Bool
}

func (owner *Reader) Open(ctx context.Context, request endpointstream.Request) (_ endpointstream.Stream, result error) {
	if ctx == nil || owner == nil || owner.local == nil || owner.holder == nil || owner.check == nil || !owner.authority.Available() || request.Destination != endpointstream.TargetLink {
		return nil, endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.ServiceUnavailable})
	}
	if err := errors.Join(ctx.Err(), owner.check()); err != nil {
		return nil, err
	}
	if networkID, _, err := publication.ParseTargetLink(request.Value); err != nil || networkID != owner.networkID {
		// Match the existing generic AAI4 setup refusal.
		return nil, endpointstream.Refuse(endpointstream.Outcome{
			Class: endpointstream.ServiceUnavailable, Reason: "Endpoint could not open the selected Target Link",
		})
	}
	if owner.line != nil {
		if !owner.claimLine() {
			return nil, endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.ServiceUnavailable})
		}
		defer func() {
			if result != nil {
				owner.finish(result)
			}
		}()
	}
	view, err := owner.authority.CurrentContext(ctx)
	if err != nil {
		return nil, err
	}
	plan := owner.plan
	plan.Deadline = time.Now().Add(admission.ForwardClass.Lifetime()).UTC().Truncate(time.Second)
	if end := view.ProfileBinding().NotAfter; end.Before(plan.Deadline) {
		plan.Deadline = end
	}
	if end, bounded := ctx.Deadline(); bounded && end.Before(plan.Deadline) {
		plan.Deadline = end.UTC().Truncate(time.Second)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var route *readerRoute
	if runtime.GOOS == "linux" && owner.route != nil {
		// The native participant already retains Entry and Hosting. Claim
		// its local Interior before activating a worker for this request.
		setup, cancel := context.WithTimeout(ctx, endpointstream.ReaderTimeout)
		route, err = openReaderRoute(setup, plan, owner.authority, owner.route)
		cancel()
		if err != nil {
			return nil, err
		}
	}
	read, err := beginRead(ctx, owner.local, owner.principal)
	if err != nil {
		return nil, errors.Join(err, ctx.Err(), route.close())
	}
	authority := owner.authority
	originalCurrent := authority.CurrentContext
	current := func() (network.RuntimeView, error) {
		if err := errors.Join(ctx.Err(), read.check()); err != nil {
			return network.RuntimeView{}, err
		}
		view, err := originalCurrent(ctx)
		return view, errors.Join(err, ctx.Err(), read.check())
	}
	authority = funding.Observe(current, authority.Witness, authority.Presentation)
	pending, err := read.prepare(plan, authority, owner.holder, request.Value, owner.route, route, &owner.replay, &owner.memory, owner.line)
	if err != nil {
		switch {
		case errors.Is(err, funding.ErrSourceBootstrapUnavailable):
			return nil, readerCapacityRefusal(err, endpointstream.ReaderSourceBootstrapUnavailable)
		case errors.Is(err, admission.ErrForwardIssuanceExhausted):
			return nil, readerCapacityRefusal(err, endpointstream.ReaderForwardExhausted)
		default:
			return nil, err
		}
	}
	if err := errors.Join(ctx.Err(), owner.check(), read.check()); err != nil {
		return nil, errors.Join(err, pending.close())
	}
	stream := newByteStreamResult(ctx, owner.check, pending)
	if owner.line != nil {
		stream.finish = owner.finish
	}
	return stream, nil
}

func readerCapacityRefusal(cause error, reason string) error {
	return errors.Join(endpointstream.Refuse(endpointstream.Outcome{Class: endpointstream.CapacityUnavailable, Reason: reason}), cause)
}

// Config binds one original participant's retained owners. Reader borrows them;
// the participant closes Stock, Network, Execution and Parents after requests join.
type Config struct {
	Line      connection.TerminalBarrier
	Finish    func(error)
	Local     *executionruntime.Owner
	Principal [32]byte

	// NetworkID is the validated configuration of the same retained State as Authority.
	NetworkID [32]byte
	Plan      funding.Plan
	Authority funding.Authority
	Holder    *stock.Owner
	Check     func() error
	Parents   *funding.Parents
}

// New binds the participant. Every Open independently rechecks its original
// admission. A request that can take its local Interior qualifies a Reader
// worker before opening its Source.
func New(c Config) *Reader {
	return &Reader{line: c.Line, finish: c.Finish, local: c.Local, principal: c.Principal, networkID: c.NetworkID, plan: c.Plan,
		authority: c.Authority, holder: c.Holder, check: c.Check, route: c.Parents}
}

// claimLine is irreversible even when setup or delivery subsequently fails.
func (owner *Reader) claimLine() bool {
	return owner.finish != nil && owner.line != nil && owner.line.Context() != nil && owner.line.Context().Err() == nil && owner.claimed.CompareAndSwap(false, true)
}
