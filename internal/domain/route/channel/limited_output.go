//go:build join_limits

package channel

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"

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
		raw, selected, err := h.selectLimited()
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
		if context.Cause(h.ctx) != nil {
			h.cover.Seal()
		}
		sealed := h.cover.ledger.sealed
		tok := h.control
		h.control = JoinControlToken{}
		if out.Unstarted() {
			h.used -= n
			if kind == ardp.KindBytes {
				h.cover.Position[0] -= n
			} else {
				h.cover.Protected += n
				if !sealed {
					h.cover.Abort(tok)
				}
			}
		} else if out.Err() == nil && err == nil && !sealed {
			// Only physical completion exposes the obligation to causal
			// retirement. A started failure or later result keeps it.
			h.cover.Complete(tok, h.limit-h.used)
		}
		if out.PhysicalFailure() != nil {
			h.err = errors.Join(h.err, out.PhysicalFailure())
			h.physicalErr = errors.Join(h.physicalErr, out.PhysicalFailure())
		}
		if kind == ardp.KindAdmit && err == nil {
			err = h.refillLive()
		}
		// A graceful seal retains the selected ADMIT tail and local
		// CLOSE. It never reopens causal reuse or admits more payload.
		tail := h.sealed && (kind == ardp.KindAdmit || kind == ardp.KindClose)
		if err == nil && h.ctx.Err() == nil && !h.exhausted && (!sealed || tail) {
			h.completeLimited(kind, int(n)-ardp.HeaderSize, selected)
			h.wakeOutputLocked()
		} else {
			h.cover.Seal()
		}
		if h.writingClose {
			h.writingClose = false
			if h.peerClosed && h.peerStatus == 0 && err == nil && out.PhysicalFailure() == nil {
				h.cancel(io.EOF)
			}
		}
		if out.Err() != nil || out.PhysicalFailure() != nil || h.ctx.Err() != nil {
			h.cover.Seal()
		}
		h.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

func (h *LimitedJoin) completeLimited(kind uint8, n int, w *limitWrite) {
	switch kind {
	case ardp.KindAdmit:
		if h.refill.phase == refillCrossed {
			h.installRefill()
			if h.refill.terminal != nil {
				h.cover.Seal()
				h.cancel(h.refill.terminal)
			}
		} else {
			h.refill.phase = refillAwaiting
		}
		return
	case ardp.KindBytes:
		h.requested = false
		// Another complete emitted frame ends this demand round.
		h.cover.ObserveOutputBytes(h.limit - h.used)
		if w == nil || h.pending != w || w.aborted {
			return
		}
		w.n += n
		if w.n < len(w.body) {
			return
		}
	case ardp.KindEOF:
		if w == nil || h.pending != w || w.aborted {
			return
		}
		h.sendEOF = true
	case ardp.KindClose:
		if w == nil || h.pending != w || w.aborted {
			return
		}
		h.closing = true
	default:
		return
	}
	w.finish()
	h.pending = nil
}

func (h *LimitedJoin) selectLimited() ([]byte, *limitWrite, error) {
	if err := context.Cause(h.ctx); err != nil {
		h.cover.Seal()
		return nil, nil, err
	}
	if h.closing {
		return nil, nil, nil
	}
	raw, selected, err := h.nextLimited()
	if errors.Is(err, ErrJoinCapacity) {
		h.exhausted, h.closing = true, true
		if w := h.pending; w != nil {
			w.aborted, w.err = true, errors.Join(ErrJoinCapacity, h.refill.shortage)
			w.finish()
			h.pending = nil
		}
		raw, err = ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{2}})
		selected = nil
	}
	if err != nil || raw == nil {
		return nil, nil, err
	}
	n := uint64(len(raw))
	if n > h.limit-h.used {
		return nil, nil, ErrJoinCapacity
	}
	var tok JoinControlToken
	if raw[6] == ardp.KindBytes {
		h.cover.Position[0] += n
	} else {
		switch raw[6] {
		case ardp.KindJoinOffer:
			send, receive := binary.BigEndian.Uint64(raw[16:]), binary.BigEndian.Uint64(raw[24:])
			tok, err = h.cover.Control(raw[6], n, true, h.offerFrom[0], h.offerFrom[1], send, receive)
		case ardp.KindJoinDemand:
			tok, err = h.cover.Control(raw[6], n, true, h.cover.Position[0])
		case ardp.KindJoinGrant:
			end := binary.BigEndian.Uint64(raw[16:])
			tok, err = h.cover.Control(raw[6], n, true, h.grant, end)
		default:
			_, err = h.cover.Control(raw[6], n, true)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	h.control = tok
	h.used += n
	if raw[6] == ardp.KindBytes {
		h.prepareRefill()
	}
	return raw, selected, nil
}

func (h *LimitedJoin) nextLimited() ([]byte, *limitWrite, error) {
	w := h.pending
	if h.sealed {
		// Only this writer can return an external ticket after any
		// selected physical frame has finished.
		if w == nil {
			return nil, nil, nil
		}
		if !w.internal {
			w.aborted, w.err = true, net.ErrClosed
			w.finish()
			h.pending = nil
			return nil, nil, nil
		}
		return h.selectClose(w)
	}
	if w != nil && w.kind == ardp.KindBytes {
		h.prepareRefill()
	}
	if h.refill.ready != nil {
		raw, err := h.selectRefill()
		return raw, nil, err
	}
	left := h.grant - h.cover.Position[0]
	blocked := w != nil && w.kind == ardp.KindBytes && left < joinMinimum
	for i, need := range [2]bool{blocked, h.received} {
		if (i == 0 && h.sendEOF) || (i == 1 && h.receiveEOF) {
			continue
		}
		if err := h.restore(i, need && h.refill.phase == refillIdle && !h.refill.parentPending); err != nil {
			if blocked && !h.requested {
				h.requested = true
				return ardp.JoinFeedback(ardp.KindJoinDemand), nil, nil
			}
			return nil, nil, err
		}
	}
	if h.offered != h.cover.End {
		h.offerFrom = h.offered
		h.offered = h.cover.End
		return ardp.JoinFeedback(ardp.KindJoinOffer, h.offered[0], h.offered[1]), nil, nil
	}
	if w == nil {
		return nil, nil, nil
	}
	if w.kind == ardp.KindClose {
		return h.selectClose(w)
	}
	if w.kind != ardp.KindBytes {
		raw, err := ardp.EncodeFrame(ardp.Frame{Kind: w.kind, Lane: 1})
		return raw, w, err
	}
	if blocked {
		if h.requested {
			return nil, nil, nil
		}
		h.requested = true
		return ardp.JoinFeedback(ardp.KindJoinDemand), nil, nil
	}
	n := min(len(w.body)-w.n, ardp.MaximumJoinBytes, int(left)-ardp.HeaderSize)
	// Land on the offer boundary when a complete frame fits. Overshooting
	// it leaves less than half a window in the original grant, so the
	// next offer can end up waiting for the previous grant to arrive.
	if remaining := h.cover.Remaining(0); remaining >= joinRefresh+joinMinimum {
		n = min(n, int(remaining-joinRefresh)-ardp.HeaderSize)
	}
	body := w.body[w.n : w.n+n]
	if h.parents == nil {
		raw, err := ardp.EncodeJoinFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body})
		return raw, w, err
	}
	raw := h.parents.nested.output[:ardp.HeaderSize+n]
	copy(raw[ardp.HeaderSize:], body)
	return raw, w, ardp.EncodeBytesInPlace(raw, 1, true)
}

func (h *LimitedJoin) selectClose(w *limitWrite) ([]byte, *limitWrite, error) {
	if h.refill.phase != refillIdle {
		return nil, nil, nil
	}
	raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{0}})
	return raw, w, err
}
