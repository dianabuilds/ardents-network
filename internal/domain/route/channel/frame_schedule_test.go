package channel

import (
	"bytes"
	"context"
	"net"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func TestFrameScheduleControlAlternatesWithRoundRobinData(t *testing.T) {
	physical := newLifecycleConn(true)
	s := New(context.Background(), physical, time.Now().Add(5*time.Second), 32<<20, nil, false, &Budget{maximum: 64 << 20}, nil)
	defer s.Close()
	first := lifecycleLane(t, s, 1)
	results := make(chan error, 5)
	go func() { _, err := first.Write([]byte("first")); results <- err }()
	select {
	case <-physical.writes:
	case <-time.After(time.Second):
		t.Fatal("initial physical frame absent")
	}
	for index, id := range []uint32{5, 3, 7, 9} {
		l := lifecycleLane(t, s, id)
		go func() {
			var err error
			if l.id < 7 {
				_, err = l.Write([]byte("data"))
			} else {
				err = writeConsumedCredit(s, l, ardp.Frame{Kind: ardp.KindCredit, Lane: l.id, Body: []byte{0, 0, 0, 1}}, false)
			}
			results <- err
		}()
		deadline := time.Now().Add(time.Second)
		for {
			s.mu.Lock()
			queued := len(s.output)
			s.mu.Unlock()
			if queued == index+1 {
				break
			}
			if !time.Now().Before(deadline) {
				t.Fatal("writer did not enter bounded queue")
			}
			runtime.Gosched()
		}
	}
	close(physical.writeGate)
	for range 5 {
		if err := lifecycleResult(t, results); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []uint32{7, 3, 9, 5} {
		select {
		case raw := <-physical.writes:
			frame, err := ardp.ReadFrame(bytes.NewReader(raw))
			if err != nil || frame.Lane != want {
				t.Fatalf("want lane %d, got %+v %v", want, frame, err)
			}
		case <-time.After(time.Second):
			t.Fatal("queued frame starved")
		}
	}
	s.mu.Lock()
	outbound, control := s.outbound, s.controlQueued
	writing := s.writing
	retained := false
	for _, turn := range s.output[:cap(s.output)] {
		retained = retained || turn != nil
	}
	s.mu.Unlock()
	if outbound != 0 || control != 0 {
		t.Fatalf("output accounting leaked: %d %d", outbound, control)
	}
	if writing || retained {
		t.Fatalf("output still owns a frame: writing=%v retained=%v", writing, retained)
	}
}

func TestPreparedDataKeepsTurnDuringSiblingOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		conn, peer := net.Pipe()
		observations := make(chan chan struct{})
		check := func() error {
			done := make(chan struct{})
			select {
			case observations <- done:
			case <-ctx.Done():
				return ctx.Err()
			}
			select {
			case <-done:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		s := Prepare(ctx, conn, time.Now().Add(time.Second), 1<<20, check, false, NewBudget(4<<20), Handlers{})
		defer s.Close()
		defer peer.Close()
		defer cancel()
		slow, fast := lifecycleLane(t, s, 1), lifecycleLane(t, s, 3)
		end := time.Now().Add(60 * time.Millisecond)
		if err := slow.SetWriteDeadline(end); err != nil {
			t.Fatal(err)
		}
		type result struct {
			n   int
			err error
		}
		write := func(lane *Lane, value byte) <-chan result {
			done := make(chan result, 1)
			go func() {
				n, err := lane.Write([]byte{value})
				done <- result{n, err}
			}()
			return done
		}
		read := func(lane *Lane, value byte, done <-chan result) {
			t.Helper()
			frame, err := ardp.ReadFrame(peer)
			if err != nil || frame.Kind != ardp.KindBytes || frame.Lane != lane.id || !bytes.Equal(frame.Body, []byte{value}) {
				t.Fatal("unexpected wire output", frame, err)
			}
			if got := <-done; got.n != 1 || got.err != nil {
				t.Fatal("prepared frame did not complete", got)
			}
		}

		data := write(slow, 1)
		first := <-observations
		for value := byte(10); value <= 12; value++ {
			sibling := write(fast, value)
			close(<-observations)
			read(fast, value, sibling)
			time.Sleep(10 * time.Millisecond)
		}
		close(first)
		final := <-observations

		// More work prepares while the data frame's final observation is
		// outstanding. These arrivals cannot push it out of its chosen turn.
		sibling := write(fast, 13)
		close(<-observations)
		synctest.Wait()
		s.mu.Lock()
		reserved := s.writing && s.active == nil && len(s.output) == 1 && s.output[0].lane == fast
		s.mu.Unlock()
		if !reserved {
			t.Fatal("ready sibling displaced the original selected admission")
		}
		time.Sleep(15 * time.Millisecond)
		close(final)
		read(slow, 1, data)
		if now := time.Now(); !now.Before(end) {
			t.Fatal("data missed its original deadline", now, end)
		}
		// The queued sibling also reobserves across the earlier effect.
		close(<-observations)
		read(fast, 13, sibling)
	})
}
