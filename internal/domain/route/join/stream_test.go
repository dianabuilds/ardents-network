package join

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

func TestJoinedReadDrainsAcceptedBytesWhileFundingIsHeld(t *testing.T) {
	for _, schedule := range []string{"queued-before-read", "arrives-during-refill"} {
		t.Run(schedule, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testJoinedReadWithHeldFunding(t, schedule == "queued-before-read", nil) })
		})
	}
}

func TestJoinedWriteUsesPaidFramesBeforeRefillAcknowledgement(t *testing.T) {
	for _, mode := range []string{"accept", "refuse", "close-after-terminal", "local", "mixed", "eof"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testJoinedWriteWithHeldAck(t, mode) })
		})
	}
}

func testJoinedWriteWithHeldAck(t *testing.T, mode string) {
	t.Helper()
	ctx := t.Context()
	claim := &joinedReadClaim{new(acquisitionLifetimeClaim)}
	a, err := startAcquisition(ctx, func(func(), func() error) (joinClaim, error) { return claim, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	conn, peer := net.Pipe()
	defer peer.Close()
	end := time.Now().Add(time.Minute)
	first := bytes.Repeat([]byte{0x57}, 8192)
	reserve := uint64(16 << 10)
	const admitCost = ardp.HeaderSize + 355
	parent := framing.Prepare(ctx, conn, end, 1<<20, nil, false, framing.NewBudget(4<<20), framing.Handlers{})
	offer, err := parent.ReserveJoinReceive()
	if err != nil {
		t.Fatal(err)
	}
	defer offer.Release()
	// Before ACCEPT the first frame must fit alongside the advertised
	// input even at one byte per frame. EOF leaves only the control floor.
	var eofCost uint64
	switch mode {
	case "eof":
		eofCost = ardp.HeaderSize
	case "accept", "refuse", "close-after-terminal":
		if offer.Credit() != 768<<10 {
			t.Fatal("unexpected JOIN receive grant")
		}
		reserve += (768 << 10) * 17
	}
	s, lane, err := parent.PrepareNegotiatedJoined(ctx, conn, end, reserve+eofCost+admitCost+uint64(ardp.HeaderSize+len(first)), nil, offer, framing.Window)
	if err != nil {
		t.Fatal(err)
	}
	s.Start()
	defer s.Close()
	shortage := errors.New("allocation")
	var attempts atomic.Int32
	fund := func(ctx context.Context) error {
		attempts.Add(1)
		if mode == "local" {
			return &framing.RefillShortage{Cause: shortage}
		}
		if mode == "mixed" {
			return errors.Join(&framing.RefillShortage{Cause: shortage}, io.ErrUnexpectedEOF)
		}
		return s.ExchangeParent(ctx, ctx, end, 32<<20, func(context.Context) (ardp.Frame, error) {
			body := make([]byte, 355)
			body[0] = 2
			return ardp.Frame{Kind: ardp.KindAdmit, Body: body}, nil
		})
	}
	j := &Joined{fund: fund, trafficReady: func() bool { return s.HasRemaining(16 << 20) },
		acquisition: a, session: s, lane: lane, parent: joinedReadParent{},
		retiring: make(chan struct{}), watcherDone: make(chan struct{}), end: end}
	if err := a.publish(ctx, j); err != nil {
		t.Fatal(err)
	}
	go j.watch(ctx)
	if mode == "local" || mode == "mixed" {
		attempt, err := j.prepareTraffic()
		if err != nil {
			t.Fatal(err)
		}
		<-attempt.Done()
		if mode == "mixed" {
			if n, err := j.Write(first); n != 0 || !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatal(n, err)
			}
			return
		}
		// No ADMIT debit. Spend exactly the paid bytes above the floor.
		body := append(first, make([]byte, admitCost)...)
		done := make(chan error, 1)
		go func() {
			n, err := j.Write(body)
			if n != len(body) {
				err = errors.Join(err, io.ErrShortWrite)
			}
			done <- err
		}()
		frame, err := ardp.ReadFrame(peer)
		if err != nil || frame.Kind != ardp.KindBytes || !bytes.Equal(frame.Body, body) {
			t.Fatal(frame.Kind, err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if n, err := j.Write(first); n != 0 || !errors.Is(err, shortage) || attempts.Load() != 1 || !s.HasRemaining(reserve) || s.HasRemaining(reserve+1) {
			t.Fatal(n, err, attempts.Load())
		}
		if err := j.joinFunding(); err != nil {
			t.Fatal(err)
		}
		return
	}
	go func() { _, _ = j.Read(make([]byte, 1)) }()
	frame, err := ardp.ReadFrame(peer)
	if err != nil || frame.Kind != ardp.KindAdmit || frame.Lane != 0 {
		t.Fatal("missing original paid ADMIT", frame.Kind, err)
	}
	type result struct {
		n   int
		err error
	}
	write := func(body []byte) <-chan result {
		out := make(chan result, 1)
		go func() { n, err := j.Write(body); out <- result{n, err} }()
		return out
	}
	type input struct {
		frame ardp.Frame
		err   error
	}
	readFrame := func() <-chan input {
		out := make(chan input, 1)
		go func() { frame, err := ardp.ReadFrame(peer); out <- input{frame, err} }()
		return out
	}
	paid, physical := write(first), readFrame()
	synctest.Wait()
	if mode == "eof" {
		select {
		case <-physical:
			t.Fatal("payload spent outstanding input cover before EOF")
		default:
		}
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindEOF, Lane: 1}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
	}
	select {
	case got := <-physical:
		if got.err != nil || got.frame.Kind != ardp.KindBytes || got.frame.Lane != 1 || !bytes.Equal(got.frame.Body, first) {
			t.Fatal("first paid frame changed", got.frame.Kind, got.err)
		}
	default:
		t.Fatal("covered payload waited for the held refill acknowledgement")
	}
	if got := <-paid; got.err != nil || got.n != len(first) || !s.HasRemaining(reserve) || s.HasRemaining(reserve+1) {
		t.Fatal("wrong paid write count or remaining allowance", got)
	}
	if mode == "close-after-terminal" {
		closeJoinedWithHeldAck(t, j, peer)
		return
	}
	accepted := mode == "accept" || mode == "eof"
	second := []byte("next paid frame")
	blocked, physical := write(second), readFrame()
	synctest.Wait()
	select {
	case got := <-physical:
		t.Fatal("payload used the retained control allowance", got.frame.Kind, got.err)
	case got := <-blocked:
		t.Fatal("write returned before the refill outcome", got)
	default:
	}
	if attempts.Load() != 1 {
		t.Fatal("started another exchange on the same original owner", attempts.Load())
	}
	status, credit := uint8(0), framing.Window
	if !accepted {
		status, credit = 1, 0
	}
	ack, err := ardp.AcceptFrame(status, credit)
	if err != nil {
		t.Fatal(err)
	}
	if err := ardp.WriteFrame(peer, ack); err != nil {
		t.Fatal(err)
	}
	if !accepted {
		if got := <-blocked; got.n != 0 || got.err == nil || !strings.Contains(got.err.Error(), "refill acknowledgement refused") {
			t.Fatal("blocked write lost the original refusal", got)
		}
		if got := <-physical; got.err == nil {
			t.Fatal("refused refill emitted payload", got.frame.Kind)
		}
		if err := j.Close(); err == nil || !strings.Contains(err.Error(), "refill acknowledgement refused") {
			t.Fatal("joined Close lost the refusal", err)
		}
		return
	}
	if got := <-physical; got.err != nil || got.frame.Kind != ardp.KindBytes || !bytes.Equal(got.frame.Body, second) {
		t.Fatal("ACK did not resume the exact blocked write", got.frame.Kind, got.err)
	}
	if got := <-blocked; got.n != len(second) || got.err != nil {
		t.Fatal("resumed write returned wrong result", got)
	}
	remaining := reserve + uint64(32<<20-21-ardp.HeaderSize-len(second))
	if !s.HasRemaining(remaining) || s.HasRemaining(remaining+1) {
		t.Fatal("refill erased intervening physical debits")
	}
}

func closeJoinedWithHeldAck(t *testing.T, joined *Joined, peer net.Conn) {
	t.Helper()
	joined.acquisition.mu.Lock()
	attempt := joined.funding
	joined.acquisition.mu.Unlock()
	if attempt == nil {
		t.Fatal("missing original refill after physical ADMIT")
	}

	closing := make(chan error, 1)
	go func() { closing <- joined.CloseAfterTerminal() }()
	synctest.Wait()
	if err := attempt.request.Err(); err != nil {
		t.Fatal("orderly Close interrupted the selected ADMIT before ACK", err)
	}
	select {
	case err := <-closing:
		t.Fatal("orderly Close returned before ACK", err)
	default:
	}

	ack, err := ardp.AcceptFrame(0, framing.Window)
	if err != nil {
		t.Fatal(err)
	}
	if err := ardp.WriteFrame(peer, ack); err != nil {
		t.Fatal(err)
	}
	<-attempt.Done()
	if err := attempt.Err(); err != nil {
		t.Fatal("orderly Close lost the selected ADMIT acknowledgement", err)
	}
	frame, err := ardp.ReadFrame(peer)
	if err != nil || frame.Kind != ardp.KindClose || frame.Lane != 1 || !bytes.Equal(frame.Body, []byte{0}) {
		t.Fatalf("local JOIN terminal = %+v, %v", frame, err)
	}
	if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{0}}); err != nil {
		t.Fatal(err)
	}
	if err := <-closing; err != nil {
		t.Fatal("joined Close after acknowledgement and peer terminal", err)
	}
	if err, completed := joined.CleanupResult(); err != nil || !completed {
		t.Fatalf("physical cleanup = (%v, %t)", err, completed)
	}
}

func TestOrderlyJOINRetirementDiscardsUnfundedCredit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		claim := &joinedReadClaim{new(acquisitionLifetimeClaim)}
		a, err := startAcquisition(ctx, func(func(), func() error) (joinClaim, error) { return claim, nil })
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		conn, peer := net.Pipe()
		defer peer.Close()
		end := time.Now().Add(time.Minute)
		parent := framing.Prepare(ctx, conn, end, 1<<20, nil, false, framing.NewBudget(4<<20), framing.Handlers{})
		offer, err := parent.ReserveJoinReceive()
		if err != nil {
			t.Fatal(err)
		}
		defer offer.Release()
		const chunks = int(framing.Window/2) / ardp.MaximumBodySize
		const allowance = ardp.HeaderSize + 355 + int(framing.Window/2) + chunks*ardp.HeaderSize + ardp.HeaderSize + 4 - 1
		s, lane, err := parent.PrepareNegotiatedJoined(ctx, conn, end, uint64(allowance), nil, offer, framing.Window)
		if err != nil {
			t.Fatal(err)
		}
		s.Start()
		defer s.Close()
		j := &Joined{
			trafficReady: func() bool { return s.HasRemaining(64 << 10) },
			fund: func(request context.Context) error {
				return s.ExchangeParent(request, request, end, 32<<20, func(context.Context) (ardp.Frame, error) {
					body := make([]byte, 355)
					body[0] = 2
					return ardp.Frame{Kind: ardp.KindAdmit, Body: body}, nil
				})
			},
			acquisition: a, session: s, lane: lane, parent: joinedReadParent{},
			retiring: make(chan struct{}), watcherDone: make(chan struct{}), end: end,
		}
		if err := a.publish(ctx, j); err != nil {
			t.Fatal(err)
		}
		go j.watch(ctx)
		attempt, err := j.prepareTraffic()
		if err != nil || attempt == nil {
			t.Fatal("start original refill", err)
		}
		if frame, err := ardp.ReadFrame(peer); err != nil || frame.Kind != ardp.KindAdmit || frame.Lane != 0 {
			t.Fatal("missing selected ADMIT", frame.Kind, err)
		}
		want := bytes.Repeat([]byte{17}, ardp.MaximumBodySize)
		for range chunks {
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: want}); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		entered := make(chan struct{})
		release := make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		fund := func() (framing.ReadFunding, error) {
			close(entered)
			<-release
			return j.prepareTraffic()
		}
		got := make([]byte, len(want)*chunks)
		for offset := 0; offset < len(got); {
			n, err := lane.ReadFunded(got[offset:], j.creditFundingReady, fund)
			if err != nil {
				t.Fatal(err)
			}
			offset += n
		}
		if !bytes.Equal(got, bytes.Repeat(want, chunks)) {
			t.Fatal("accepted input differs")
		}
		<-entered
		closing := make(chan error, 1)
		go func() { closing <- j.CloseAfterTerminal() }()
		synctest.Wait()
		ack, err := ardp.AcceptFrame(0, framing.Window)
		if err != nil {
			t.Fatal(err)
		}
		if err := ardp.WriteFrame(peer, ack); err != nil {
			t.Fatal(err)
		}
		<-attempt.Done()
		if err := attempt.Err(); err != nil {
			t.Fatal(err)
		}
		<-j.retiring
		unblock()
		if frame, err := ardp.ReadFrame(peer); err != nil || frame.Kind != ardp.KindClose || !bytes.Equal(frame.Body, []byte{0}) {
			t.Fatal("missing local clean CLOSE", frame, err)
		}
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{0}}); err != nil {
			t.Fatal(err)
		}
		retired := <-closing
		proof, err := j.DecodedPeerClose()
		if err != nil || proof.CheckOriginal(j) != nil {
			t.Fatal("peer clean CLOSE not decoded", err)
		}
		if err, joined := j.CleanupResult(); err != nil || !joined {
			t.Fatal("physical cleanup did not complete cleanly", err, joined)
		}
		if retired != nil {
			t.Fatal("unemitted CREDIT poisoned orderly Close", retired)
		}
	})
}

func TestJoinedCloseRetainsIndependentFundingFailureDuringCancellation(t *testing.T) {
	for _, name := range []string{"issuer refusal", "transport failure"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testJoinedReadWithHeldFunding(t, false, errors.New(name)) })
		})
	}
}

func testJoinedReadWithHeldFunding(t *testing.T, queuedFirst bool, fundingFailure error) {
	t.Helper()
	ctx := t.Context()
	claim := &joinedReadClaim{new(acquisitionLifetimeClaim)}
	a, err := startAcquisition(ctx, func(func(), func() error) (joinClaim, error) {
		return claim, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	local, peer := net.Pipe()
	defer peer.Close()
	// There is enough allowance to accept the input and close; a payload
	// write would use the paid control reserve.
	const allowance = (16 << 10) + 1
	end := time.Now().Add(time.Minute)
	session, lane, err := newJoinedSession(ctx, local, end, allowance, nil, framing.NewBudget(4<<20))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	entered := make(chan struct{}, 8)
	canceled := make(chan struct{}, 8)
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	fund := func(ctx context.Context) error {
		entered <- struct{}{}
		select {
		case <-gate:
			return nil
		case <-ctx.Done():
			canceled <- struct{}{}
			<-gate
			return errors.Join(ctx.Err(), fundingFailure)
		}
	}
	j := &Joined{fund: fund, acquisition: a, session: session, lane: lane, parent: joinedReadParent{},
		retiring: make(chan struct{}), watcherDone: make(chan struct{}), end: end}
	if err := a.publish(ctx, j); err != nil {
		t.Fatal(err)
	}
	go j.watch(ctx)

	payload := []byte("first input frame")
	type readResult struct {
		body []byte
		err  error
	}
	read := func() <-chan readResult {
		result := make(chan readResult, 1)
		go func() {
			buffer := make([]byte, len(payload))
			n, err := j.Read(buffer)
			result <- readResult{buffer[:n], err}
		}()
		return result
	}
	written := make(chan error, 1)
	write := func() { go func() { _, err := j.Write([]byte("outbound")); written <- err }() }
	var received <-chan readResult
	if queuedFirst {
		write()
	} else {
		received = read()
	}
	<-entered
	synctest.Wait()
	if !session.HasRemaining(allowance) {
		t.Fatal("funding started after the input debit")
	}
	if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: payload}); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	remaining := uint64(allowance - ardp.HeaderSize - len(payload))
	if !session.HasRemaining(remaining) || session.HasRemaining(remaining+1) {
		t.Fatal("input frame had not been accepted and debited")
	}
	if queuedFirst {
		received = read()
	}
	synctest.Wait()
	select {
	case result := <-received:
		if result.err != nil || !bytes.Equal(result.body, payload) {
			t.Fatal("already debited bytes changed", result)
		}
	default:
		t.Fatal("already accepted and debited bytes wait for Forwarding funding")
	}

	empty := read()
	if !queuedFirst {
		write()
	}
	synctest.Wait()
	select {
	case <-entered:
		t.Fatal("the empty read or write started a second funding attempt")
	case result := <-empty:
		t.Fatal("empty read escaped held funding", result)
	case err := <-written:
		t.Fatal("outbound write escaped held funding", err)
	default:
	}
	if !session.HasRemaining(remaining) || session.HasRemaining(remaining+1) {
		t.Fatal("reading the buffered frame changed the wire debit")
	}

	terminal := make(chan error, 1)
	go func() {
		frame, err := ardp.ReadFrame(peer)
		if err == nil && (frame.Kind != ardp.KindClose || frame.Lane != 1 || !bytes.Equal(frame.Body, []byte{0})) {
			err = errors.New("unexpected wire output at Close")
		}
		if err == nil {
			err = ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{0}})
		}
		terminal <- err
	}()
	closed := make(chan error, 1)
	go func() { closed <- j.Close() }()
	<-canceled
	synctest.Wait()
	if _, joined := j.CleanupResult(); joined || claim.returns.Load() != 0 {
		t.Fatal("Close returned a borrow before its refill joined")
	}
	release()
	closeErr, terminalErr := <-closed, <-terminal
	if terminalErr != nil || (fundingFailure == nil && closeErr != nil) || (fundingFailure != nil && !errors.Is(closeErr, fundingFailure)) {
		t.Fatal("Close or peer terminal lost the funding result", closeErr, terminalErr)
	}
	if result := <-empty; len(result.body) != 0 || !errors.Is(result.err, context.Canceled) {
		t.Fatal("Close lost the waiting read result", result)
	}
	if err := <-written; !errors.Is(err, context.Canceled) && !errors.Is(err, net.ErrClosed) {
		t.Fatal("Close lost the waiting write result", err)
	}
	if cleanup, joined := j.CleanupResult(); !joined || cleanup != nil || claim.returns.Load() != 1 {
		t.Fatal("Close lost its clean joined result", cleanup, joined, claim.returns.Load())
	}
}

// The acceptance boundary in this control is real framing. The fixture
// supplies currentness and holds funding without dialing the Admission owner.
type joinedReadClaim struct{ *acquisitionLifetimeClaim }

func (*joinedReadClaim) CheckOriginal() error { return nil }

type joinedReadParent struct{}

func (joinedReadParent) CloseParent() error                 { return nil }
func (joinedReadParent) ParentCleanupResult() (error, bool) { return nil, true }

// Actual framing provides socket metadata/deadline mechanisms. This incomplete
// acquisition only proves refusal; it supplies no accepting role or JOIN ACK.
func TestJoinedCanceledOriginalCannotReadWriteOrCloseWrite(t *testing.T) {
	caller, cancel := context.WithCancel(t.Context())
	a, claim := lifetimeAcquisition(t, caller)
	local, remote := net.Pipe()
	end := time.Now().Add(time.Minute)
	session, lane, err := newJoinedSession(t.Context(), local, end, 1<<20, nil, framing.NewBudget(4<<20))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	defer remote.Close()
	j := &Joined{acquisition: a, lane: lane}
	if j.LocalAddr() == nil || j.RemoteAddr() == nil {
		t.Fatal("physical socket metadata unavailable")
	}
	for _, set := range []func(time.Time) error{j.SetDeadline, j.SetReadDeadline, j.SetWriteDeadline} {
		if err := set(end.Add(time.Minute)); err != nil {
			t.Fatal("clamped physical deadline refused", err)
		}
		if err := set(end.Add(-time.Second)); err != nil {
			t.Fatal("bounded physical deadline refused", err)
		}
	}
	if err := j.SetDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if n, err := lane.Read(make([]byte, 1)); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("public deadline did not interrupt physical read", n, err)
	}
	if n, err := lane.Write([]byte{1}); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("public deadline did not deny physical output", n, err)
	}
	cancel()
	if n, err := j.Read(make([]byte, 1)); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatal("canceled original read reached the lane", n, err)
	}
	if n, err := j.Write([]byte{1}); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatal("canceled original write reached the lane", n, err)
	}
	if err := j.CloseWrite(); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled original emitted stream close", err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil || claim.returns.Load() != 1 {
		t.Fatal("original acquisition return was lost or repeated", err)
	}
}

// A zero or nil Joined must refuse I/O with the documented error, not panic
// (audit RD-8). The sibling check methods guard nil; Read/Write/CloseWrite
// dereference acquisition/lane directly and must refuse a copied/zero value.
func TestZeroJoinedRefusesIO(t *testing.T) {
	for _, j := range []*Joined{nil, {}} {
		if _, err := j.Read(make([]byte, 1)); err == nil {
			t.Error("zero Joined Read accepted")
		}
		if _, err := j.Write([]byte{1}); err == nil {
			t.Error("zero Joined Write accepted")
		}
		if err := j.CloseWrite(); err == nil {
			t.Error("zero Joined CloseWrite accepted")
		}
	}
}

func TestJoinedPhysicalCloseWaitsForInnerPeerBeforeLowerRetirement(t *testing.T) {
	for _, terminal := range []string{"accepted", "raw-EOF", "cleanup-timeout", "original-deadline"} {
		t.Run(terminal, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started := time.Now()
				end := started.Add(time.Minute)
				if terminal == "original-deadline" {
					end = started.Add(250 * time.Millisecond)
				}
				local, remote := net.Pipe()
				// Actual framing lanes carry the nested dedicated session's bytes. No fake
				// successful net.Conn writes or authority callbacks replace physical I/O.
				budget := framing.NewBudget(4 << 20)
				lower, parent, err := newJoinedSession(context.Background(), local, end, 4<<20, nil, budget)
				if err != nil {
					t.Fatal(err)
				}
				defer lower.Close()
				opposite, peer, err := newJoinedSession(context.Background(), remote, end, 4<<20, nil, framing.NewBudget(4<<20))
				if err != nil {
					t.Fatal(err)
				}
				defer opposite.Close()
				inner, child, err := newJoinedSession(context.Background(), parent, end, 1<<20, nil, framing.NewBudget(4<<20))
				if err != nil {
					t.Fatal(err)
				}
				defer inner.Close()
				var returns atomic.Int32
				joined := &Joined{session: inner, lane: child, parent: &joinedParentRetirement{lane: parent, returned: &returns}, acquisition: &Acquisition{ctx: context.Background()}, retiring: make(chan struct{}), watcherDone: make(chan struct{})}
				joined.acquisition.stream = joined
				go joined.watch(context.Background())
				completed := make(chan error, 1)
				go func() { completed <- joined.closePhysical() }()
				frame, err := ardp.ReadFrame(peer)
				if err != nil || frame.Kind != ardp.KindClose || frame.Lane != 1 || frame.Body[0] != 0 {
					t.Fatalf("nested local terminal differs: %+v / %v", frame, err)
				}
				synctest.Wait()
				assertRetainedBudget(t, budget, 4<<20, 0, 1)
				if returns.Load() != 0 {
					t.Fatal("lower parent or acquisition returned before peer inner terminal")
				}
				select {
				case err := <-completed:
					t.Fatalf("physical close returned before peer inner terminal: %v", err)
				default:
				}
				switch terminal {
				case "accepted":
					if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{0}}); err != nil {
						t.Fatal(err)
					}
				case "raw-EOF":
					if err := peer.CloseWrite(); err != nil {
						t.Fatal(err)
					}
				}
				result := <-completed
				proof, witness := joined.DecodedPeerClose()
				if (witness == nil) != (terminal == "accepted") {
					t.Fatal("joined retirement produced the wrong peer CLOSE evidence", witness)
				}
				switch terminal {
				case "accepted":
					if err := errors.Join(result, proof.CheckOriginal(joined)); err != nil {
						t.Fatal("authentic inner terminal did not permit clean retirement", err)
					}
				case "raw-EOF":
					if !errors.Is(result, io.ErrUnexpectedEOF) {
						t.Fatal("raw EOF erased missing inner terminal", result)
					}
					if joined.cleanup != nil {
						t.Fatal("raw input EOF became an owned physical cleanup failure", joined.cleanup)
					}
				default:
					if !errors.Is(result, os.ErrDeadlineExceeded) && !errors.Is(result, context.DeadlineExceeded) {
						t.Fatal("missing peer terminal timeout became success", result)
					}
					expected := time.Second
					if terminal == "original-deadline" {
						expected = 250 * time.Millisecond
					}
					if elapsed := time.Since(started); elapsed != expected {
						t.Fatalf("inner terminal wait changed original bound: %s want %s", elapsed, expected)
					}
				}
				assertRetainedBudget(t, budget, 4<<20, 0, 0)
				if _, err := parent.Write([]byte{1}); err == nil {
					t.Fatal("retired parent accepted new output")
				}
				if returns.Load() != 1 {
					t.Fatal("joined cleanup did not return parent/acquisition exactly once")
				}
				if repeated := joined.closePhysical(); repeated != result || returns.Load() != 1 {
					t.Fatal("repeated cleanup changed terminal or returned twice")
				}
			})
		})
	}
}

// This observes the consumer's ordering over a real lower framing lane. It
// supplies no opening, authority or ACK; Prefix tests own its control claim.
type joinedParentRetirement struct {
	lane     *framing.Lane
	returned *atomic.Int32
}

func (p *joinedParentRetirement) CloseParent() error {
	err := p.lane.Close()
	p.lane.Finish()
	p.returned.Add(1)
	return err
}

func (p *joinedParentRetirement) ParentCleanupResult() (error, bool) {
	return p.lane.CleanupResult()
}

// A direct Prefix claim cannot establish scoped Responder provenance. Only
// the actual borrowed Responder may perform that Network observation.
func TestJoinedResponderScopeRefusesUnscopedClaimBeforeObservation(t *testing.T) {
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	claim := &observedScopeClaim{acquisitionLifetimeClaim: new(acquisitionLifetimeClaim)}
	a := &Acquisition{caller: caller, ctx: caller, borrows: claim}
	a.self = a
	j := &Joined{acquisition: a, session: &framing.Session{}, lane: &framing.Lane{}}
	a.stream = j
	if err := j.CheckResponderScope(nil); err == nil || claim.observations != 0 {
		t.Fatal("unscoped claim reached the scoped observation", err, claim.observations)
	}
	cancel()
	if err := j.CheckResponderScope(nil); !errors.Is(err, context.Canceled) {
		t.Fatal("scope check lost original caller retirement", err)
	}
}

type observedScopeClaim struct {
	*acquisitionLifetimeClaim
	observations int
}

func (claim *observedScopeClaim) CheckOriginal() error {
	claim.observations++
	return errors.New("unscoped observation refused")
}

func TestJoinedWriteRechecksFundingAfterInputStartsRefill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		claim := &joinedReadClaim{new(acquisitionLifetimeClaim)}
		a, err := startAcquisition(ctx, func(func(), func() error) (joinClaim, error) { return claim, nil })
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		conn, peer := net.Pipe()
		defer peer.Close()
		end := time.Now().Add(time.Minute)
		parent := framing.Prepare(ctx, conn, end, 1<<20, nil, false, framing.NewBudget(4<<20), framing.Handlers{})
		offer, err := parent.ReserveJoinReceive()
		if err != nil || offer.Credit() != 768<<10 {
			t.Fatal("missing full offer", err)
		}
		defer offer.Release()
		// The writer has observed sufficient funds but has no turn yet.
		entered, release := make(chan struct{}), make(chan struct{})
		resume := sync.OnceFunc(func() { close(release) })
		var first atomic.Bool
		check := func() error {
			if first.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
			return nil
		}
		const initial = 16<<20 + 18627
		s, lane, err := parent.PrepareNegotiatedJoined(ctx, conn, end, initial, check, offer, framing.Window)
		if err != nil {
			t.Fatal(err)
		}
		s.Start()
		defer s.Close()
		defer resume()
		fund := func(ctx context.Context) error {
			return s.ExchangeParent(ctx, ctx, end, 32<<20, func(context.Context) (ardp.Frame, error) {
				body := make([]byte, 355)
				body[0] = 2
				return ardp.Frame{Kind: ardp.KindAdmit, Body: body}, nil
			})
		}
		j := &Joined{fund: fund, trafficReady: func() bool { return s.HasRemaining(16 << 20) }, acquisition: a, session: s, lane: lane, parent: joinedReadParent{}, retiring: make(chan struct{}), watcherDone: make(chan struct{}), end: end}
		if err := a.publish(ctx, j); err != nil {
			t.Fatal(err)
		}
		go j.watch(ctx)
		payload := bytes.Repeat([]byte{3}, 49331)
		written := make(chan error, 1)
		go func() {
			n, err := j.Write(payload)
			if n != len(payload) {
				err = errors.Join(err, io.ErrShortWrite)
			}
			written <- err
		}()
		<-entered
		raw, err := ardp.EncodeJoinFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: make([]byte, 64<<10)})
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 64<<10)
		for i := 0; i < 52; i++ {
			if _, err := peer.Write(raw); err != nil {
				t.Fatal(i, err)
			}
			synctest.Wait()
			if n, err := j.Read(buf); err != nil || n != len(buf) {
				t.Fatal(i, n, err)
			}
			if f, err := ardp.ReadFrame(peer); err != nil || f.Kind != ardp.KindCredit || !bytes.Equal(f.Body, []byte{0, 1, 0, 0}) {
				t.Fatal("missing CREDIT", i, err)
			}
		}
		read := make(chan error, 1)
		go func() { _, err := j.Read(buf); read <- err }()
		if f, err := ardp.ReadFrame(peer); err != nil || f.Kind != ardp.KindAdmit {
			t.Fatal("missing ADMIT", err)
		}
		const cover = 17*(768<<10) + (16 << 10)
		if !s.HasRemaining(cover) || s.HasRemaining(cover+1) {
			t.Fatal("wrong pre-selection balance")
		}
		resume()
		synctest.Wait()
		if !s.HasRemaining(cover) {
			t.Fatal("stale funding observation spent granted input cover")
		}
		accept, err := ardp.AcceptFrame(0, framing.Window)
		if err != nil {
			t.Fatal(err)
		}
		if err := ardp.WriteFrame(peer, accept); err != nil {
			t.Fatal(err)
		}
		want, err := ardp.EncodeJoinFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: payload})
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(want))
		if _, err := io.ReadFull(peer, got); err != nil || !bytes.Equal(got, want) {
			t.Fatal("writer did not resume", err)
		}
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte{1}}); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(<-written, <-read); err != nil {
			t.Fatal(err)
		}
	})
}
