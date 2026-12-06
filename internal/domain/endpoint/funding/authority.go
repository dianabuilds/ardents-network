package funding

import (
	"context"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
)

// Authority borrows the original live Network observation and the caller's
// presentation guard. It owns no State lease and grants no cached authority.
type Authority struct {
	current      func(context.Context) (network.RuntimeView, error)
	witness      func() (state.RuntimeWitness, error)
	presentation func(stock.Presentation) error
	observer     *prefix.NetworkObserver
}

// Observe binds existing live owner operations. The caller retains and joins
// that owner after every funding/Route borrower; no Close is transferred here.
func Observe(current func() (network.RuntimeView, error), witness func() (state.RuntimeWitness, error), presentation func(stock.Presentation) error) Authority {
	var observe func(context.Context) (network.RuntimeView, error)
	if current != nil {
		observe = func(context.Context) (network.RuntimeView, error) { return current() }
	}
	return ObserveContext(observe, witness, presentation)
}

// ObserveContext binds a live observer whose waiting lifetime belongs to its caller.
func ObserveContext(current func(context.Context) (network.RuntimeView, error), witness func() (state.RuntimeWitness, error), presentation func(stock.Presentation) error) Authority {
	a := Authority{current: current, witness: witness, presentation: presentation}
	a.observer = prefix.NewNetworkObserver(a.Current)
	return a
}
