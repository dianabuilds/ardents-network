package channel

import (
	"bytes"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func TestJoinReceiveOfferUsesOriginalBudget(t *testing.T) {
	for _, test := range []struct {
		name       string
		budget     uint64
		wantCredit uint32
	}{
		{"maximum", 768<<10 + joinBatchMemory, 768 << 10},
		{"one-byte-below-maximum", 768<<10 + joinBatchMemory - 1, 704 << 10},
		{"two-paid-forwarding-windows", (4 << 20) - (3 << 20) - (48 << 10) - joinOutputHeadroom, 704 << 10},
		{"large", 256<<10 + joinBatchMemory, 256 << 10},
		{"middle", 200<<10 + joinBatchMemory, 128 << 10},
		{"minimum", 80<<10 + joinBatchMemory, 64 << 10},
		{"insufficient", 63<<10 + joinBatchMemory, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			local, peer := net.Pipe()
			defer peer.Close()
			budget := NewBudget(test.budget + joinOutputHeadroom)
			owner := Prepare(t.Context(), local, time.Now().Add(time.Second), 1<<20, nil, false, budget, Handlers{})
			defer owner.Close()
			reservation, err := owner.ReserveJoinReceive()
			if test.wantCredit == 0 {
				if err == nil || reservation != nil || budget.used != 0 {
					t.Fatal("unfunded receive offer escaped", reservation, err, budget.used)
				}
				return
			}
			if err != nil || reservation.Credit() != test.wantCredit || budget.used != uint64(test.wantCredit)+joinBatchMemory {
				t.Fatal("wrong receive offer or original reservation", reservation, err, budget.used)
			}
			reservation.Release()
			reservation.Release()
			if budget.used != 0 {
				t.Fatal("refused offer did not release exactly once", budget.used)
			}
		})
	}
}

func TestJoinNegotiatedReceiveMemoryStaysHeldThroughJoinedClose(t *testing.T) {
	parentConn, parentPeer := net.Pipe()
	defer parentPeer.Close()
	const receiveWindow = 768 << 10
	budget := NewBudget(receiveWindow + joinBatchMemory + joinOutputHeadroom)
	end := time.Now().Add(5 * time.Second)
	parent := Prepare(t.Context(), parentConn, end, 2<<20, nil, false, budget, Handlers{})
	defer parent.Close()
	receive, err := parent.ReserveJoinReceive()
	if err != nil || receive.Credit() != receiveWindow {
		t.Fatal("original receive reservation absent", err)
	}
	defer receive.Release()
	foreignConn, foreignPeer := net.Pipe()
	defer foreignPeer.Close()
	otherBudget := NewBudget(receiveWindow + joinBatchMemory + joinOutputHeadroom)
	foreign := Prepare(t.Context(), foreignConn, end, 2<<20, nil, false, otherBudget, Handlers{})
	defer foreign.Close()
	if _, _, err := foreign.PrepareNegotiatedJoined(t.Context(), foreignConn, end, 1<<20, nil, receive, Window); err == nil {
		t.Fatal("another parent consumed the reserved receive window")
	}
	raw, peer := net.Pipe()
	defer peer.Close()
	returnOutput := make(chan struct{})
	resumeOutput := sync.OnceFunc(func() { close(returnOutput) })
	input := &heldJoinOutput{Conn: raw, started: make(chan struct{}), interrupted: make(chan struct{}), returnOutput: returnOutput}
	session, lane, err := parent.PrepareNegotiatedJoined(t.Context(), input, end, 1<<20, nil, receive, 128<<10)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	receive.Release()
	if _, _, err := parent.PrepareNegotiatedJoined(t.Context(), input, end, 1<<20, nil, receive, Window); err == nil {
		t.Fatal("original offer accepted a second claimant")
	}
	if lane.JoinBatchWriteLimit(3) != 3*(16<<10)-ardp.HeaderSize ||
		lane.JoinBatchWriteLimit(0) != 0 || lane.JoinBatchWriteLimit(5) != ardp.MaximumJoinBytes ||
		(&Lane{s: session}).JoinBatchWriteLimit(3) != 0 {
		t.Fatal("batch sizing lost the original JOIN or its framing limits")
	}
	if lane.credit != 128<<10 || lane.receive != receiveWindow || len(lane.input.storage) != receiveWindow {
		t.Fatal("directional grant or exact receive allocation differs")
	}
	if session.joinBatchBuffer != nil {
		t.Fatal("the negotiated JOIN allocated outgoing storage before borrowing")
	}
	session.Start()
	body := bytes.Repeat([]byte{42}, ardp.MaximumJoinBytes)
	encoded, err := ardp.EncodeJoinFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Write(encoded); err != nil {
		t.Fatal(err)
	}
	consumed := make([]byte, 16<<10) // This read stays below the credit batch.
	if _, err := io.ReadFull(lane, consumed); err != nil || !bytes.Equal(body[:len(consumed)], consumed) {
		t.Fatal("funded receive storage altered bytes", err)
	}
	budget.mu.Lock()
	held := budget.used
	budget.mu.Unlock()
	if held != receiveWindow+joinBatchMemory {
		t.Fatal("received bytes double-charged or returned the live reservation", held)
	}
	first, releaseFirst, err := lane.RetainJoinBatch()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFirst()
	if len(first) != ardp.MaximumJoinBytes || cap(first) != ardp.MaximumJoinBytes {
		t.Fatalf("wrong outgoing buffer size: %d/%d", len(first), cap(first))
	}
	if _, _, err := lane.RetainJoinBatch(); err == nil {
		t.Fatal("a second batch acquired the same reservation")
	}
	if _, _, err := (&Lane{s: session}).RetainJoinBatch(); !errors.Is(err, net.ErrClosed) {
		t.Fatal("another lane borrowed from the negotiated JOIN", err)
	}
	releaseFirst()
	batch, release, err := lane.RetainJoinBatch()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if len(batch) != len(first) || &batch[0] != &first[0] {
		t.Fatal("the original Session did not lend the same buffer")
	}
	releaseFirst()
	if _, _, err := lane.RetainJoinBatch(); err == nil {
		t.Fatal("a stale release ended a later borrow")
	}
	otherReceive, err := foreign.ReserveJoinReceive()
	if err != nil {
		t.Fatal(err)
	}
	defer otherReceive.Release()
	otherConn, otherPeer := net.Pipe()
	defer otherPeer.Close()
	other, otherLane, err := foreign.PrepareNegotiatedJoined(t.Context(), otherConn, end, 1<<20, nil, otherReceive, Window)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	otherBatch, otherRelease, err := otherLane.RetainJoinBatch()
	if err != nil {
		t.Fatal(err)
	}
	defer otherRelease()
	if len(otherBatch) != len(batch) || &otherBatch[0] == &batch[0] {
		t.Fatal("two Sessions shared outgoing storage")
	}
	otherRelease()

	// This isolates the actual Session, its writer turn and original Budget.
	// The fixture holds physical Write after Close has interrupted the stream.
	copy(batch, body)
	written := make(chan error, 1)
	defer resumeOutput()
	go func() {
		_, err := lane.Write(batch[:48<<10])
		written <- err
	}()
	select {
	case <-input.started:
	case err := <-written:
		t.Fatal("physical output never started", err)
	}
	closed := make(chan error, 1)
	go func() { closed <- session.Close() }()
	<-input.interrupted
	<-session.Done()
	if _, _, err := lane.RetainJoinBatch(); !errors.Is(err, net.ErrClosed) {
		t.Fatal("retirement permitted a new batch", err)
	}
	budget.mu.Lock()
	held = budget.used
	budget.mu.Unlock()
	if held <= receiveWindow+joinBatchMemory || !bytes.Equal(batch, body) {
		t.Fatal("physical output lost its reserved memory or ciphertext before join", held)
	}
	select {
	case err := <-closed:
		t.Fatal("Close returned before the original writer joined", err)
	default:
	}
	resumeOutput()
	if err := <-written; !errors.Is(err, net.ErrClosed) {
		t.Fatal("interrupted writer lost the physical cause", err)
	}
	budget.mu.Lock()
	held = budget.used
	budget.mu.Unlock()
	if held != receiveWindow+joinBatchMemory || !bytes.Equal(batch, body) {
		t.Fatal("physical return freed the still-borrowed TLS storage", held)
	}
	// Model the TLS borrower's cleanup. The untouched tail proves that the
	// final owner clears the whole buffer even outside the last batch extent.
	clear(batch[:48<<10])
	release()
	if err := <-closed; !errors.Is(err, net.ErrClosed) {
		t.Fatal("Close lost the joined physical error", err)
	}
	if budget.used != 0 || lane.input.storage != nil || lane.input.buffer != nil || session.joinBatchBuffer != nil || !bytes.Equal(batch, make([]byte, len(batch))) {
		t.Fatal("retirement leaked the original held receive memory", budget.used)
	}
}

type heldJoinOutput struct {
	net.Conn
	started, interrupted chan struct{}
	returnOutput         <-chan struct{}
}

func (c *heldJoinOutput) Write([]byte) (int, error) {
	close(c.started)
	<-c.interrupted
	<-c.returnOutput
	return 0, net.ErrClosed
}

func (c *heldJoinOutput) Close() error {
	err := c.Conn.Close()
	close(c.interrupted)
	return err
}
