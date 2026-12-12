package channel

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

func TestIndependentLaneManyCreditWaitsPreserveBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		s := New(t.Context(), local, time.Now().Add(time.Minute), 1<<20, nil, false, NewBudget(4<<20), nil)
		defer func() { _ = peer.Close(); _ = s.Close() }()
		lane := lifecycleLane(t, s, 1)
		s.mu.Lock()
		lane.credit = 0
		s.mu.Unlock()
		const total = 64
		body := bytes.Repeat([]byte{7}, total)
		written := make(chan error, 1)
		go func() { _, err := lane.Write(body); written <- err }()
		peerDone := make(chan struct{})
		go func() {
			defer close(peerDone)
			grant := func() bool {
				return ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindCredit, Lane: 1, Body: binary.BigEndian.AppendUint32(nil, 1)}) == nil
			}
			if !grant() {
				return
			}
			for received := 0; received < total; {
				f, err := ardp.ReadFrame(peer)
				if err != nil {
					return
				}
				if f.Kind == ardp.KindBytes {
					if !bytes.Equal(f.Body, bytes.Repeat([]byte{7}, len(f.Body))) {
						t.Error("peer received corrupted bytes")
					}
					received += len(f.Body)
				}
				if received < total && !grant() {
					return
				}
			}
		}()
		if err := <-written; err != nil {
			t.Fatal(err)
		}
		<-peerDone
	})
}

func admittedCarrierLane(t *testing.T, profile transport.CarrierProfile) (*Lane, net.Conn) {
	t.Helper()
	raw, peer := net.Pipe()
	s := PrepareNodeCarrier(t.Context(), raw, profile, time.Now().Add(time.Minute), nil, false, NewBudget(4<<20), Handlers{})
	s.Start()
	t.Cleanup(func() { _ = peer.Close(); _ = s.Close() })
	lane := lifecycleLane(t, s, 1)
	if err := lane.Admit(lane.Deadline()); err != nil {
		t.Fatal(err)
	}
	return lane, peer
}

func requireCarrierBytes(t *testing.T, peer net.Conn, lane *Lane, want []byte) {
	t.Helper()
	frame, err := ardp.ReadFrame(peer)
	if err != nil || frame.Kind != ardp.KindBytes || frame.Lane != lane.id || !bytes.Equal(frame.Body, want) {
		t.Fatalf("got lane %d kind %d with %d bytes, want lane %d with %d bytes, err %v", frame.Lane, frame.Kind, len(frame.Body), lane.id, len(want), err)
	}
}

func TestNodeCarrierPartialCreditProgress(t *testing.T) {
	for _, test := range []struct {
		name    string
		profile transport.CarrierProfile
		control bool
	}{
		{"nested-control", transport.ClosedCarrierTCP, true},
		{"QUIC-payload", transport.ClosedCarrierQUIC, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				lane, peer := admittedCarrierLane(t, test.profile)
				s := lane.s
				s.mu.Lock()
				lane.credit = 1
				s.mu.Unlock()
				done := make(chan error, 1)
				go func() {
					if test.control {
						done <- writePhysicalOutput(lane, ardp.KindCredit, []byte{1, 2}, nil, true).err
					} else {
						_, err := lane.Write([]byte{1, 2})
						done <- err
					}
				}()
				requireCarrierBytes(t, peer, lane, []byte{1})
				grant := ardp.Frame{Kind: ardp.KindCredit, Lane: lane.id, Body: binary.BigEndian.AppendUint32(nil, 1)}
				if err := ardp.WriteFrame(peer, grant); err != nil {
					t.Fatal(err)
				}
				requireCarrierBytes(t, peer, lane, []byte{2})
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestNodeCarrierWaitsForUnsplitPayloadWithoutHoldingSibling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lane, peer := admittedCarrierLane(t, transport.ClosedCarrierTCP)
		s := lane.s
		sibling := lifecycleLane(t, s, 3)
		send := func(l *Lane, body []byte) <-chan error {
			done := make(chan error, 1)
			go func() { _, err := l.Write(body); done <- err }()
			return done
		}
		width := lane.RecordWriteLimit()
		// Spend four maximum frames, leaving only the header-sized tails.
		if width <= 0 || int(Window)%width == 0 {
			t.Fatal("fixture needs a partial final frame", width)
		}
		body := bytes.Repeat([]byte{19}, width)
		for range int(Window) / width {
			done := send(lane, body)
			requireCarrierBytes(t, peer, lane, body)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		blocked := send(lane, body)
		synctest.Wait()
		s.mu.Lock()
		held, remaining := s.writing, lane.credit
		s.mu.Unlock()
		if held || remaining != Window%uint32(width) {
			t.Fatal("partial window started or charged a frame", held, remaining)
		}
		short := []byte{1, 2}
		ready := send(sibling, short)
		requireCarrierBytes(t, peer, sibling, short)
		if err := <-ready; err != nil {
			t.Fatal(err)
		}
		if err := lane.SetWriteDeadline(time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := <-blocked; !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal("changed deadline did not retire the unstarted frame", err)
		}
		if err := lane.SetWriteDeadline(time.Time{}); err != nil {
			t.Fatal(err)
		}
		blocked = send(lane, body)
		synctest.Wait()
		grant := ardp.Frame{Kind: ardp.KindCredit, Lane: lane.id, Body: binary.BigEndian.AppendUint32(nil, Window/2)}
		if err := ardp.WriteFrame(peer, grant); err != nil {
			t.Fatal(err)
		}
		requireCarrierBytes(t, peer, lane, body)
		if err := <-blocked; err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		left := lane.credit
		s.mu.Unlock()
		if want := remaining + Window/2 - uint32(width); left != want {
			t.Fatalf("credit after grant and one frame = %d, want %d", left, want)
		}
	})
}
