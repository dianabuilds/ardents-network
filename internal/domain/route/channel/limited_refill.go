package channel

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// LimitedPresentation belongs to one already admitted stream. Its owner
// retains the original binding, obtains any required holds and marks before
// returning the token. Only an empty pre-presentation RefillShortage is
// definitive. No Stock, authority or provider adapter is selected here.
type LimitedPresentation func(context.Context) ([]byte, error)

const (
	limitedIncrement = 32 << 20
	limitedAdmit     = ardp.HeaderSize + 355
	limitedAccept    = ardp.HeaderSize + 5
)

type refillPhase uint8

const (
	refillIdle refillPhase = iota
	refillPreparing
	refillSelected
	refillWriting
	refillAwaiting
	refillCrossed
)

// One live prepaid exchange per account, rearmed after a successful
// exchange for future actual work. All transitions use LimitedJoin.mu.
// present supplies a fresh token for each attempt; a definitive shortage
// halts further preparation without retry.
type limitedRefill struct {
	parentPending bool
	deferred      bool
	present       LimitedPresentation
	stop          context.CancelFunc
	tail          time.Time
	phase         refillPhase
	ready         []byte
	shortage      error
	terminal      error // verified CLOSE after ACCEPT, before ADMIT returns
	halted        bool  // terminal seal or definitive shortage: never rearm
}

// ObserveParentFunding runs at start and completion under the original
// acquisition's serialization. This is a wakeup, never an allowance.
// Only a definitive local shortage permits using the smaller extension.
func (h *LimitedJoin) ObserveParentFunding(f ReadFunding) {
	done, err := fundingState(f, false)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sealed || h.closing || h.ctx.Err() != nil {
		return
	}
	if err != nil {
		h.cover.Seal()
		h.cancel(err)
		return
	}
	h.refill.parentPending = done != nil
	if done == nil {
		if h.refill.deferred {
			h.refill.deferred = false
			h.prepareRefill()
		}
		h.signal()
	}
}

// Only actual ciphertext work can enter here. The writer charges at
// selection, so gross already excludes the selected frame exactly once.
func (h *LimitedJoin) prepareRefill() {
	r := &h.refill
	if r.present == nil || r.phase != refillIdle || r.halted ||
		h.limit-h.used >= joinWatermark || h.closing || h.ctx.Err() != nil {
		return
	}
	if r.parentPending {
		r.deferred = true
		return
	}
	ctx, cancel := context.WithCancel(h.ctx)
	r.stop = cancel
	present := r.present
	r.phase = refillPreparing
	h.workers.Go(func() {
		defer cancel()
		if err := h.prepareAdmit(ctx, present); err != nil {
			h.stop(err)
			h.mu.Lock()
			h.err = errors.Join(h.err, err)
			h.mu.Unlock()
		}
	})
}

// Both frames are already inside the original protected allocation. They
// cannot consume the floor, either end or another account's reservation.
func (h *LimitedJoin) refillCovered() bool {
	gross := h.limit - h.used
	return gross > limitedAdmit && gross-limitedAdmit <= limitedIncrement &&
		h.cover.Protected >= paidControlReserve+limitedAdmit+limitedAccept &&
		h.cover.Remaining(0)+h.cover.Remaining(1)+h.cover.Protected <= gross
}

func (h *LimitedJoin) prepareAdmit(ctx context.Context, present LimitedPresentation) error {
	if err := h.current(); err != nil {
		return err
	}
	h.mu.Lock()
	covered := h.refillCovered()
	h.mu.Unlock()
	if !covered {
		return ErrJoinCapacity
	}
	if ctx.Err() != nil {
		return context.Cause(h.ctx)
	}
	token, err := present(ctx)
	defer clear(token)
	live := h.current()
	h.mu.Lock()
	defer h.mu.Unlock()
	if live == nil {
		live = context.Cause(h.ctx)
	}
	short, _ := err.(*RefillShortage)
	shortage := short != nil && short.Cause != nil && len(token) == 0
	if h.refill.phase == refillIdle {
		// Finish or peer CLOSE sealed this preparation. The owner may
		// outlive the reader. Classify its result separately from the
		// channel's terminal cause, even when that cause is already EOF.
		if shortage || len(token) == 0 && OnlyCancellation(err, ctx.Err()) {
			return live
		}
		return errors.Join(err, live)
	}
	if live != nil {
		return errors.Join(err, live)
	}
	if err != nil {
		if !shortage {
			return err
		}
		h.refill.shortage, h.refill.phase, h.refill.halted = err, refillIdle, true
	} else {
		if len(token) != 354 {
			return errJoinFrame
		}
		body := append([]byte{2}, token...)
		defer clear(body)
		h.refill.ready, err = ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindAdmit, Body: body})
		if err != nil {
			return err
		}
	}
	h.signal()
	return nil
}

func (h *LimitedJoin) selectRefill() ([]byte, error) {
	if !h.refillCovered() {
		return nil, ErrJoinCapacity
	}
	h.refill.phase = refillSelected
	raw := h.refill.ready
	h.refill.ready = nil
	return raw, nil
}

// A prepared frame or a wait for lower credit cannot authorize an ACCEPT.
// The single physical writer cannot act on any crossing reply until its
// ADMIT has returned successfully.
func (h *LimitedJoin) writeSelected(raw []byte) FrameOutput {
	if raw[6] == ardp.KindClose {
		h.mu.Lock()
		if err := context.Cause(h.ctx); err != nil {
			h.mu.Unlock()
			return FrameOutput{failure: err, unstarted: true}
		}
		h.writingClose = h.pending != nil && h.pending.internal
		h.mu.Unlock()
	}
	if raw[6] == ardp.KindAdmit {
		h.mu.Lock()
		if err := h.refillLive(); err != nil {
			h.mu.Unlock()
			return FrameOutput{failure: err, unstarted: true}
		}
		h.refill.phase = refillWriting
		h.mu.Unlock()
	}
	return WriteRelayedJoinFrame(h.conn, raw)
}

func (h *LimitedJoin) awaitingAccept() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return (h.refill.phase == refillWriting || h.refill.phase == refillAwaiting) && h.ctx.Err() == nil
}

func (h *LimitedJoin) acceptRefill(raw []byte) error {
	status, window, err := ardp.DecodeAcceptFrame(ardp.Frame{Kind: ardp.KindAccept, Body: raw[ardp.HeaderSize:]})
	if err != nil || status != 0 || window != Window || h.closing {
		return errJoinFrame
	}
	// At the ADMIT position the old balance was a positive remainder of at
	// most 32 MiB. Intervening debits only reduce it; the matching ACCEPT
	// installs one increment only while the resulting balance is at most
	// 64 MiB.
	if h.used > h.limit || h.limit-h.used > limitedIncrement || h.limit > math.MaxUint64-limitedIncrement {
		return errJoinFrame
	}
	if err := h.refillLive(); err != nil {
		return err
	}
	switch h.refill.phase {
	case refillWriting:
		// The peer can read and answer before Write returns. A late
		// physical failure must still prevent installation.
		h.refill.phase = refillCrossed
	case refillAwaiting:
		h.installRefill()
	default:
		return errJoinFrame
	}
	return nil
}

func (h *LimitedJoin) installRefill() {
	// Keep cumulative charges, including the response, and every promise.
	h.limit += limitedIncrement
	if !h.cover.ledger.sealed {
		// Partition the new allowance for the next controls. Keep the
		// completed exchange charged and existing obligations live.
		h.cover.Protected = paidControlReserve + joinControl - limitedSetup - limitedAdmit - limitedAccept
	}
	h.refill.phase = refillIdle
	h.signal()
}

// Both terminal paths can discard preparation up to writer selection.
// The original worker stays in the physical join even after cancellation.
// No new preparation is rearmed after either terminal path.
func (h *LimitedJoin) stopPreparation() {
	r := &h.refill
	r.halted = true
	if r.phase == refillPreparing {
		r.stop()
		clear(r.ready)
		r.ready, r.phase = nil, refillIdle
	}
}

// Only local Finish can wait for a selected ADMIT's acknowledgement.
func (h *LimitedJoin) sealRefill() time.Time {
	h.stopPreparation()
	r := &h.refill
	if r.phase != refillIdle {
		r.tail = time.Now().Add(time.Second)
	}
	return r.tail
}

func (h *LimitedJoin) refillLive() error {
	if err := context.Cause(h.ctx); err != nil {
		return err
	}
	if h.closing && h.refill.terminal == nil {
		return errJoinFrame
	}
	now := time.Now()
	if end, ok := h.ctx.Deadline(); ok && !now.Before(end) || !h.refill.tail.IsZero() && !now.Before(h.refill.tail) {
		return context.DeadlineExceeded
	}
	return nil
}
