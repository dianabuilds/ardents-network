//go:build join_limits

package channel

import (
	"bytes"
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func relayOpen(purpose ardp.Purpose) []byte {
	return ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: uint8(purpose), Deadline: time.Now().Add(time.Minute)}, false)
}

func relayLeg(t *testing.T, budget *Budget, conn net.Conn, purpose ardp.Purpose) *Lane {
	t.Helper()
	s := Prepare(t.Context(), conn, time.Now().Add(time.Minute), 32<<20, nil, false, budget, Handlers{Relay: true})
	t.Cleanup(func() { _ = s.Close() })
	l, err := s.newChildLocked(1, relayOpen(purpose))
	requireCover(t, err)
	s.next = 3
	l.openEmitted = true
	return l
}

func TestJoinLimitForwardingBoundaries(t *testing.T) {
	for purpose, maximum := range map[ardp.Purpose]int{
		ardp.PurposeDataJoin: 16278, ardp.PurposeForwarding: 16316,
		ardp.PurposeIssuer: 16278, ardp.PurposeAuthorization: 16278,
	} {
		synctest.Test(t, func(t *testing.T) {
			q := NewBudget(4 << 20)
			local, peer := net.Pipe()
			defer peer.Close()
			src := relayLeg(t, q, local, purpose)
			conn := newLifecycleConn(false)
			dst := relayLeg(t, q, conn, purpose)
			dst.credit = uint32(maximum - 1)
			src.s.Start()
			first, next := bytes.Repeat([]byte{1}, maximum), bytes.Repeat([]byte{2}, 17)
			for _, body := range [][]byte{first, next} {
				requireCover(t, ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body}))
			}
			synctest.Wait()
			staging := make([]byte, 16400)
			if _, err := src.Read(staging); err == nil || dst.RelayFrom(io.LimitReader(src, 1)) == nil {
				t.Fatal("accepted stream access or unknown boundary")
			}
			done := make(chan error, 1)
			go func() { done <- dst.RelayFrom(src) }()
			synctest.Wait()
			if src.input.size() != 17 || len(conn.writes) != 0 || dst.s.writing || dst.s.used != 0 || dst.s.outbound != 0 || dst.RelayFrom(src) == nil {
				t.Fatal("split, coalesced, charged or claimed writer early")
			}
			check := func(body []byte) {
				t.Helper()
				f, err := ardp.ReadFrame(bytes.NewReader(<-conn.writes))
				requireCover(t, err)
				if f.Kind != ardp.KindBytes || f.Lane != 1 || !bytes.Equal(f.Body, body) {
					t.Fatal("wrong boundary")
				}
			}
			for _, body := range [][]byte{first, next} {
				dst.s.mu.Lock()
				dst.credit = uint32(len(body))
				dst.signalLocked()
				dst.s.mu.Unlock()
				check(body)
			}
			requireCover(t, ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindEOF, Lane: 1}))
			requireCover(t, <-done)
			if len(conn.writes) != 0 || dst.s.used != uint64(maximum+16+33) || src.s.used != dst.s.used+16 {
				t.Fatal("wire charge including separate EOF", src.s.used, dst.s.used)
			}
			src.FinishDiscardInput()
			dst.FinishDiscardInput()
			if q.used != 0 || q.children != 0 {
				t.Fatal("unfinished relay", q.used, q.children)
			}
		})
	}
}

func TestJoinLimitForwardingRefusesIncomplete(t *testing.T) {
	for purpose, maximum := range map[ardp.Purpose]int{ardp.PurposeDataJoin: 16278, ardp.PurposeForwarding: 16316} {
		for _, size := range []int{15, 16, 16 + maximum - 1, 16 + maximum + 1} {
			synctest.Test(t, func(t *testing.T) {
				q := NewBudget(4 << 20)
				local, peer := net.Pipe()
				src := relayLeg(t, q, local, purpose)
				out := newLifecycleConn(false)
				dst := relayLeg(t, q, out, purpose)
				src.s.Start()
				done := make(chan error, 1)
				go func() { done <- dst.RelayFrom(src) }()
				raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: make([]byte, max(maximum, size-16))})
				requireCover(t, err)
				_, err = peer.Write(raw[:size])
				requireCover(t, err)
				synctest.Wait()
				if size <= 16+maximum && (src.input.size() != 0 || src.s.used != 0 || len(done) != 0) {
					t.Fatal("incomplete body published")
				}
				requireCover(t, peer.Close())
				err = <-done
				if err == nil || size == 16+maximum-1 && !errors.Is(err, io.ErrUnexpectedEOF) || len(out.writes) != 0 || dst.s.used != 0 {
					t.Fatal("unexpected truncated or oversized relay", purpose, size, err)
				}
			})
		}
	}
}

func TestJoinLimitRelayReservationThroughPhysicalReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const claim = 8192 + 16400
		end := time.Now().Add(time.Minute)
		q := NewBudget(2*claim + 17)
		local, peer := net.Pipe()
		defer peer.Close()
		src := relayLeg(t, q, local, ardp.PurposeDataJoin)
		out := newLifecycleConn(true)
		dst := relayLeg(t, q, out, ardp.PurposeDataJoin)
		src.s.Start()
		done := make(chan error, 1)
		go func() { done <- dst.RelayFrom(src) }()
		requireCover(t, ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: []byte{1}}))
		<-out.writes
		_ = src.s.Close()
		synctest.Wait()
		if q.used != 2*claim+17 || q.children != 1 || !src.relay.copying || len(done) != 0 {
			t.Fatal("returned before physical join", q.used)
		}
		close(out.writeGate)
		<-done
		dst.FinishDiscardInput()
		dst.FinishDiscardInput()
		_ = dst.s.Close()
		if q.used != 0 || q.children != 0 || src.s.queued != 0 || dst.s.queued != 0 {
			t.Fatal("duplicate or missing return", q.used)
		}

		tooSmall := NewBudget(claim - 1)
		conn := newLifecycleConn(false)
		parent := PrepareNodeCarrier(t.Context(), conn, end, nil, false, tooSmall, Handlers{Relay: true})
		defer parent.Close()
		if _, err := parent.Open(t.Context(), t.Context(), append(relayOpen(ardp.PurposeDataJoin), 0)); err == nil || tooSmall.used != 0 || tooSmall.children != 0 || len(conn.writes) != 0 || parent.next != 1 {
			t.Fatal("unfunded OPEN", err)
		}
	})
}

func TestJoinLimitRelayMarkerWrap(t *testing.T) {
	r := relayInput{ends: make([]uint64, 1024), limit: 16316}
	for i := 1; i <= 65536; i++ {
		r.publish(i)
	}
	for i := 65536; i > 0; i-- {
		if r.take(i, 16316) != 1 {
			t.Fatal("lost single byte", i)
		}
	}
	for _, size := range []int{16316, 16316, 16316, 16316, 272 + 1, 1, 63, 64, 65} {
		r.publish(size)
		r.publish(size + 1)
		if r.take(size+1, 16316) != size || r.take(1, 16316) != 1 {
			t.Fatal("wrapped boundary", size)
		}
	}
}

func TestJoinLimitRelayPromotesBufferedSibling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		q := NewBudget(64 << 20)
		s := Prepare(t.Context(), local, time.Now().Add(time.Minute), 32<<20, nil, false, q, Handlers{Relay: true})
		defer s.Close()
		window, err := q.ReserveForwardingReceive()
		requireCover(t, err)
		requireCover(t, s.UseForwardingReceive(window))
		first, err := s.newChildLocked(1, relayOpen(ardp.PurposeDataJoin))
		requireCover(t, err)
		second, err := s.newChildLocked(3, relayOpen(ardp.PurposeDataJoin))
		requireCover(t, err)
		second.openEmitted = true
		s.next = 5
		s.Start()
		const funded = 1572864
		const claim = funded/8 + 16400
		for _, body := range []string{"one", "two"} {
			requireCover(t, ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 3, Body: []byte(body)}))
		}
		synctest.Wait()
		if q.used != funded+2*claim+6 || s.forwardingLane != first {
			t.Fatal("sibling not queued on base", q.used)
		}
		first.FinishDiscardInput()
		out := newLifecycleConn(false)
		dst := relayLeg(t, NewBudget(4<<20), out, ardp.PurposeDataJoin)
		done := make(chan error, 1)
		go func() { done <- dst.RelayFrom(second) }()
		grant, err := ardp.ReadFrame(peer)
		requireCover(t, err)
		synctest.Wait()
		if grant.Kind != ardp.KindForwardingCredit || grant.Lane != 3 || s.forwardingLane != second || q.used != funded+claim {
			t.Fatal("promotion", grant.Kind, q.used)
		}
		requireCover(t, ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: 3, Body: []byte("direct")}))
		requireCover(t, ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindEOF, Lane: 3}))
		requireCover(t, <-done)
		for _, want := range []string{"one", "two", "direct"} {
			f, err := ardp.ReadFrame(bytes.NewReader(<-out.writes))
			requireCover(t, err)
			if f.Lane != 1 || f.Kind != ardp.KindBytes || string(f.Body) != want {
				t.Fatal("promotion lost body", want)
			}
		}
		second.FinishDiscardInput()
		if q.used != funded || s.queued != 0 {
			t.Fatal("retained index", q.used)
		}
		_ = s.Close()
		if q.used != 0 {
			t.Fatal("retained loan", q.used)
		}
	})
}

func TestJoinLimitRelayProjectionBeforeOpen(t *testing.T) {
	for purpose, required := range map[ardp.Purpose]int{ardp.PurposeDataJoin: 16294, ardp.PurposeForwarding: 16332} {
		for _, limit := range []int{required - 1, required} {
			conn := cappedJoinConn{newLifecycleConn(false), limit}
			q := NewBudget(4 << 20)
			s := PrepareNodeCarrier(t.Context(), conn, time.Now().Add(time.Minute), nil, false, q, Handlers{Relay: true})
			_, err := s.Open(t.Context(), t.Context(), append(relayOpen(purpose), 0))
			if (err == nil) != (limit == required) || len(conn.writes) != limit-required+1 {
				t.Fatal("wrong physical projection", limit, err)
			}
			_ = s.Close()
			if q.used != 0 || q.children != 0 {
				t.Fatal("leaked failed projection", q.used)
			}
		}
	}
}
