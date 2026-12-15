package hosting

import (
	"context"
	"encoding/binary"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func lanePacket(op byte, seq, amount uint64) (b [17]byte) {
	b[0] = op
	binary.BigEndian.PutUint64(b[1:], seq)
	binary.BigEndian.PutUint64(b[9:], amount)
	return
}

func TestLinePermissionIsBounded(t *testing.T) {
	a, b := lane{remaining: 8}, lane{remaining: 12}
	take := lanePacket(lineWork, 1, 8)
	if err := a.accept(take); err != nil || a.remaining != 0 || b.remaining != 12 {
		t.Fatal("initial debit", err, a.remaining, b.remaining)
	}
	if a.accept(take) != nil || a.remaining != 0 || b.remaining != 12 {
		t.Fatal("duplicate debit")
	}
	if a.accept(lanePacket(lineWork, 1, 7)) == nil || a.accept(lanePacket(lineDrain, 2, 0)) == nil || a.accept(lanePacket(lineJoin, 2, 0)) == nil {
		t.Fatal("changed repeat or premature drain")
	}
	if a.accept(lanePacket(lineDone, 2, 0)) != nil || a.accept(lanePacket(lineWork, 3, 1)) == nil {
		t.Fatal("budget enlarged")
	}
	if a.accept(lanePacket(lineDrain, 3, 0)) != nil || a.accept(lanePacket(lineJoin, 4, 0)) != nil || a.accept(take) == nil {
		t.Fatal("reused lane")
	}
}

func TestLinePermissionBarrier(t *testing.T) {
	for _, n := range []int{1, 16, 64} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		var wg sync.WaitGroup
		var count, armed atomic.Int32
		var users []net.Conn
		var work []uint64
		for range n {
			server, user := net.Pipe()
			users = append(users, server)
			work = append(work, 10)
			wg.Go(func() {
				defer user.Close()
				for _, r := range [][17]byte{lanePacket(lineWork, 1, 10), lanePacket(lineWork, 1, 10), lanePacket(lineDone, 2, 0), lanePacket(lineDrain, 3, 0), lanePacket(lineDrain, 3, 0), lanePacket(lineJoin, 4, 0)} {
					var reply [17]byte
					if r[0] == lineDone {
						count.Add(1)
					}
					if sendPacket(user, r[:]) != nil || receivePacket(user, reply[:]) != nil || r != reply {
						t.Error("lost response")
						return
					}
					if r[0] >= lineDrain && armed.Load() != 1 {
						t.Error("early terminal")
					}
				}
			})
		}
		err := servePermissions(ctx, users, work, func() error {
			if int(count.Load()) != n || armed.Add(1) != 1 {
				return ErrInvalid
			}
			return nil
		})
		cancel()
		wg.Wait()
		if err != nil || armed.Load() != 1 {
			t.Fatal(n, err)
		}
	}
}
func TestLineLosesOneConsumer(t *testing.T) {
	a, b := net.Pipe()
	c, d := net.Pipe()
	defer d.Close()
	_ = b.Close()
	if servePermissions(t.Context(), []net.Conn{a, c}, []uint64{1, 1}, func() error { t.Fatal("armed lost group"); return nil }) == nil {
		t.Fatal("accepted loss")
	}
}

func TestPhysicalUsersDrainAndJoin(t *testing.T) {
	for _, n := range []int{1, 16, 64} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		var workers sync.WaitGroup
		var started, transition, completed atomic.Int32
		users := make([]net.Conn, n)
		work := make([]uint64, n)
		ready := make(chan struct{})
		for i := range n {
			parent, child := net.Pipe()
			users[i], work[i] = parent, uint64(i+1)
			workers.Go(func() {
				err := WithLine(ctx, child, uint64(i+1), func(u LineUse) error {
					if started.Add(1) == int32(n) {
						close(ready)
					}
					select {
					case <-ready:
					case <-u.Context().Done():
						return ErrUnavailable
					}
					if u.PrepareTerminal() != nil || transition.Load() != 1 || u.PrepareTerminal() != nil {
						return ErrInvalid
					}
					completed.Add(1)
					return nil
				})
				if err != nil {
					t.Error(i, err)
				}
			})
		}
		err := servePermissions(ctx, users, work, func() error {
			if started.Load() != int32(n) || transition.Add(1) != 1 || completed.Load() != 0 {
				return ErrInvalid
			}
			return nil
		})
		workers.Wait()
		cancel()
		if err != nil || completed.Load() != int32(n) {
			t.Fatal(n, err)
		}
	}
}

func TestPhysicalUserLosesOwnerBetweenRequests(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	server, user := net.Pipe()
	defer server.Close()
	done := make(chan error, 1)
	go func() {
		var b [17]byte
		if receivePacket(server, b[:]) != nil || sendPacket(server, b[:]) != nil {
			done <- ErrInvalid
			return
		}
		done <- nil
	}()
	ran := false
	err := WithLine(ctx, user, 1, func(u LineUse) error {
		ran = true
		if e := <-done; e != nil {
			t.Fatal(e)
		}
		server.Close()
		<-u.Context().Done()
		return u.PrepareTerminal()
	})
	if !ran || err == nil || ctx.Err() != nil {
		t.Fatal("lost owner did not stop work", err)
	}
}

func TestCancelBlockedTerminalWait(t *testing.T) {
	ctx, timeout := context.WithTimeout(t.Context(), 4*time.Second)
	defer timeout()
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	writer, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- WithLine(ctx, client, 10, func(u LineUse) error {
			return u.PrepareTerminalContext(writer)
		})
	}()
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	for _, op := range []byte{lineWork, lineDone, lineDrain} {
		var req [17]byte
		if receivePacket(server, req[:]) != nil || req[0] != op {
			t.Fatal("unexpected permission request", op)
		}
		if op != lineDrain && sendPacket(server, req[:]) != nil {
			t.Fatal("lost echo")
		}
	}
	cancel()
	if err := <-result; err == nil || ctx.Err() != nil {
		t.Fatal("writer cancellation did not interrupt drain", err)
	}
	var b [17]byte
	if n, err := server.Read(b[:]); n != 0 || err == nil {
		t.Fatal("joined after cancellation")
	}
}
