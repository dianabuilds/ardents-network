package join

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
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
			synctest.Test(t, func(t *testing.T) { testJoinedReadWithHeldFunding(t, schedule == "queued-before-read") })
		})
	}
}

func testJoinedReadWithHeldFunding(t *testing.T, queuedFirst bool) {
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
	const allowance = 1 << 20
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
			return ctx.Err()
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
	if err := errors.Join(<-closed, <-terminal); err != nil {
		t.Fatal("Close or peer terminal failed", err)
	}
	if result := <-empty; len(result.body) != 0 || !errors.Is(result.err, context.Canceled) {
		t.Fatal("Close lost the waiting read result", result)
	}
	if err := <-written; !errors.Is(err, context.Canceled) {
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
