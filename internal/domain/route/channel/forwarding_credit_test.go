package channel

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func TestForwardingWindowReturnsAfterFinalConsumerJoins(t *testing.T) {
	end := time.Now().Add(5 * time.Second).UTC().Truncate(time.Second)
	one, other := net.Pipe()
	defer one.Close()
	defer other.Close()
	peerDone := make(chan struct{})
	defer close(peerDone)
	finishOriginal := make(chan struct{})
	allowFinish := sync.OnceFunc(func() { close(finishOriginal) })
	defer allowFinish()
	opened := make(chan *Lane, 2)
	remote := Handlers{Open: func(_ context.Context, lane *Lane, _ []byte) error {
		opened <- lane
		if lane.id == 1 {
			<-finishOriginal
			return errors.New("original forwarding consumer exited")
		}
		<-peerDone
		return nil
	}}
	setup := func(conn net.Conn, handlers Handlers) (*Session, *Budget) {
		reserve := uint64(ardp.ForwardingWindow)
		queues := NewBudget(4 << 20)
		token, err := queues.ReserveForwardingReceive()
		if err != nil || queues.used != reserve {
			t.Fatal("receive capacity was not funded", queues.used, err)
		}
		s := Prepare(t.Context(), conn, end, 16<<20, nil, false, queues, handlers)
		if err := s.UseForwardingReceive(token); err != nil {
			t.Fatal(err)
		}
		token.Release()
		if queues.used != reserve {
			t.Fatal("a transferred reservation was returned before join")
		}
		if _, err := NewBudget(reserve - 1).ReserveForwardingReceive(); err == nil {
			t.Fatal("an unfunded window was granted")
		}
		s.Start()
		return s, queues
	}
	left, leftBudget := setup(one, Handlers{})
	right, rightBudget := setup(other, remote)
	t.Cleanup(func() {
		_ = left.Close()
		_ = right.Close()
		if leftBudget.used != 0 || rightBudget.used != 0 {
			t.Error("joined parents retained queue reservations")
		}
	})
	body := ardp.EncodeOpen(ardp.Open{
		RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: uint8(ardp.PurposeDataJoin), Deadline: end,
	}, false)
	bulk, err := left.Open(t.Context(), t.Context(), body)
	if err != nil {
		t.Fatal(err)
	}
	bulkPeer := <-opened
	second, err := left.Open(t.Context(), t.Context(), body)
	if err != nil {
		t.Fatal(err)
	}
	secondPeer := <-opened
	right.mu.Lock()
	funded := right.forwardingLane == bulkPeer
	right.mu.Unlock()
	// More than a whole ordinary window must be physically accepted before
	// the peer's Application consumes anything.
	size := int(Window) * 2
	if n, err := bulk.Write(make([]byte, size)); n != size || err != nil {
		t.Fatal("bulk child stopped at the ordinary window", n, err)
	}
	left.mu.Lock()
	bulkWindow, siblingWindow := bulk.sendWindow, second.sendWindow
	left.mu.Unlock()
	if !funded || bulkWindow != ardp.ForwardingWindow || siblingWindow != Window {
		t.Fatal("the funded window reached a sibling or did not reach its child", bulkWindow, siblingWindow)
	}
	if _, err := io.ReadFull(bulkPeer, make([]byte, size)); err != nil {
		t.Fatal(err)
	}
	joined := make(chan struct{})
	if err := bulkPeer.RetainUntilFinish(func() { close(joined) }); err != nil {
		t.Fatal(err)
	}
	const parked = "bytes accepted while the original still owned the funded window"
	if _, err := second.Write([]byte(parked)); err != nil {
		t.Fatal(err)
	}
	const tail = "unread input left by the original handler"
	if _, err := bulk.Write([]byte(tail)); err != nil {
		t.Fatal(err)
	}
	if err := bulk.Close(); err != nil {
		t.Fatal(err)
	}
	bulk.Finish()
	right.mu.Lock()
	stillFunded := right.forwardingLane == bulkPeer && !bulkPeer.finished && secondPeer.receiveWindow == Window
	right.mu.Unlock()
	if !stillFunded {
		t.Fatal("peer close returned the original credit before the receiving owner joined")
	}
	allowFinish()
	select {
	case <-joined:
	case <-time.After(time.Until(end)):
		t.Fatal("original receiving work did not join")
	}
	right.mu.Lock()
	returned := right.forwardingLane == nil && bulkPeer.finished && bulkPeer.input.size() == 0 &&
		right.queued == uint64(len(parked)) && secondPeer.receiveWindow == Window
	right.mu.Unlock()
	if !returned {
		t.Fatal("joined handler kept unread bytes pinned to its parent's window")
	}
	got := make([]byte, len(parked))
	if _, err := io.ReadFull(secondPeer, got); err != nil || string(got) != parked {
		t.Fatal("promoted child changed its already buffered bytes", err)
	}
	if n, err := second.Write(make([]byte, size)); n != size || err != nil {
		t.Fatal("already open child stopped at the ordinary window after join", n, err)
	}
	if _, err := io.ReadFull(secondPeer, make([]byte, size)); err != nil {
		t.Fatal(err)
	}
	right.queues.mu.Lock()
	retained := right.queues.used
	right.queues.mu.Unlock()
	if retained != uint64(ardp.ForwardingWindow) {
		t.Fatal("moving the funded window retained a second receive charge", retained)
	}
}

func TestFinishedForwardingChildKeepsWindowUntilPhysicalInputJoins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
		budget := NewBudget(4 << 20)
		receive, err := budget.ReserveForwardingReceive()
		if err != nil {
			t.Fatal(err)
		}
		session := Prepare(t.Context(), local, end, 1<<20, nil, false, budget, Handlers{})
		defer session.Close()
		if err := session.UseForwardingReceive(receive); err != nil {
			t.Fatal(err)
		}
		body := ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: uint8(ardp.PurposeDataJoin), Deadline: end}, false)
		original, err := session.newChildLocked(1, body)
		if err != nil {
			t.Fatal(err)
		}
		sibling, err := session.newChildLocked(3, body)
		if err != nil {
			t.Fatal(err)
		}
		session.next = 5
		if original == nil || sibling == nil || session.forwardingLane != original {
			t.Fatal("original funded lane was not prepared")
		}
		frame, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte{34, 15}})
		if err != nil {
			t.Fatal(err)
		}
		session.Start()
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte("unread")}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if _, err := peer.Write(frame[:len(frame)-1]); err != nil {
			t.Fatal(err)
		}
		original.Seal()
		original.FinishDiscardInput()
		session.mu.Lock()
		pinned := session.forwardingLane == original && original.input.reading && original.input.size() == 0 &&
			session.queued == 0 && !session.borrowForwardingWindowLocked(sibling)
		session.mu.Unlock()
		if _, err := peer.Write(frame[len(frame)-1:]); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		session.mu.Lock()
		reused := session.borrowForwardingWindowLocked(sibling) && sibling.input.size() == 0 && session.queued == 0
		session.mu.Unlock()
		if !pinned || !reused {
			t.Fatal("body in flight lost its original window or entered the next lane", pinned, reused)
		}
		if err := session.Close(); err != nil || budget.used != 0 {
			t.Fatal("joined session retained the original reserve", err, budget.used)
		}
	})
}
