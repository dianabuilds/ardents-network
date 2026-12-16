package channel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

// Occupy the remaining slots with independent local owners. Returning one
// claim makes exactly one subsequent OPEN eligible in the original session.
func holdRemainingChildren(t *testing.T, budget *Budget, count int) func() {
	t.Helper()
	var release func()
	for range count {
		var err error
		release, err = budget.HoldChild(0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}
	return release
}

func TestSharedChildRefusalPreservesSiblingAndAdmitsNextOPEN(t *testing.T) {
	for _, node := range []bool{false, true} {
		t.Run(capacityCase(node, ardp.PurposeDataJoin), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				local, peer := net.Pipe()
				defer peer.Close()
				end := time.Now().Add(time.Minute)
				budget := NewBudget(4 << 20)
				accepted := make(chan *Lane, 3)
				var prepared []uint32
				var output uint64
				handlers := Handlers{
					PrepareOpen: func(l *Lane, _ []byte) error {
						prepared = append(prepared, l.id)
						return nil
					},
					Open: func(ctx context.Context, l *Lane, _ []byte) error {
						accepted <- l
						<-ctx.Done()
						return nil
					},
					Output: func(n uint64) (time.Time, error) { output += n; return time.Time{}, nil },
				}
				var s *Session
				if node {
					s = PrepareNodeCarrier(t.Context(), local, transport.ClosedCarrierTCP, end, nil, false, budget, handlers)
				} else {
					s = Prepare(t.Context(), local, end, 1<<20, nil, false, budget, handlers)
				}
				s.Start()
				defer s.Close()
				body := capacityBody(end, node, ardp.PurposeDataJoin)
				write := func(kind uint8, id uint32, body []byte) {
					t.Helper()
					if err := ardp.WriteFrame(peer, ardp.Frame{Kind: kind, Lane: id, Body: body}); err != nil {
						t.Fatal(err)
					}
				}
				write(ardp.KindOpen, 1, body)
				sibling := <-accepted
				releaseOne := holdRemainingChildren(t, budget, 1023)
				write(ardp.KindOpen, 3, body)
				// Leave the refusal blocked in physical output. The sole reader
				// must still discard late input and deliver the sibling's EOF.
				write(ardp.KindBytes, 3, []byte{42})
				write(ardp.KindEOF, 1, nil)
				synctest.Wait()
				var b [1]byte
				if _, err := sibling.Read(b[:]); err != io.EOF {
					t.Fatal("sibling lost its directional EOF", err)
				}
				s.mu.Lock()
				used := s.used
				intact := s.last == 3 && s.live == 1 && s.reservedControls == 0 && len(s.lanes) == 1 &&
					s.lanes[1] == sibling && sibling.credit == Window && sibling.receive == Window &&
					s.active != nil && s.active.id == 3 && s.active.credit == 0 && s.active.receive == 0 &&
					s.controlQueued == 17 && s.queued == 0
				s.mu.Unlock()
				// Two OPENs, late BYTES(1), sibling EOF, and the attempted CLOSE(1).
				wantUsed := uint64(2*(ardp.HeaderSize+len(body)) + 17 + 16 + 17)
				if !intact || used != wantUsed || output != 17 || len(prepared) != 1 || len(accepted) != 0 {
					t.Fatalf("refused OPEN changed ownership or accounting: intact=%v used=%d/%d output=%d prepared=%v", intact, used, wantUsed, output, prepared)
				}
				assertCapacityBudget(t, budget, 1024)
				wantClose := []byte{'A', 'R', 'D', 'P', 0, 3, 9, 0, 0, 0, 0, 3, 0, 0, 0, 1, 1}
				raw := make([]byte, len(wantClose))
				if _, err := io.ReadFull(peer, raw); err != nil || !bytes.Equal(raw, wantClose) {
					t.Fatalf("refusal frame %x, error %v", raw, err)
				}
				written := make(chan error, 1)
				go func() { _, err := sibling.Write([]byte("ok")); written <- err }()
				frame, err := ardp.ReadFrame(peer)
				if err != nil || frame.Kind != ardp.KindBytes || frame.Lane != 1 || string(frame.Body) != "ok" {
					t.Fatal("original sibling lost reverse output", frame, err)
				}
				if err := <-written; err != nil {
					t.Fatal(err)
				}
				releaseOne()
				write(ardp.KindOpen, 5, body)
				if next := <-accepted; next.id != 5 || len(prepared) != 2 || prepared[0] != 1 || prepared[1] != 5 {
					t.Fatal("later OPEN did not acquire the freed claim", next.id, prepared)
				}
				assertCapacityBudget(t, budget, 1024)
			})
		})
	}
}

func TestSharedChildRefusalWithFullControlQueueConsumesID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		end := time.Now().Add(time.Minute)
		budget := NewBudget(1 << 20)
		releaseOne := holdRemainingChildren(t, budget, 1024)
		s := Prepare(t.Context(), local, end, 1<<20, nil, false, budget, Handlers{
			Open: func(context.Context, *Lane, []byte) error { t.Error("refused ID reached handler"); return nil },
		})
		// Model an occupied control reservation with no room for a 17-byte CLOSE.
		s.controlQueued = (16 << 10) - 16
		s.Start()
		defer s.Close()
		f := ardp.Frame{Kind: ardp.KindOpen, Lane: 1, Body: capacityBody(end, false, ardp.PurposeDataJoin)}
		if err := ardp.WriteFrame(peer, f); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if !s.Live() || s.last != 1 || s.live != 0 || s.used != 65 || len(s.output) != 0 || s.writing || s.controlQueued != (16<<10)-16 {
			t.Fatal("full control queue blocked the reader or lost the local refusal")
		}
		s.controlQueued = 0
		releaseOne()
		if err := ardp.WriteFrame(peer, f); err != nil {
			t.Fatal(err)
		}
		<-s.Done()
		if s.Close() == nil || s.PhysicalFailure() != nil || s.used != 130 || s.live != 0 {
			t.Fatal("repeated OPEN escaped the monotonic ID check")
		}
	})
}

func TestSharedChildRefusalLeavesControlSpaceForAdmittedCLOSE(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		end := time.Now().Add(time.Minute)
		budget := NewBudget(1 << 20)
		accepted := make(chan *Lane, 1)
		workDone := make(chan struct{})
		s := New(t.Context(), local, end, 1<<20, nil, false, budget, func(ctx context.Context, l *Lane, _ []byte) error {
			accepted <- l
			select {
			case <-ctx.Done():
			case <-workDone:
			}
			return nil
		})
		defer s.Close()
		body := capacityBody(end, false, ardp.PurposeDataJoin)
		open := func(id uint32) {
			t.Helper()
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindOpen, Lane: id, Body: body}); err != nil {
				t.Fatal(err)
			}
		}
		readClose := func(id uint32, status byte) {
			t.Helper()
			frame, err := ardp.ReadFrame(peer)
			if err != nil || frame.Kind != ardp.KindClose || frame.Lane != id || !bytes.Equal(frame.Body, []byte{status}) {
				t.Fatal("unexpected terminal frame", frame, err)
			}
		}
		open(1)
		sibling := <-accepted
		holdRemainingChildren(t, budget, 1023)
		open(3)
		synctest.Wait() // This CLOSE has entered the physical pipe.
		open(5)
		open(7)
		synctest.Wait()
		s.mu.Lock()
		last, charged, queued := s.last, s.controlQueued, len(s.output)
		active := s.active != nil && s.active.id == 3
		s.mu.Unlock()
		if last != 7 || charged != 17 || queued != 0 || !active {
			t.Fatalf("pending refusals took extra turns: last=%d control=%d queued=%d", last, charged, queued)
		}

		// Model other admitted control reservations, leaving exactly the
		// final 17 bytes for this sibling's complete terminal frame.
		const occupied = 16<<10 - 2*17
		s.mu.Lock()
		s.controlQueued += occupied
		s.mu.Unlock()
		close(workDone) // The receiving handler now emits its original CLOSE(0).
		synctest.Wait()
		s.mu.Lock()
		admitted := s.controlQueued == 16<<10 && len(s.output) == 1 && s.output[0].lane == sibling
		s.mu.Unlock()
		if !admitted || !s.Live() {
			t.Fatal("admitted CLOSE could not reserve the last control bytes")
		}
		readClose(3, 1)
		readClose(1, 0)
		synctest.Wait()
		s.mu.Lock()
		returned := s.controlQueued == occupied && s.live == 0
		s.mu.Unlock()
		if !returned || !s.Live() {
			t.Fatal("completed writers did not return their exact reservations")
		}
		holdRemainingChildren(t, budget, 1) // Replace the returned sibling slot.
		open(9)
		synctest.Wait()
		s.mu.Lock()
		skipped := s.last == 9 && s.controlQueued == occupied && !s.writing && len(s.output) == 0
		s.controlQueued -= occupied
		s.mu.Unlock()
		if !skipped {
			t.Fatal("optional reply took space already in use by ordinary controls")
		}
		open(11)
		readClose(11, 1)
		synctest.Wait()
		s.mu.Lock()
		empty := s.controlQueued == 0 && s.live == 0
		s.mu.Unlock()
		if !empty || !s.Live() {
			t.Fatal("empty control queue did not become available again")
		}
	})
}

func TestSharedChildRefusalJoinsStartedPhysicalFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		end := time.Now().Add(time.Minute)
		budget := NewBudget(1 << 20)
		holdRemainingChildren(t, budget, 1024)
		raw, err := ardp.EncodeFrame(ardp.Frame{Kind: ardp.KindOpen, Lane: 1, Body: capacityBody(end, false, ardp.PurposeDataJoin)})
		if err != nil {
			t.Fatal(err)
		}
		conn := newLifecycleConn(true)
		conn.input = bytes.NewReader(raw)
		conn.partial = errors.New("original partial refusal write")
		conn.writeIgnoresClose = true
		s := New(t.Context(), conn, end, 1<<20, nil, false, budget, func(context.Context, *Lane, []byte) error {
			t.Error("refused child reached handler")
			return nil
		})
		synctest.Wait()
		if len(conn.writes) != 1 || !conn.writeEnd.Equal(time.Now().Add(time.Second)) {
			close(conn.writeGate)
			_ = s.Close()
			t.Fatal("refusal did not start within the original cleanup bound")
		}
		joined := make(chan error, 1)
		go func() { joined <- s.Close() }()
		synctest.Wait()
		early := len(joined) != 0
		close(conn.writeGate)
		result := <-joined
		var failure *physicalWriteFailure
		if early || !errors.Is(result, conn.partial) || !errors.As(s.PhysicalFailure(), &failure) ||
			failure.owner != s || failure.kind != ardp.KindClose || !errors.Is(failure, conn.partial) || s.Close() != result {
			t.Fatal("original session lost its physical CLOSE result", result, s.PhysicalFailure())
		}
		assertCapacityBudget(t, budget, 1024)
	})
}

func TestSharedChildRefusalExpiresInQueueAtOPENDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		parentEnd := time.Now().Add(time.Minute)
		openEnd := time.Now().Add(time.Second)
		time.Sleep(750 * time.Millisecond)
		budget := NewBudget(1 << 20)
		holdRemainingChildren(t, budget, 1023)
		s := New(t.Context(), local, parentEnd, 1<<20, nil, false, budget, func(context.Context, *Lane, []byte) error {
			t.Error("refused child reached handler")
			return nil
		})
		defer s.Close()
		// An active data turn holds the writer while ordinary control is idle.
		data := lifecycleLane(t, s, 1)
		release := holdOutput(t, data, ardp.Frame{Kind: ardp.KindBytes, Lane: data.id, Body: []byte{1}})
		defer release()
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindOpen, Lane: 3, Body: capacityBody(openEnd, false, ardp.PurposeDataJoin)}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		s.mu.Lock()
		queued := len(s.output) == 1 && s.controlQueued == 17
		s.mu.Unlock()
		if !queued {
			t.Fatal("unemitted refusal did not retain a control turn")
		}
		time.Sleep(time.Until(openEnd))
		synctest.Wait()
		s.mu.Lock()
		expired := len(s.output) == 0 && s.controlQueued == 0 && s.used == 65
		s.mu.Unlock()
		if !expired || !s.Live() {
			t.Fatal("expired refusal retained its turn, charged output or retired the parent")
		}
	})
}

func TestSharedChildRefusalRetainsOutputAuthorityLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer peer.Close()
		end := time.Now().Add(time.Minute)
		budget := NewBudget(1 << 20)
		holdRemainingChildren(t, budget, 1024)
		lost := errors.New("authority lost after OPEN")
		observed := 0
		s := New(t.Context(), local, end, 1<<20, func() error {
			observed++
			if observed > 1 {
				return lost
			}
			return nil
		}, false, budget, func(context.Context, *Lane, []byte) error {
			t.Error("refused child reached handler")
			return nil
		})
		defer s.Close()
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindOpen, Lane: 1, Body: capacityBody(end, false, ardp.PurposeDataJoin)}); err != nil {
			t.Fatal(err)
		}
		<-s.Done()
		if !errors.Is(s.Close(), lost) || s.PhysicalFailure() != nil || s.last != 1 || s.used != 65 {
			t.Fatal("output after authority loss or original refusal lost", s.Close(), s.used)
		}
	})
}
