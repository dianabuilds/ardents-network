package channel

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// Mechanical scheduling fixtures start from consumed, queued credit rather
// than minting it by calling the physical frame writer. No authority is supplied.
func writeConsumedCredit(s *Session, l *Lane, frame ardp.Frame, terminal bool) error {
	if frame.Kind == ardp.KindCredit {
		s.mu.Lock()
		l.queuedCredit += binary.BigEndian.Uint32(frame.Body)
		s.mu.Unlock()
	}
	return s.write(l, frame, terminal)
}

// Consume genuine peer frames below the batching threshold. These bytes grant
// no new receive credit until a subsequent read fills the batch.
func consumeBeforeCredit(t *testing.T, peer net.Conn, lane *Lane, count int) {
	t.Helper()
	for count > 0 {
		body := bytes.Repeat([]byte{42}, min(count, ardp.MaximumBodySize))
		sent := make(chan error, 1)
		go func() { sent <- ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: lane.id, Body: body}) }()
		got := make([]byte, len(body))
		if _, err := io.ReadFull(lane, got); err != nil || !bytes.Equal(got, body) {
			t.Fatal("prior consumption failed", err)
		}
		if err := <-sent; err != nil {
			t.Fatal(err)
		}
		count -= len(body)
	}
}

type creditBatchConn struct {
	net.Conn
	credits     atomic.Int32
	creditBytes atomic.Uint32
}

func TestExpandedForwardingCreditBatchesUntilPeerNeedsMore(t *testing.T) {
	lane := &Lane{
		s: &Session{ctx: t.Context()}, forwardingChild: true,
		receiveWindow: ardp.ForwardingWindow, receive: ardp.ForwardingWindow,
	}
	lane.s.forwardingLane = lane
	lane.pendingCredit = Window / 2
	if lane.readCreditDueLocked() {
		t.Fatal("expanded Forwarding window returned its old half-window grant")
	}
	lane.pendingCredit = Window
	if !lane.readCreditDueLocked() {
		t.Fatal("full grant was held")
	}
	lane.pendingCredit, lane.receive = 1, ardp.MaximumBodySize+1
	if lane.readCreditDueLocked() {
		t.Fatal("returned a partial grant while a maximum body still fits")
	}
	lane.receive--
	if !lane.readCreditDueLocked() {
		t.Fatal("peer could no longer send a maximum body and the grant was held")
	}
	lane.pendingCredit = 0
	if lane.readCreditDueLocked() {
		t.Fatal("selected an empty grant")
	}
	lane.s.forwardingLane = nil
	lane.pendingCredit = Window / 2
	if !lane.readCreditDueLocked() {
		t.Fatal("ordinary lane lost its original batching threshold")
	}
}

func TestExpandedForwardingDrainDoesNotSendPartialCreditAfterEOF(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		observed := &creditBatchConn{Conn: local}
		end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
		budget := NewBudget(4 << 20)
		reserve, err := budget.ReserveForwardingReceive()
		if err != nil {
			t.Fatal(err)
		}
		session := Prepare(t.Context(), observed, end, 1<<20, nil, false, budget, Handlers{})
		defer session.Close()
		if err := session.UseForwardingReceive(reserve); err != nil {
			t.Fatal(err)
		}
		lane, err := session.newChildLocked(1, ardp.EncodeOpen(ardp.Open{
			RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: uint8(ardp.PurposeDataJoin), Deadline: end,
		}, false))
		if err != nil || session.forwardingLane != lane {
			t.Fatal("funded lane unavailable", err)
		}
		session.Start()
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte("tail")}); err != nil {
			t.Fatal(err)
		}
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindEOF, Lane: 1}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		var single [1]byte
		for _, want := range []byte("tail") {
			n, err := lane.Read(single[:])
			if err != nil || n != 1 || single[0] != want {
				t.Fatal("invalid drain", n, single[0], err)
			}
			synctest.Wait()
		}
		if n, err := lane.Read(single[:]); n != 0 || err != io.EOF {
			t.Fatal("missing EOF after draining", n, err)
		}
		if observed.credits.Load() != 0 {
			t.Fatal("draining sent a CREDIT on the ended direction")
		}
		if err := session.Close(); err != nil || budget.used != 0 {
			t.Fatal("drain retained the reserved window", err, budget.used)
		}
	})
}

func (c *creditBatchConn) Write(raw []byte) (int, error) {
	if len(raw) == ardp.HeaderSize+4 && raw[6] == ardp.KindCredit {
		c.credits.Add(1)
		c.creditBytes.Add(binary.BigEndian.Uint32(raw[ardp.HeaderSize:]))
	}
	return c.Conn.Write(raw)
}

func TestCreditBatchMakesProgressAcrossWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := net.Pipe()
		observed := &creditBatchConn{Conn: b}
		end := time.Now().Add(time.Minute)
		left, writer, err := newJoinedSession(t.Context(), a, end, 4<<20, nil, NewBudget(4<<20))
		if err != nil {
			t.Fatal(err)
		}
		right, reader, err := newJoinedSession(t.Context(), observed, end, 4<<20, nil, NewBudget(4<<20))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.Close(); _ = b.Close(); _ = left.Close(); _ = right.Close() })
		body := bytes.Repeat([]byte{17}, 3*int(Window)+17)
		sent := make(chan error, 1)
		go func() {
			_, err := writer.Write(body)
			if err == nil {
				err = writer.CloseWrite()
			}
			sent <- err
		}()
		// Tiny consumer reads must not each produce a control frame.
		var got bytes.Buffer
		buffer := make([]byte, 37)
		for {
			n, err := reader.Read(buffer)
			got.Write(buffer[:n])
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := <-sent; err != nil || !bytes.Equal(got.Bytes(), body) {
			t.Fatal("batched credit stalled or changed bytes", err)
		}
		synctest.Wait()
		granted := observed.creditBytes.Load()
		if count := observed.credits.Load(); count < 3 || count > 6 ||
			granted > uint32(len(body)) || uint32(len(body))-granted >= Window/2 {
			t.Fatal("credit was lost or fragmented per read", count, granted)
		}
	})
}

func TestCreditBatchPendingConsumptionDoesNotGrantPeerBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		s, lane, err := newJoinedSession(t.Context(), local, time.Now().Add(time.Minute), 4<<20, nil, NewBudget(4<<20))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = peer.Close(); _ = s.Close() })
		consumeBeforeCredit(t, peer, lane, int(Window/2)-1)
		// The peer has only its unspent initial credit, although the queue was
		// consumed. Fill exactly that remainder, then attempt one extra byte.
		for remaining := int(Window/2) + 1; remaining > 0; {
			body := make([]byte, min(remaining, ardp.MaximumBodySize))
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: lane.id, Body: body}); err != nil {
				t.Fatal(err)
			}
			remaining -= len(body)
		}
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: lane.id, Body: []byte{1}}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case <-s.Done():
		default:
			t.Fatal("unemitted CREDIT authorized extra input")
		}
	})
}

func TestCreditBatchQueuedOutputDoesNotGrantPeerBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		s, lane, err := newJoinedSession(t.Context(), local, time.Now().Add(time.Minute), 4<<20, nil, NewBudget(4<<20))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = peer.Close(); _ = s.Close() })
		consumeBeforeCredit(t, peer, lane, int(Window/2)-1)
		// A sibling retains the physical turn before this CREDIT can start.
		sibling := lifecycleLane(t, s, 3)
		release := holdOutput(t, sibling, ardp.Frame{Kind: ardp.KindBytes, Lane: 3, Body: []byte{2}})
		defer release()
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: lane.id, Body: []byte{42}}); err != nil {
			t.Fatal(err)
		}
		consumed := make(chan error, 1)
		go func() { var body [1]byte; _, err := lane.Read(body[:]); consumed <- err }()
		synctest.Wait()
		if err := <-consumed; err != nil {
			t.Fatal("accepted input depends on queued output", err)
		}
		s.mu.Lock()
		queued := lane.queuedCredit == Window/2 && lane.pendingCredit == 0
		s.mu.Unlock()
		if !queued {
			t.Fatal("CREDIT did not wait for its physical turn")
		}
		for remaining := int(Window / 2); remaining > 0; {
			body := make([]byte, min(remaining, ardp.MaximumBodySize))
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: lane.id, Body: body}); err != nil {
				t.Fatal(err)
			}
			remaining -= len(body)
		}
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: lane.id, Body: []byte{1}}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case <-s.Done():
		default:
			t.Fatal("queued CREDIT authorized extra input")
		}
		s.mu.Lock()
		cause := s.failure
		s.mu.Unlock()
		if cause == nil || cause.Error() != "route receive credit exhausted" {
			t.Fatal("peer credit violation disappeared from original outcome", cause)
		}
	})
}
