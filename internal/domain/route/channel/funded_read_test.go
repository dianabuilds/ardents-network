package channel

import (
	"bytes"
	"encoding/binary"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func TestFundedReadReturnsOnlyConsumedCreditAfterRefill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn, peer := net.Pipe()
		ctx := t.Context()
		const allowance = 1 << 20
		session, lane, err := PrepareJoined(ctx, conn, time.Now().Add(time.Minute), allowance, nil, NewBudget(4<<20))
		if err != nil {
			t.Fatal(err)
		}
		session.Start()
		defer session.Close()
		defer peer.Close()

		payload := append(bytes.Repeat([]byte{1}, int(Window/2)), bytes.Repeat([]byte{2}, int(Window/2))...)
		for offset := 0; offset < len(payload); offset += ardp.MaximumBodySize {
			body := payload[offset:min(offset+ardp.MaximumBodySize, len(payload))]
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body}); err != nil {
				t.Fatal(err)
			}
		}
		const frameCount = int(Window) / ardp.MaximumBodySize
		remaining := uint64(allowance - len(payload) - frameCount*ardp.HeaderSize)
		equalRemaining := func(want uint64) bool {
			return session.HasRemaining(want) && !session.HasRemaining(want+1)
		}
		synctest.Wait()
		if !equalRemaining(remaining) {
			t.Fatal("original input debit differs")
		}
		// Keep less than one CREDIT frame on the original account. The
		// already consumed bytes must remain earned until this budget changes.
		session.mu.Lock()
		session.limit = session.used + 1
		session.mu.Unlock()
		remaining = 1

		started := make(chan struct{})
		gate := make(chan struct{})
		release := sync.OnceFunc(func() { close(gate) })
		defer release()
		funded := func() bool {
			select {
			case <-gate:
				return true
			default:
				return false
			}
		}
		markStarted := sync.OnceFunc(func() { close(started) })
		fund := func() (ReadFunding, error) {
			markStarted()
			return successfulReadFunding(gate), nil
		}
		got := make([]byte, len(payload))
		drained := make(chan error, 1)
		go func() {
			for offset := 0; offset < len(got); {
				n, err := lane.ReadFunded(got[offset:offset+int(Window/2)], funded, fund)
				if err != nil || n != int(Window/2) {
					t.Errorf("drain returned %d bytes, %v", n, err)
					drained <- err
					return
				}
				offset += n
			}
			drained <- nil
		}()
		synctest.Wait()
		select {
		case err := <-drained:
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatal("accepted input changed", err)
			}
		default:
			t.Fatal("accepted input could not drain across CREDIT thresholds")
		}
		if !equalRemaining(remaining) {
			t.Fatal("local drain charged an outgoing frame")
		}
		session.mu.Lock()
		pending, queued, buffered := lane.pendingCredit, lane.queuedCredit, lane.input.size()
		session.mu.Unlock()
		if pending+queued != Window || buffered != 0 {
			t.Fatal("deferred grants became queued, or input remained", pending, queued, buffered)
		}

		// The first observation passed. A concurrent debit can cross the
		// low-water mark before this empty read selects the deferred grant.
		firstCheck := true
		checkThenFund := func() (ReadFunding, error) {
			if firstCheck {
				firstCheck = false
				return nil, nil
			}
			return fund()
		}
		next := make(chan error, 1)
		go func() {
			var one [1]byte
			n, err := lane.ReadFunded(one[:], funded, checkThenFund)
			if err == nil && (n != 1 || one[0] != 3) {
				t.Errorf("fresh input after refill: %d bytes %v", n, one)
			}
			next <- err
		}()
		synctest.Wait()
		select {
		case <-started:
		default:
			t.Fatal("empty read did not recheck funding before the deferred grant")
		}
		if !equalRemaining(remaining) {
			t.Fatal("waiting for funds charged CREDIT")
		}
		session.mu.Lock()
		session.limit += 1 << 20
		session.signalPaidOutputLocked()
		session.mu.Unlock()
		remaining += 1 << 20
		release()
		var granted uint32
		var frames uint64
		for granted < Window {
			grant, err := ardp.ReadFrame(peer)
			if err != nil || grant.Kind != ardp.KindCredit || grant.Lane != 1 || len(grant.Body) != 4 {
				t.Fatal("wire grant differs from the bytes consumed", grant, err)
			}
			granted += binary.BigEndian.Uint32(grant.Body)
			frames++
		}
		if granted != Window || !equalRemaining(remaining-frames*(ardp.HeaderSize+4)) {
			t.Fatal("physical CREDIT was not debited exactly once")
		}
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte{3}}); err != nil {
			t.Fatal(err)
		}
		if err := <-next; err != nil {
			t.Fatal("empty read did not resume", err)
		}
	})
}

type successfulReadFunding <-chan struct{}

func (f successfulReadFunding) Done() <-chan struct{} { return f }
func (successfulReadFunding) Err() error              { return nil }
