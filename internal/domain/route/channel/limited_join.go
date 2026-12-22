//go:build join_limits

package channel

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

const (
	limitedAdmission = 3*ardp.HeaderSize + 209 + 355 + 5
	limitedSetup     = limitedAdmission + 2*ardp.HeaderSize + 4096 + 16384
)

// LimitedJoin owns one already admitted local leg. A single reader
// lends at most one validated frame to Service. The writer borrows
// caller ciphertext only until Write returns. Neither stores a replay copy.
type LimitedJoin struct {
	conn                net.Conn
	parents             *JoinReservation
	ctx                 context.Context
	cancel              context.CancelCauseFunc
	check               func() error
	delivery            *sync.Cond
	unread              []byte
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
	closing, sealed     bool
	writingClose        bool
	interrupted         bool
	exhausted           bool
	pending             *limitWrite
	peerClosed          bool
	peerStatus          byte
	batch               []byte
	batchActive         bool
	physicalErr         error
	err                 error
}

type limitWrite struct {
	kind     uint8
	body     []byte
	n        int
	err      error
	aborted  bool
	finished bool
	internal bool
	once     sync.Once
	done     chan struct{}
}

// finish closes the waiter exactly once. The caller owns h.mu so the waiter's
// result read is ordered with the final progress.
func (w *limitWrite) finish() {
	w.once.Do(func() {
		w.finished = true
		close(w.done)
	})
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
	h.delivery = sync.NewCond(&h.mu)
	context.AfterFunc(h.ctx, h.seal)
	h.workers.Add(1)
	go func() {
		<-h.ctx.Done()
		cause := context.Cause(h.ctx)
		h.seal()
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
		h.physicalErr = errors.Join(h.physicalErr, physical)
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
	h.delivery.Broadcast()
	h.mu.Unlock()
}

// stop seals before cancellation, so no late completion can release work.
func (h *LimitedJoin) stop(cause error) {
	h.mu.Lock()
	h.cover.Seal()
	h.cancel(cause)
	h.mu.Unlock()
}

func (h *LimitedJoin) Read(b []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for len(h.unread) == 0 && !h.interrupted && !h.receiveEOF && h.ctx.Err() == nil {
		h.delivery.Wait()
	}
	if h.interrupted {
		return 0, os.ErrDeadlineExceeded
	}
	if h.receiveEOF {
		return 0, io.EOF
	}
	if err := context.Cause(h.ctx); err != nil {
		return 0, err
	}
	n := copy(b, h.unread)
	h.unread = h.unread[n:]
	if len(h.unread) == 0 {
		h.delivery.Broadcast()
	}
	return n, nil
}

// Only the protocol reader can reuse the charged frame. A partial Service
// read retains it. InterruptIO drops the loan but keeps terminal I/O live.
func (h *LimitedJoin) drainDelivery() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for len(h.unread) != 0 && h.ctx.Err() == nil {
		h.delivery.Wait()
	}
	return context.Cause(h.ctx)
}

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
	return h.submitWrite(kind, b, false)
}

func (h *LimitedJoin) submitWrite(kind uint8, b []byte, internal bool) (int, error) {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	h.mu.Lock()
	if err := context.Cause(h.ctx); err != nil {
		h.mu.Unlock()
		return 0, err
	}
	if !internal && h.interrupted {
		h.mu.Unlock()
		return 0, os.ErrDeadlineExceeded
	}
	if h.closing || !internal && h.sealed || (kind == ardp.KindClose && !internal && !(h.sendEOF && h.receiveEOF)) || (kind != ardp.KindClose && h.sendEOF) {
		h.mu.Unlock()
		return 0, net.ErrClosed
	}
	w := &limitWrite{kind: kind, body: b, internal: internal, done: make(chan struct{})}
	h.pending = w
	var tail time.Time
	if kind == ardp.KindClose {
		tail = h.sealRefill()
	}
	h.signal()
	h.mu.Unlock()
	result := func() (int, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if w.finished {
			return w.n, w.err
		}
		if w.err != nil {
			return w.n, w.err
		}
		return w.n, h.err
	}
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
			h.mu.Lock()
			n, err := w.n, w.err
			h.mu.Unlock()
			return n, err
		case <-h.done:
			return result()
		}
	}
	select {
	case <-w.done:
		h.mu.Lock()
		n, err := w.n, w.err
		h.mu.Unlock()
		return n, err
	case <-h.done:
		return result()
	}
}

func (h *LimitedJoin) signal() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// Seal synchronously denies new external writes and refill preparation
// without performing I/O. Graceful terminal output remains possible until
// the original owner joins.
func (h *LimitedJoin) Seal() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.cover.Seal()
	h.stopPreparation()
	h.sealed = true
	if h.pending != nil {
		h.signal()
	}
	h.mu.Unlock()
}

// CloseGraceful emits the selected CLOSE(0) after preceding writes without
// requiring both directional EOFs, then waits within bound for the pair's
// terminal reply. Any physical failure or expiry remains in Wait.
func (h *LimitedJoin) CloseGraceful(bound time.Time) error {
	if h == nil {
		return net.ErrClosed
	}
	h.mu.Lock()
	cause := context.Cause(h.ctx)
	closing := h.closing
	h.mu.Unlock()
	if cause != nil {
		_, err := h.Wait()
		return err
	}
	// The bound also covers waiting for the writer and physical CLOSE.
	// Join the interruption before returning, even if the peer raced it.
	if !bound.IsZero() {
		if left := time.Until(bound); left > 0 {
			joined := make(chan struct{})
			timer := time.AfterFunc(left, func() {
				h.stop(context.DeadlineExceeded)
				close(joined)
			})
			defer func() {
				if !timer.Stop() {
					<-joined
				}
			}()
		} else {
			h.stop(context.DeadlineExceeded)
		}
	}
	if !closing {
		if _, err := h.submitWrite(ardp.KindClose, nil, true); err != nil {
			_, waitErr := h.Wait()
			return errors.Join(err, waitErr)
		}
	}
	_, err := h.Wait()
	return err
}

// InterruptIO denies new external work and wakes this holder's user-facing
// I/O without cancelling the holder context. Like Lane.InterruptIO, the
// protocol reader and writer remain live so the original owner can still
// exchange the orderly JOIN terminal before physical retirement.
func (h *LimitedJoin) InterruptIO() error {
	if h == nil || h.conn == nil {
		return net.ErrClosed
	}
	h.mu.Lock()
	h.interrupted = true
	h.cover.Seal()
	h.stopPreparation()
	h.sealed = true
	if w := h.pending; w != nil && !w.internal {
		w.aborted = true
		w.err = os.ErrDeadlineExceeded
		h.pending = nil
		w.finish()
	}
	h.unread = nil
	h.delivery.Broadcast()
	h.mu.Unlock()
	h.signal()
	return nil
}

// CleanupResult reports only actual owned physical failures after Wait joined.
func (h *LimitedJoin) CleanupResult() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.physicalErr
}

// DecodedPeerClose projects only a validated peer CLOSE(0) decoded by the
// sole reader. Local closure, EOF and refusal cannot mint evidence.
func (h *LimitedJoin) DecodedPeerClose() (PeerClose, error) {
	if h == nil {
		return PeerClose{}, errors.New("route peer CLOSE evidence absent")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.peerClosed || h.peerStatus != 0 {
		return PeerClose{}, errors.New("route peer CLOSE evidence absent")
	}
	return PeerClose{source: h}, nil
}

// RecordWriteLimit projects the dedicated lane's maximum single BYTES body.
func (h *LimitedJoin) RecordWriteLimit() int { return ardp.MaximumJoinBytes }

// RetainTLSBatch lends the reserved 64 KiB outgoing Service TLS buffer to
// one outer batch writer until release, as in the serving Session.
func (h *LimitedJoin) RetainTLSBatch() ([]byte, func(), error) {
	if h == nil || h.conn == nil {
		return nil, nil, net.ErrClosed
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.batchActive || h.closing || h.ctx.Err() != nil || h.sealed {
		return nil, nil, net.ErrClosed
	}
	if h.batch == nil {
		h.batch = make([]byte, ardp.MaximumJoinBytes)
	}
	h.batchActive = true
	return h.batch, sync.OnceFunc(func() {
		h.mu.Lock()
		h.batchActive = false
		h.mu.Unlock()
	}), nil
}

func (h *LimitedJoin) LocalAddr() net.Addr {
	if h == nil || h.conn == nil {
		return nil
	}
	return h.conn.LocalAddr()
}
func (h *LimitedJoin) RemoteAddr() net.Addr {
	if h == nil || h.conn == nil {
		return nil
	}
	return h.conn.RemoteAddr()
}
func (h *LimitedJoin) SetDeadline(t time.Time) error {
	if h == nil || h.conn == nil {
		return net.ErrClosed
	}
	return h.conn.SetDeadline(t)
}
func (h *LimitedJoin) SetReadDeadline(t time.Time) error {
	if h == nil || h.conn == nil {
		return net.ErrClosed
	}
	return h.conn.SetReadDeadline(t)
}
func (h *LimitedJoin) SetWriteDeadline(t time.Time) error {
	if h == nil || h.conn == nil {
		return net.ErrClosed
	}
	return h.conn.SetWriteDeadline(t)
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
	defer func() {
		h.mu.Lock()
		h.unread = nil
		clear(buf)
		h.mu.Unlock()
	}()
	var control [ardp.HeaderSize + 8]byte
	for {
		raw, err := ardp.ReadLimitedHolder(h.conn, buf, &control, h.remaining, h.awaitingAccept, h.drainDelivery)
		if err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				// A transport EOF cannot overtake the last authenticated body.
				_ = h.drainDelivery()
				return io.ErrUnexpectedEOF
			}
			return err
		}
		if err = h.current(); err != nil {
			return err
		}
		h.mu.Lock()
		err = h.accept(raw)
		if err == nil && raw[6] == ardp.KindBytes && !h.interrupted {
			h.unread = raw[ardp.HeaderSize:]
			h.delivery.Broadcast()
		}
		h.mu.Unlock()
		if err != nil || raw[6] == ardp.KindClose {
			return err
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
		h.delivery.Broadcast()
	}
	h.wakeOutputLocked()
	return nil
}

// A full horizon and no pending writer leave nothing for nextLimited to
// select. Keep both half-window crossings live even without reverse DATA.
func (h *LimitedJoin) wakeOutputLocked() {
	if h.pending != nil || h.refill.ready != nil ||
		!h.sendEOF && h.cover.Remaining(0) <= joinRefresh ||
		!h.receiveEOF && h.cover.Remaining(1) <= joinRefresh {
		h.signal()
	}
}

// Seal unselected preparation for every verified CLOSE. Record the peer
// outcome under the same lock before a returning owner can cancel the
// channel with its own error. The worker still retains that error for Wait.
func (h *LimitedJoin) acceptClose(status byte) {
	h.closing = true
	h.stopPreparation()
	if status <= 2 {
		h.peerClosed, h.peerStatus = true, status
	}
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
		// An authenticated clean reply cannot interrupt a graceful CLOSE
		// that has already entered physical output. The original bound and
		// external cancellation still interrupt the writer.
		if status == 0 && h.writingClose {
			return
		}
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
