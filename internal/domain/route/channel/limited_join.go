//go:build join_limits

package channel

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

const (
	limitedAdmission = 3*ardp.HeaderSize + 209 + 355 + 5
	limitedSetup     = limitedAdmission + 2*ardp.HeaderSize + 4096 + 16384
)

// LimitedJoin owns one already admitted local leg. A single reader
// delivers at most one validated frame synchronously. The writer borrows
// caller ciphertext only until Write returns. Neither stores a replay copy.
type LimitedJoin struct {
	conn                net.Conn
	parents             *JoinReservation
	ctx                 context.Context
	cancel              context.CancelCauseFunc
	check               func() error
	reader              *io.PipeReader
	delivery            *io.PipeWriter
	done, wake          chan struct{}
	writeMu, mu         sync.Mutex
	workers             sync.WaitGroup
	refill              limitedRefill
	cover               JoinCover
	control             JoinControlToken
	offerFrom           [2]uint64
	limit, used, grant  uint64
	offered             [2]uint64
	requested, received bool
	sendEOF, receiveEOF bool
	closing, exhausted  bool
	pending             *limitWrite
	err                 error
}

type limitWrite struct {
	kind uint8
	body []byte
	n    int
	done chan struct{}
}

// OpenLimitedJoin performs the initial exchange on this same admitted
// stream. After the local checks it owns conn through physical termination.
// A nested stream transfers its original covered parent binding to this holder.
func OpenLimitedJoin(ctx context.Context, conn net.Conn, req ardp.JoinRequest, end time.Time, limit uint64, check func() error, q *Budget, present LimitedPresentation) (*LimitedJoin, error) {
	if ctx == nil || conn == nil || check == nil || req.Deadline.After(end) || limit > 32<<20 ||
		limit < limitedSetup+2*joinWindow+joinControl+paidControlReserve {
		return nil, ErrJoinCapacity
	}
	body, err := ardp.EncodeInitialJoinRequest(req)
	if err != nil {
		return nil, err
	}
	defer clear(body)
	setup := MinDeadline(req.Deadline, time.Now().Add(30*time.Second))
	life, stop := context.WithDeadline(ctx, end)
	h := &LimitedJoin{conn: conn, limit: limit, used: limitedAdmission, check: check, grant: joinWindow,
		done: make(chan struct{}), wake: make(chan struct{}, 1), offered: [2]uint64{joinWindow, joinWindow}}
	h.refill.present = present
	h.cover = JoinCover{End: h.offered, Protected: paidControlReserve + joinControl - limitedSetup}
	h.ctx, h.cancel = context.WithCancelCause(life)
	release, err := h.takeStream(q, end)
	if err != nil {
		h.stop(err)
		stop()
		return nil, err
	}
	h.mu.Lock()
	h.cover.nested = h.parents
	h.mu.Unlock()
	h.reader, h.delivery = io.Pipe()
	context.AfterFunc(h.ctx, h.seal)
	h.workers.Add(1)
	go func() {
		<-h.ctx.Done()
		cause := context.Cause(h.ctx)
		h.seal()
		_ = h.delivery.CloseWithError(cause)
		if h.parents != nil {
			h.parents.Release()
		}
		physical := h.conn.Close()
		h.workers.Wait()
		h.err = errors.Join(h.err, cause, physical)
		if h.exhausted {
			h.err = errors.Join(h.err, ErrJoinCapacity, h.refill.shortage)
		}
		// An interrupted ADMIT cannot commit, but its physical failure
		// or cancellation does not erase verified peer exhaustion.
		if h.refill.terminal == ErrJoinCapacity && !errors.Is(h.err, ErrJoinCapacity) {
			h.err = errors.Join(h.err, ErrJoinCapacity)
		}
		h.mu.Lock()
		clear(h.refill.ready)
		h.refill = limitedRefill{}
		h.cover.Seal()
		h.control = JoinControlToken{}
		h.cover = JoinCover{}
		h.pending = nil
		h.mu.Unlock()
		stop()
		release()
		close(h.done)
	}()
	err = h.exchange(body, req.Nonce, setup, end)
	if err != nil {
		h.stop(err)
		h.workers.Done()
		<-h.done
		return nil, h.err
	}
	h.workers.Go(func() {
		if err := h.readLimited(); err != nil {
			h.stop(err)
		}
	})
	h.workers.Go(func() { h.stop(h.writeLimited()) })
	h.workers.Done()
	return h, nil
}

func (h *LimitedJoin) current() error {
	if err := context.Cause(h.ctx); err != nil {
		return err
	}
	if err := h.check(); err != nil {
		return err
	}
	if end, ok := h.ctx.Deadline(); ok && !time.Now().Before(end) {
		return context.DeadlineExceeded
	}
	return context.Cause(h.ctx)
}

func (h *LimitedJoin) exchange(body []byte, nonce [32]byte, setup, end time.Time) error {
	if err := h.conn.SetDeadline(setup); err != nil {
		return err
	}
	if err := h.current(); err != nil {
		return err
	}
	if !time.Now().Before(setup) {
		return context.DeadlineExceeded
	}
	raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindOperation, Lane: 1, Body: body})
	if err != nil {
		return err
	}
	out := h.output(raw)
	clear(raw)
	if !out.Unstarted() {
		h.used += uint64(ardp.HeaderSize + len(body))
	}
	if err := out.Err(); err != nil {
		return err
	}
	if err := h.current(); err != nil {
		return err
	}
	f, err := ardp.ReadFrame(h.conn)
	if err != nil {
		return err
	}
	if h.parents != nil {
		if err := h.parents.settleLimitedInput(f.Kind, uint64(ardp.HeaderSize+len(f.Body)), 0); err != nil {
			return err
		}
	}
	h.used += uint64(ardp.HeaderSize + len(f.Body))
	if err := ardp.CheckInitialJoinResult(f, nonce); err != nil {
		return err
	}
	if err := h.current(); err != nil {
		return err
	}
	if !time.Now().Before(setup) {
		return context.DeadlineExceeded
	}
	return h.conn.SetDeadline(end)
}

// Wait returns the cumulative debit only after all workers and Close join.
func (h *LimitedJoin) Wait() (uint64, error) { <-h.done; return h.used, h.err }

// FeedbackSnapshot returns this holder's current bounded control state.
func (h *LimitedJoin) FeedbackSnapshot() JoinFeedbackSnapshot {
	if h == nil {
		return JoinFeedbackSnapshot{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cover.FeedbackSnapshot(h.limit - h.used)
}

// Close cancels both halves and joins their original resources.
func (h *LimitedJoin) Close() error {
	h.stop(net.ErrClosed)
	_, err := h.Wait()
	return err
}

// seal synchronously closes causal reuse under the account lock.
func (h *LimitedJoin) seal() {
	h.mu.Lock()
	h.cover.Seal()
	h.mu.Unlock()
}

// stop seals before cancellation, so no late completion can release work.
func (h *LimitedJoin) stop(cause error) {
	h.mu.Lock()
	h.cover.Seal()
	h.cancel(cause)
	h.mu.Unlock()
}

func (h *LimitedJoin) Read(b []byte) (int, error) { return h.reader.Read(b) }
func (h *LimitedJoin) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	return h.submit(ardp.KindBytes, b)
}

// CloseWrite closes one direction in order, leaving the reader live.
func (h *LimitedJoin) CloseWrite() error {
	_, err := h.submit(ardp.KindEOF, nil)
	return err
}

// Finish requests explicit terminal closure after both EOFs.
func (h *LimitedJoin) Finish() error {
	_, err := h.submit(ardp.KindClose, nil)
	return err
}

func (h *LimitedJoin) submit(kind uint8, b []byte) (int, error) {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	h.mu.Lock()
	if err := context.Cause(h.ctx); err != nil {
		h.mu.Unlock()
		return 0, err
	}
	if h.closing || (kind == ardp.KindClose && !(h.sendEOF && h.receiveEOF)) || (kind != ardp.KindClose && h.sendEOF) {
		h.mu.Unlock()
		return 0, net.ErrClosed
	}
	w := &limitWrite{kind: kind, body: b, done: make(chan struct{})}
	h.pending = w
	var tail time.Time
	if kind == ardp.KindClose {
		tail = h.sealRefill()
	}
	h.signal()
	h.mu.Unlock()
	if !tail.IsZero() {
		timer := time.NewTimer(time.Until(tail))
		defer timer.Stop()
		select {
		case <-timer.C:
			h.mu.Lock()
			if h.refill.phase != refillIdle {
				h.cover.Seal()
				h.cancel(context.DeadlineExceeded)
			}
			h.mu.Unlock()
		case <-w.done:
			return w.n, nil
		case <-h.done:
			return w.n, h.err
		}
	}
	select {
	case <-w.done:
		return w.n, nil
	case <-h.done:
		return w.n, h.err
	}
}

func (h *LimitedJoin) signal() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *LimitedJoin) remaining() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.receiveEOF || h.ctx.Err() != nil {
		return 0
	}
	return h.offered[1] - h.cover.Position[1]
}

// A nil result means acceptClose already handled the verified terminal.
// The reader must neither read past CLOSE nor cancel a pending writer.
func (h *LimitedJoin) readLimited() error {
	var buf []byte
	if h.parents != nil {
		buf = h.parents.nested.input
	} else {
		buf = make([]byte, ardp.HeaderSize+ardp.MaximumJoinBytes)
	}
	defer clear(buf)
	for {
		raw, err := ardp.ReadLimitedJoin(h.conn, buf, true, h.remaining, h.awaitingAccept)
		if err != nil {
			if err == io.EOF {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		if err = h.current(); err != nil {
			return err
		}
		h.mu.Lock()
		err = h.accept(raw)
		h.mu.Unlock()
		if err != nil || raw[6] == ardp.KindClose {
			return err
		}
		switch raw[6] {
		case ardp.KindBytes:
			if _, err = h.delivery.Write(raw[ardp.HeaderSize:]); err != nil {
				return err
			}
		case ardp.KindEOF:
			_ = h.delivery.Close()
		}
	}
}

func (h *LimitedJoin) accept(raw []byte) error {
	if err := context.Cause(h.ctx); err != nil {
		h.cover.Seal()
		return err
	}
	n := uint64(len(raw))
	if n > h.limit-h.used {
		return ErrJoinCapacity
	}
	if h.parents != nil {
		if err := h.parents.settleLimitedInput(raw[6], n, h.cover.Remaining(1)); err != nil {
			return err
		}
	}
	var tok JoinControlToken
	var err error
	if raw[6] != ardp.KindBytes {
		switch raw[6] {
		case ardp.KindJoinGrant:
			tok, err = h.cover.Control(raw[6], n, false, binary.BigEndian.Uint64(raw[ardp.HeaderSize:]))
		case ardp.KindJoinDemand:
			tok, err = h.cover.Control(raw[6], n, false, h.cover.Position[1])
		default:
			_, err = h.cover.Control(raw[6], n, false)
		}
		if err != nil {
			return err
		}
	}
	h.used += n
	switch raw[6] {
	case ardp.KindBytes:
		h.cover.Position[1] += n
		h.received = false
		h.prepareRefill()
		// A complete validated ingress frame passes previous offered
		// receive ends and ends the current relayed demand round.
		h.cover.ObserveInputBytes(h.limit - h.used)
	case ardp.KindAccept:
		return h.acceptRefill(raw)
	case ardp.KindJoinGrant:
		end := binary.BigEndian.Uint64(raw[ardp.HeaderSize:])
		if end < joinWindow || end > h.offered[0] {
			return errJoinFrame
		}
		old := h.grant
		h.grant = max(h.grant, end)
		h.cover.AcceptGrantInput(tok, old, end, h.limit-h.used)
	case ardp.KindJoinDemand:
		if h.receiveEOF {
			return errJoinFrame
		}
		newRound := !h.received
		h.received = true
		h.cover.ObserveDemandInput(tok, newRound, h.limit-h.used)
	case ardp.KindClose:
		h.acceptClose(raw[ardp.HeaderSize])
		return nil
	case ardp.KindEOF:
		if h.receiveEOF {
			return errJoinFrame
		}
		h.receiveEOF = true
	}
	h.signal()
	return nil
}

// Seal unselected preparation for every verified CLOSE. Record the peer
// outcome under the same lock before a returning owner can cancel the
// channel with its own error. The worker still retains that error for Wait.
func (h *LimitedJoin) acceptClose(status byte) {
	h.closing = true
	h.stopPreparation()
	var cause error
	switch status {
	case 0:
		cause = io.EOF
	case 2:
		cause = ErrJoinCapacity
	default:
		h.cover.Seal()
		h.cancel(errJoinFrame)
		return
	}
	switch h.refill.phase {
	case refillIdle:
		h.cover.Seal()
		h.cancel(cause)
	case refillCrossed:
		// ACCEPT is verified. Only the original writer can commit
		// the increment before reporting this peer outcome.
		h.refill.terminal = cause
	default:
		h.cover.Seal()
		h.cancel(errJoinFrame)
	}
}
