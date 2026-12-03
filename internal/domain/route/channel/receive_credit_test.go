package channel

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func expectReceiveGrant(t *testing.T, peer net.Conn, lane uint32, want uint32) {
	t.Helper()
	frame, err := ardp.ReadFrame(peer)
	if err != nil || frame.Kind != ardp.KindCredit || frame.Lane != lane || binary.BigEndian.Uint32(frame.Body) != want {
		t.Fatal("unexpected wire CREDIT", frame, err)
	}
}

func TestNegotiatedJoinReadProgressDuringCreditWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const offered = 704 << 10
		const block = 32 << 10
		end := time.Now().Add(time.Second)
		parentConn, parentPeer := net.Pipe()
		defer parentPeer.Close()
		queues := NewBudget(offered + joinBatchMemory + joinOutputHeadroom)
		parent := Prepare(t.Context(), parentConn, end, 2<<20, nil, false, queues, Handlers{})
		defer parent.Close()
		offer, err := parent.ReserveJoinReceive()
		if err != nil || offer.Credit() != offered {
			t.Fatal("704 KiB receive offer missing", err)
		}
		defer offer.Release()
		conn, peer := net.Pipe()
		observed := &creditBatchConn{Conn: conn}
		joined, lane, err := parent.PrepareNegotiatedJoined(t.Context(), observed, end, 1<<20, nil, offer, offered)
		if err != nil {
			t.Fatal(err)
		}
		defer joined.Close()
		defer peer.Close()
		joined.Start()
		for _, octet := range []byte{1, 2} {
			raw, err := ardp.EncodeJoinFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: bytes.Repeat([]byte{octet}, block)})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := peer.Write(raw); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		consume := func(octet byte) {
			t.Helper()
			result := make(chan error, 1)
			go func() {
				got := make([]byte, block)
				n, err := lane.ReadFunded(got, func() bool { return true }, func() (ReadFunding, error) {
					return nil, errors.New("unexpected refill")
				})
				if n != block || !bytes.Equal(got, bytes.Repeat([]byte{octet}, block)) {
					err = errors.Join(err, errors.New("delivered bytes differ"))
				}
				result <- err
			}()
			synctest.Wait()
			select {
			case err := <-result:
				if err != nil {
					t.Fatal(err)
				}
			default:
				t.Fatal("consumption waited for the physical CREDIT")
			}
		}
		consume(1)
		if observed.credits.Load() != 1 {
			t.Fatal("the original CREDIT is not in physical output")
		}
		time.Sleep(40 * time.Millisecond)
		consume(2)
		joined.mu.Lock()
		readable, pending := lane.input.size(), lane.pendingCredit
		joined.mu.Unlock()
		if readable != 0 || pending != block || observed.credits.Load() != 1 {
			t.Fatal("second batch did not remain pending during the first physical write", readable, pending, observed.credits.Load())
		}
		expectReceiveGrant(t, peer, lane.id, block)
		expectReceiveGrant(t, peer, lane.id, block)
		synctest.Wait()
		joined.mu.Lock()
		pending, queued, balance := lane.pendingCredit, lane.queuedCredit, lane.receive
		joined.mu.Unlock()
		if pending != 0 || queued != 0 || balance != offered || observed.credits.Load() != 2 {
			t.Fatal("the two writes did not return exactly the consumed credit", pending, queued, balance, observed.credits.Load())
		}
	})
}

func TestReadyCreditPassesSiblingPreparingData(t *testing.T) {
	t.Run("current", func(t *testing.T) { exerciseCreditDuringPreparation(t, false) })
	t.Run("revoked", func(t *testing.T) { exerciseCreditDuringPreparation(t, true) })
}

func exerciseCreditDuringPreparation(t *testing.T, revoke bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		conn, peer := net.Pipe()
		ready, resume := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(resume) })
		var armed atomic.Bool
		var checks atomic.Int32
		var revoked atomic.Bool
		refusal := errors.New("original authority revoked after CREDIT")
		check := func() error {
			checks.Add(1)
			if armed.CompareAndSwap(true, false) {
				close(ready)
				<-resume
			}
			if revoked.Load() {
				return refusal
			}
			return nil
		}
		session := Prepare(t.Context(), conn, time.Now().Add(time.Second), 4<<20, check, false, NewBudget(4<<20), Handlers{})
		defer session.Close()
		defer peer.Close()
		defer release()
		creditLane, sibling := lifecycleLane(t, session, 1), lifecycleLane(t, session, 3)
		session.Start()
		consumeBeforeCredit(t, peer, creditLane, int(Window/2)-1)
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: creditLane.id, Body: []byte{42}}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		before := checks.Load()
		armed.Store(true)
		data := make(chan error, 1)
		go func() { _, err := sibling.Write([]byte{9}); data <- err }()
		<-ready
		var tail [1]byte
		if n, err := creditLane.Read(tail[:]); n != 1 || err != nil || tail[0] != 42 {
			t.Fatal("unexpected consumption", n, err, tail)
		}
		expectReceiveGrant(t, peer, creditLane.id, Window/2)
		time.Sleep(40 * time.Millisecond)
		revoked.Store(revoke)
		release()
		if revoke {
			if err := <-data; !errors.Is(err, refusal) {
				t.Fatal("refreshed preparation lost original refusal", err)
			}
			if _, err := ardp.ReadFrame(peer); err == nil {
				t.Fatal("stale DATA observation authorized physical output")
			}
			if err := session.Close(); !errors.Is(err, refusal) || session.PhysicalFailure() != nil {
				t.Fatal("unemitted refusal did not retain its original cause", err)
			}
			return
		}
		frame, err := ardp.ReadFrame(peer)
		if err != nil || frame.Kind != ardp.KindBytes || frame.Lane != sibling.id || !bytes.Equal(frame.Body, []byte{9}) {
			t.Fatal("unexpected sibling DATA", frame, err)
		}
		if err := <-data; err != nil {
			t.Fatal(err)
		}
		if got := checks.Load() - before; got != 3 {
			t.Fatal("the intervening CREDIT did not require one fresh DATA observation", got)
		}
	})
}
