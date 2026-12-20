//go:build join_limits

package channel

import (
	"context"
	"errors"
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// No output turn or timer survives an empty selection. The same lock
// protects demand, grants and the coalesced wakeup from the reader.
func (h *LimitedJoin) writeLimited() error {
	for {
		select {
		case <-h.ctx.Done():
			return context.Cause(h.ctx)
		case <-h.wake:
		}
		if err := h.current(); err != nil {
			return err
		}
		h.mu.Lock()
		raw, err := h.selectLimited()
		h.mu.Unlock()
		if err != nil {
			return err
		}
		if raw == nil {
			continue
		}
		out := h.output(raw)
		kind, n := raw[6], uint64(len(raw))
		clear(raw)
		err = errors.Join(out.Err(), h.current())
		h.mu.Lock()
		if out.Unstarted() {
			h.used -= n
			if kind == ardp.KindBytes {
				h.cover.Position[0] -= n
			} else {
				h.cover.Protected += n
			}
		}
		if out.PhysicalFailure() != nil {
			h.err = errors.Join(h.err, out.PhysicalFailure())
		}
		if kind == ardp.KindAdmit && err == nil {
			err = h.refillLive()
		}
		if err == nil && h.ctx.Err() == nil && !h.exhausted {
			h.completeLimited(kind, int(n)-ardp.HeaderSize)
			h.signal()
		}
		h.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

func (h *LimitedJoin) completeLimited(kind uint8, n int) {
	switch kind {
	case ardp.KindAdmit:
		switch h.refill.phase {
		case refillClosing:
			h.installRefill()
			h.cancel(io.EOF)
		case refillCrossed:
			h.installRefill()
		default:
			h.refill.phase = refillAwaiting
		}
		return
	case ardp.KindBytes:
		h.requested = false
		h.pending.n += n
		if h.pending.n < len(h.pending.body) {
			return
		}
	case ardp.KindEOF:
		h.sendEOF = true
	case ardp.KindClose:
		h.closing = true
	default:
		return
	}
	close(h.pending.done)
	h.pending = nil
}

func (h *LimitedJoin) selectLimited() ([]byte, error) {
	if err := context.Cause(h.ctx); err != nil {
		return nil, err
	}
	if h.closing {
		return nil, nil
	}
	raw, err := h.nextLimited()
	if errors.Is(err, ErrJoinCapacity) {
		h.exhausted, h.closing = true, true
		raw, err = ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{2}})
	}
	if err != nil || raw == nil {
		return nil, err
	}
	n := uint64(len(raw))
	if n > h.limit-h.used {
		return nil, ErrJoinCapacity
	}
	if raw[6] == ardp.KindBytes {
		h.cover.Position[0] += n
	} else if err = h.cover.Control(raw[6], n, true); err != nil {
		return nil, err
	}
	h.used += n
	if raw[6] == ardp.KindBytes {
		h.prepareRefill()
	}
	return raw, nil
}

func (h *LimitedJoin) nextLimited() ([]byte, error) {
	w := h.pending
	if w != nil && w.kind == ardp.KindBytes {
		h.prepareRefill()
	}
	if h.refill.ready != nil {
		return h.selectRefill()
	}
	left := h.grant - h.cover.Position[0]
	blocked := w != nil && w.kind == ardp.KindBytes && left < joinMinimum
	for i, need := range [2]bool{blocked, h.received} {
		if (i == 0 && h.sendEOF) || (i == 1 && h.receiveEOF) {
			continue
		}
		if err := h.restore(i, need && h.refill.phase == refillIdle); err != nil {
			if blocked && !h.requested {
				h.requested = true
				return ardp.JoinFeedback(ardp.KindJoinDemand), nil
			}
			return nil, err
		}
	}
	if h.offered != h.cover.End {
		h.offered = h.cover.End
		return ardp.JoinFeedback(ardp.KindJoinOffer, h.offered[0], h.offered[1]), nil
	}
	if w == nil {
		return nil, nil
	}
	if w.kind == ardp.KindClose && h.refill.phase != refillIdle {
		return nil, nil
	}
	if w.kind != ardp.KindBytes {
		f := ardp.Frame{Kind: w.kind, Lane: 1}
		if f.Kind == ardp.KindClose {
			f.Body = []byte{0}
		}
		return ardp.EncodeFrame(f)
	}
	if blocked {
		if h.requested {
			return nil, nil
		}
		h.requested = true
		return ardp.JoinFeedback(ardp.KindJoinDemand), nil
	}
	n := min(len(w.body)-w.n, ardp.MaximumJoinBytes, int(left)-ardp.HeaderSize)
	body := w.body[w.n : w.n+n]
	if h.parents == nil {
		return ardp.EncodeJoinFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body})
	}
	raw := h.parents.nested.output[:ardp.HeaderSize+n]
	copy(raw[ardp.HeaderSize:], body)
	return raw, ardp.EncodeBytesInPlace(raw, 1, true)
}
