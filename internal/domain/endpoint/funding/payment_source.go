package funding

import (
	"context"
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/selection"
)

// The transfer's existing presentation turn serializes acquisition, replacement,
// and issuance. The Endpoint closes this Source after its original transfers join.
type paymentSource struct {
	operation context.Context
	selection *selection.Owner
	flow      *Flow
}

// PresentTransfer is installed only on the funded-traffic path of a paired JOIN.
// New child openings continue through the original selection checks.
func (flow *Flow) PresentTransfer(ctx context.Context, hello ardp.Hello, physical *prefix.Prefix) ([]byte, error) {
	if flow.payment == nil || physical == nil || (hello.Purpose != ardp.PurposeForwarding && hello.Purpose != ardp.PurposeDataJoin) {
		return nil, errors.New("live transfer funding unavailable")
	}
	recipients := [][32]byte{hello.RecipientNodeID}
	var refilling *prefix.Prefix
	if flow.reader && hello.Purpose == ardp.PurposeForwarding {
		refilling = physical
		recipients = append(recipients, hello.RecipientNodeID)
	}
	return flow.presentRequested(ctx, hello, recipients, refilling, false, true)
}

func (p *paymentSource) current(ctx context.Context, original *Flow, view network.RuntimeView, until time.Time) (*Flow, error) {
	if err := errors.Join(p.operation.Err(), ctx.Err()); err != nil {
		return nil, err
	}
	now := view.ObservedAt()
	if err := original.leg.CheckRetainedDuties(view, now); err != nil {
		return nil, err
	}
	if now.Before(original.leg.NotAfter) || !now.Before(until) {
		return nil, errors.New("payment Source selection is not current")
	}
	if p.flow != nil {
		if now.Before(p.flow.plan.Deadline) {
			return p.flow, p.flow.source.Current()
		}
		if err := p.close(); err != nil {
			original.retain(err)
			return nil, err
		}
	}
	plan := original.plan
	plan.ForwardInterval = 0 // The donor carries no live JOIN.
	plan.Deadline = minRouteDeadline(until, view.ProfileBinding().NotAfter, now.Add(admission.ForwardClass.Lifetime())).UTC().Truncate(time.Second)
	if end, ok := p.operation.Deadline(); ok {
		plan.Deadline = minRouteDeadline(plan.Deadline, end.UTC().Truncate(time.Second))
	}
	physical, _, donor, err := openSource(p.operation, ctx, plan, p.selection, original.budget, original.authority, original.holder,
		sourceOpening{controls: 2, payment: true, reader: original.reader}, original.retain)
	if err != nil {
		if physical != nil {
			err = errors.Join(err, physical.Close())
		}
		return nil, err
	}
	p.flow = donor
	return donor, nil
}

// Reuse already funded rights. A missing opening right after scheduled rotation
// uses the existing cold recovery allowance of the same retained enrollment.
func (flow *Flow) preparePaymentOpening(ctx context.Context, preparation *stock.Preparation, controls [][32]byte) error {
	forwards, err := flow.challenges(nil, uint8(admission.ForwardClass), [][32]byte{flow.leg.Entry.NodeID, flow.leg.Interior.NodeID})
	if err != nil {
		return err
	}
	missingForward, err := preparation.Missing(forwards)
	if err != nil {
		return err
	}
	control, err := flow.challenges(nil, uint8(admission.ControlClass), controls)
	if err != nil {
		return err
	}
	missingControl, err := preparation.Missing(control)
	if err != nil || len(missingControl)+len(missingForward) == 0 {
		return err
	}
	recipients := make([][32]byte, 0, len(missingControl))
	for _, challenge := range missingControl {
		recipients = append(recipients, challenge.ReceiverNodeID)
	}
	if len(recipients) == 0 {
		// The second restricted batch funds the first ordinary issuing exchange.
		recipients = append(recipients, flow.issuer)
	}
	need := [3]uint32{uint32(len(recipients)), uint32(len(missingForward)), 0}
	if err := flow.obtain(ctx, preparation, need, true, nil); err != nil {
		return err
	}
	return flow.bootstrap(ctx, preparation, flow.plan.Deadline, recipients, len(missingForward) == 0)
}

func (p *paymentSource) close() error {
	if p.flow == nil {
		return nil
	}
	donor := p.flow
	result := donor.source.Close()
	cleanup, joined := donor.source.CleanupResult()
	if !joined {
		return errors.Join(result, cleanup, errors.New("payment Source did not join"))
	}
	donor.mu.Lock()
	last := donor.lastIssuance
	donor.lastIssuance = sourceIssuance{}
	donor.mu.Unlock()
	last.attempt.Discard()
	p.flow = nil
	return cleanup
}

// ClosePayment joins the payment Prefix before its Endpoint releases Stock,
// selection or Hosting. The caller has joined the original physical borrowers.
func (flow *Flow) ClosePayment() error {
	if flow == nil || flow.payment == nil {
		return nil
	}
	return flow.payment.close()
}
