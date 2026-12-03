package channel

import (
	"bytes"
	"io"
	"net"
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
	foreign := Prepare(t.Context(), foreignConn, end, 2<<20, nil, false, budget, Handlers{})
	defer foreign.Close()
	if _, _, err := foreign.PrepareNegotiatedJoined(t.Context(), foreignConn, end, 1<<20, nil, receive, Window); err == nil {
		t.Fatal("another parent consumed the reserved receive window")
	}
	input, peer := net.Pipe()
	defer peer.Close()
	session, lane, err := parent.PrepareNegotiatedJoined(t.Context(), input, end, 1<<20, nil, receive, 128<<10)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	receive.Release()
	if _, _, err := parent.PrepareNegotiatedJoined(t.Context(), input, end, 1<<20, nil, receive, Window); err == nil {
		t.Fatal("original offer accepted a second claimant")
	}
	if lane.credit != 128<<10 || lane.receive != receiveWindow || len(lane.input.storage) != receiveWindow {
		t.Fatal("directional grant or exact receive allocation differs")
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
	release, err := lane.RetainJoinBatch()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lane.RetainJoinBatch(); err == nil {
		release()
		t.Fatal("a second batch acquired the same reservation")
	}
	closed := make(chan error, 1)
	go func() { closed <- session.Close() }()
	<-session.Done()
	if _, err := lane.RetainJoinBatch(); err == nil {
		release()
		t.Fatal("retirement permitted a new batch")
	}
	budget.mu.Lock()
	held = budget.used
	budget.mu.Unlock()
	release()
	release()
	if held != receiveWindow+joinBatchMemory {
		t.Fatal("the live batch lost its memory before it joined", held)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if budget.used != 0 || lane.input.storage != nil || lane.input.buffer != nil {
		t.Fatal("retirement leaked the original held receive memory", budget.used)
	}
}
