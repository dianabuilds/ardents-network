//go:build join_limits

package channel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"testing/synctest"
	"time"
)

func bindSiblings(t *testing.T, p *physicalSide) {
	t.Helper()
	// Two sides with the issuing Source's Stock. No loan subtraction.
	if p.q.used != 4120848 {
		t.Fatal("starting queue", p.q.used)
	}
	if p.r.BindNestedSiblings(p.stream, p.neighbor, p.stream) == nil {
		t.Fatal("duplicate lane")
	}
	const gap = (4 << 20) - 4120848 - 61836 + 1
	if !p.q.reserve(gap) {
		t.Fatal("fixture")
	}
	if !errors.Is(p.r.BindNestedSiblings(p.stream, p.neighbor, p.extra), ErrJoinCapacity) || p.q.used != 4120848+gap || p.entry.joins.nested != nil || p.interior.joins.nested != nil || p.second.input.storage != nil {
		t.Fatal("partial bind")
	}
	p.q.release(gap)
	requireCover(t, p.r.BindNestedSiblings(p.stream, p.neighbor, p.extra))
	if p.q.used != 4182684 || p.interior.forwardingLane != p.role || len(p.second.input.storage) != 65536 || p.second.receiveWindow != 65536 {
		t.Fatal("reserved base", p.q.used)
	}
}

func TestJoinLimitNestedSiblingsFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ends := nestedFixture(t, 0, nil, true)
		for _, p := range ends {
			if !p.q.reserve(11620) {
				t.Fatal("unexpected memory")
			}
		}
		for _, n := range []int{65536, 65536, 65536, 65472} {
			done := make(chan error, 8)
			for i, p := range ends {
				for j, r := range []*JoinReservation{p.r, p.neighbor} {
					go func() { done <- r.WriteNested(bytes.Repeat([]byte{byte(10*i + j + 1)}, n)) }()
					go func() {
						b := make([]byte, 65536)
						got, err := r.ReadNested(b)
						if err == nil && (got != n || !bytes.Equal(b[:got], bytes.Repeat([]byte{byte(10*(1-i) + j + 1)}, n))) {
							err = errors.New("crossed child or direction")
						}
						done <- err
					}()
				}
			}
			for range 8 {
				requireCover(t, <-done)
			}
			synctest.Wait()
		}
		for i, p := range ends {
			var controls [2]uint64
			for j, r := range []*JoinReservation{p.r, p.neighbor} {
				if r.gross != 32<<20-524288 || r.flow[0].position != 262144 || r.flow[1].position != 262144 || r.WriteNested([]byte{1}) == nil {
					t.Fatal("individual limit", j)
				}
				for k, a := range r.nested.accounts {
					want := []uint64{262904, 263664}[k]
					if a.data != [2]uint64{want, want} || a.incoming != 0 || a.lengths.used != 0 || a.control[0] == 0 || a.control[1] == 0 {
						t.Fatal("child charges", i, j, k, a.data, a.control, a.incoming)
					}
					peer := []*JoinReservation{ends[1-i].r, ends[1-i].neighbor}[j].nested.accounts[k]
					if a.control[0] != peer.control[1] || a.control[1] != peer.control[0] {
						t.Fatal("control attribution")
					}
					controls[k] += a.control[0] + a.control[1]
				}
			}
			m := p.entry.joins.dispatch
			if m.data != 0 || m.enclosed != 0 || m.lengths.used != 0 || m.returns[0] == 0 || m.returns[1] == 0 || m.returns[0] != ends[1-i].entry.joins.dispatch.returns[1] {
				t.Fatal("unmatched Entry")
			}
			controls[1] += m.returns[0] + m.returns[1]
			if p.q.used != 4<<20 || p.interior.used-p.base[1] != 4*262904+controls[0] || p.entry.used-p.base[2] != 4*263664+controls[1] {
				t.Fatal("parent totals", p.q.used, controls)
			}
			t.Logf("end %d control %v actual %d/%d", i, controls, p.interior.used-p.base[1], p.entry.used-p.base[2])
			p.q.release(11620)
		}
		for _, p := range ends {
			p.r.ReleaseJoined()
			p.neighbor.ReleaseJoined()
			if p.q.used != 3178496 || p.interior.joins.live != 0 || p.entry.joins.live != 0 || p.entry.joins.dispatch != nil {
				t.Fatal("leak", p.q.used, p.interior.joins.live, p.entry.joins.live)
			}
		}
	})
}

func verifySiblingsGone(t *testing.T, p *physicalSide) {
	t.Helper()
	for range 2 {
		p.r.ReleaseJoined()
		p.neighbor.ReleaseJoined()
	}
	synctest.Wait()
	if p.q.used != 3178496 || p.interior.joins.live != 0 || p.entry.joins.live != 0 || p.entry.joins.dispatch != nil ||
		p.entry.outputHeldLocked() != 0 || p.interior.outputHeldLocked() != 0 || p.entry.joins.selected != 0 || p.interior.joins.selected != 0 {
		t.Fatal("unsettled parent", p.q.used, p.interior.joins.live, p.entry.joins.live)
	}
}

func TestJoinLimitNestedSiblingsOverlap(t *testing.T) {
	for sender := range 2 {
		for _, stage := range []string{"before", "queued", "both"} {
			nestedSynctest(t, fmt.Sprintf("%d/%s", sender, stage), func(t *testing.T) {
				g := &nestedGate{}
				ends := nestedFixture(t, sender, func(c net.Conn) net.Conn { g.Conn = c; return g }, true)
				p, peer := ends[sender], ends[1-sender]
				entered := make(chan struct{})
				g.entered, g.resume = entered, make(chan struct{})
				first, second := make(chan error, 1), make(chan error, 1)
				go func() { first <- p.neighbor.WriteNested([]byte{77}) }()
				<-entered
				synctest.Wait()
				if stage == "before" {
					p.role.credit = 0
				}
				go func() { second <- p.r.WriteNested([]byte{88}) }()
				synctest.Wait()
				if p.r.flow[0].active == nil || p.neighbor.flow[0].active == nil || p.interior.active != p.second || p.entry.active != p.child ||
					p.interior.used-p.base[1] != 55 || p.entry.used-p.base[2] != 93 || p.interior.availableLocked() != 0 || p.entry.availableLocked() != 0 {
					t.Fatal("no overlapping selections or wrong parent debit")
				}
				if stage == "before" {
					if p.r.gross != p.base[0] || p.entry.joins.selected != 93 || p.interior.joins.selected != 55 {
						t.Fatal("premature debit")
					}
				} else if len(p.interior.output) != 1 || p.entry.paidOutputHeld != 93 || p.interior.paidOutputHeld != 55 || p.base[0]-p.r.gross != 17 {
					t.Fatal("second physical selection")
				}
				if stage != "both" {
					now := time.Now()
					p.cancel()
					if err := <-second; !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
					p.r.ReleaseJoined()
					p.r.ReleaseJoined()
					synctest.Wait()
					if time.Since(now) != 0 || p.q.used != 3839520 || p.entry.stopped || p.interior.stopped || p.entry.active != p.child ||
						p.interior.used-p.base[1] != 55 || p.entry.used-p.base[2] != 93 || p.neighbor.flow[0].active == nil || p.neighbor.gross != p.base[0]-17 {
						t.Fatal("local cancellation disturbed active neighbor", p.q.used)
					}
				}
				close(g.resume)
				requireCover(t, <-first)
				if stage == "both" {
					requireCover(t, <-second)
				}
				dst := make([]byte, 65536)
				read := func(r *JoinReservation, v byte) {
					got, err := r.ReadNested(dst)
					if err != nil || got != 1 || dst[0] != v {
						t.Fatal("delivery", err, got, dst[0])
					}
				}
				// Consume in reverse order after the shared reader saw both.
				if stage == "both" {
					read(peer.r, 88)
				}
				read(peer.neighbor, 77)
				requireCover(t, peer.neighbor.WriteNested([]byte{99}))
				read(p.neighbor, 99)
				synctest.Wait()
				verifySiblingsGone(t, p)
			})
		}
	}
}

func TestJoinLimitNestedSiblingsPartial(t *testing.T) {
	for sender := range 2 {
		nestedSynctest(t, fmt.Sprint(sender), func(t *testing.T) {
			g := &nestedGate{fail: true}
			ends := nestedFixture(t, sender, func(c net.Conn) net.Conn { g.Conn = c; return g }, true)
			p, peer := ends[sender], ends[1-sender]
			entered := make(chan struct{})
			g.skip, g.entered, g.resume = 1, entered, make(chan struct{})
			sent, read := make(chan error, 1), make(chan error, 1)
			go func() { sent <- p.r.WriteNested(make([]byte, 65536)) }()
			go func() {
				n, err := peer.r.ReadNested(make([]byte, 65536))
				if n != 0 {
					t.Error("partial plaintext")
				}
				read <- err
			}()
			<-entered
			synctest.Wait()
			saved, held := p.neighbor.gross, p.neighbor.held
			// This JOIN has entered its own TLS call, but neither parent
			// has admitted its record behind the first child's second piece.
			waiting := make(chan error, 1)
			go func() { waiting <- p.neighbor.WriteNested([]byte{9}) }()
			synctest.Wait()
			if len(p.interior.output) != 1 || p.neighbor.flow[0].active == nil {
				t.Fatal("missing sibling turn")
			}
			held[0] -= 17
			saved -= 17
			if p.entry.used-p.base[2] != 32664 || p.interior.used-p.base[1] != 32588 || peer.entry.used-peer.base[2] != 16332 || peer.interior.used-peer.base[1] != 16294 {
				t.Fatal("wrong started record")
			}
			close(g.resume)
			if err := <-sent; !errors.Is(err, io.ErrShortWrite) {
				t.Fatal("original failure", err)
			}
			if err := <-read; err == nil {
				t.Fatal("partial frame")
			}
			if err := <-waiting; err == nil || p.neighbor.flow[0].position != 0 {
				t.Fatal("queued sibling survived physical loss")
			}
			p.r.ReleaseJoined()
			synctest.Wait()
			if !p.entry.stopped || p.neighbor.released || p.neighbor.held != held || p.neighbor.gross != saved || p.neighbor.WriteNested([]byte{1}) == nil ||
				p.r.flow[0].position != 0 || p.base[0]-p.r.gross != 65552 || p.entry.used-p.base[2] != 32664 || p.interior.used-p.base[1] != 32588 {
				t.Fatal("physical failure crossed accounts")
			}
			verifySiblingsGone(t, p)
		})
	}
}

func TestJoinLimitNestedSiblingsBlocked(t *testing.T) {
	for sender := range 2 {
		nestedSynctest(t, fmt.Sprint(sender), func(t *testing.T) {
			c := &nestedPausedReader{blocked: make(chan struct{}), resume: make(chan struct{})}
			ends := nestedFixture(t, 1-sender, func(peer net.Conn) net.Conn { c.Conn = peer; return c }, true)
			t.Cleanup(func() { close(c.resume) })
			synctest.Wait()
			c.pause = true
			p := ends[sender]
			done := make(chan error, 1)
			go func() { done <- p.r.WriteNested(make([]byte, 65536)) }()
			<-c.blocked
			synctest.Wait()
			now := time.Now()
			p.cancel()
			if err := <-done; !errors.Is(err, context.Canceled) || !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal(err)
			}
			p.r.ReleaseJoined()
			if time.Since(now) != 0 || p.entry.used-p.base[2] != 16332 || p.interior.used-p.base[1] != 16294 || p.neighbor.gross != p.base[0] || p.neighbor.released {
				t.Fatal("blocked writer settlement")
			}
			verifySiblingsGone(t, p)
		})
	}
}

func TestJoinLimitNestedSiblingsLateInput(t *testing.T) {
	for _, first := range []bool{false, true} {
		nestedSynctest(t, fmt.Sprint(first), func(t *testing.T) {
			ends := nestedFixture(t, 0, nil, true)
			p, peer := ends[0], ends[1]
			retired, live, oldWriter, writer := p.r, p.neighbor, peer.r, peer.neighbor
			if !first {
				retired, live, oldWriter, writer = live, retired, writer, oldWriter
			}
			retired.ReleaseJoined()
			synctest.Wait()
			held := live.held
			requireCover(t, oldWriter.WriteNested([]byte{1}))
			synctest.Wait()
			if p.entry.used-p.base[2] != 93 || p.interior.used-p.base[1] != 55 || live.held != held || p.entry.joins.dispatch.data != 0 {
				t.Fatal("retired input touched neighbor")
			}
			requireCover(t, writer.WriteNested([]byte{2}))
			dst := make([]byte, 65536)
			n, err := live.ReadNested(dst)
			if err != nil || n != 1 || dst[0] != 2 || live.gross != p.base[0]-17 {
				t.Fatal("late body crossed streams", err)
			}
			verifySiblingsGone(t, p)
		})
	}
}

func TestJoinLimitNestedSiblingsLengthBounds(t *testing.T) {
	// Independently measure the storage limit for both worst-case streams
	// and every possible split in one maximum JOIN frame.
	q := nestedLengths{buf: make([]byte, 30996)}
	for range 2 {
		for range 15420 {
			if !q.push(93) {
				t.Fatal("minimum")
			}
		}
		for range 78 {
			if !q.push(58) {
				t.Fatal("control")
			}
		}
	}
	if q.used != 30996 || q.push(58) {
		t.Fatal("queue bound")
	}
	for range 2 {
		for range 15420 {
			if !q.take(93) {
				t.Fatal("minimum receipt")
			}
		}
		for range 78 {
			if !q.take(58) {
				t.Fatal("control receipt")
			}
		}
	}
	for size := 17; size <= 65552; size++ {
		var raw [10]byte
		for _, overhead := range []int{38, 76} {
			lengths := nestedLengths{buf: raw[:]}
			for left := size; left > 0; left -= 16256 {
				if !lengths.push(uint64(min(left, 16256) + overhead)) {
					t.Fatal("encode", size)
				}
			}
			if lengths.used > size/17 {
				t.Fatal("projection", size)
			}
			for left := size; left > 0; left -= 16256 {
				n := uint64(min(left, 16256) + overhead)
				if lengths.take(n-1) || !lengths.take(n) {
					t.Fatal("match", size)
				}
			}
		}
	}
}

func TestJoinLimitNestedSiblingsPending(t *testing.T) {
	for _, failure := range []bool{false, true} {
		nestedSynctest(t, fmt.Sprint(failure), func(t *testing.T) {
			ends := nestedFixture(t, 0, nil, true)
			p, peer := ends[0], ends[1]
			// Suspend the sole Interior reader after TLS but before dispatch.
			entered, proceed := make(chan struct{}), make(chan struct{})
			p.interior.check = func() error {
				select {
				case <-entered:
					return nil
				default:
					close(entered)
				}
				<-proceed
				if failure {
					return errors.New("retire before classification")
				}
				return nil
			}
			requireCover(t, peer.neighbor.WriteNested([]byte{33}))
			<-entered
			synctest.Wait()
			p.r.Release()
			synctest.Wait()
			if p.r.released || p.q.used != 4182684 || p.entry.joins.dispatch.data != 93 || p.entry.used-p.base[2] != 93 || p.entry.availableLocked() != 0 || p.interior.used != p.base[1] {
				t.Error("unclassified debit lost")
			}
			close(proceed)
			p.r.ReleaseJoined()
			if !failure {
				dst := make([]byte, 65536)
				got, err := p.neighbor.ReadNested(dst)
				if got != 1 || err != nil || dst[0] != 33 || p.entry.used-p.base[2] != 93 {
					t.Fatal("classification", got, err)
				}
			}
			verifySiblingsGone(t, p)
			if p.entry.used-p.base[2] < 93 {
				t.Fatal("rolled back actual debit")
			}
		})
	}
}

func TestJoinLimitNestedSiblingsIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ends := nestedFixture(t, 0, nil, true)
		for i, p := range ends {
			peer := ends[1-i]
			for _, n := range []int{65536, 65536, 65536, 65472} {
				transferNested(t, p, peer, n)
			}
			if p.r.WriteNested([]byte{1}) == nil || p.neighbor.flow[0].position != 0 || peer.neighbor.flow[1].position != 0 {
				t.Fatal("shared limit")
			}
			// The base lane can still progress through its own batched CREDIT
			// even though one frame exceeds the initial 64 KiB window.
			done := make(chan error, 1)
			go func() { done <- p.neighbor.WriteNested(make([]byte, 65536)) }()
			synctest.Wait()
			if p.neighbor.flow[0].active == nil || p.interior.writing || p.entry.writing {
				t.Fatal("blocked base window took the writer")
			}
			n, err := peer.neighbor.ReadNested(make([]byte, 65536))
			if n != 65536 || err != nil {
				t.Fatal("base progress", n, err)
			}
			requireCover(t, <-done)
			synctest.Wait()
			if p.neighbor.flow[0].position != 65552 || p.r.flow[0].position != 262144 {
				t.Fatal("unexpected progress")
			}
		}
	})
}

func TestJoinLimitNestedSiblingsSharedCredit(t *testing.T) {
	for sender := range 2 {
		nestedSynctest(t, fmt.Sprint(sender), func(t *testing.T) {
			c := &nestedPausedReader{blocked: make(chan struct{}), resume: make(chan struct{})}
			ends := nestedFixture(t, 1-sender, func(peer net.Conn) net.Conn { c.Conn = peer; return c }, true)
			t.Cleanup(func() { close(c.resume) })
			synctest.Wait()
			c.pause = true
			p, peer := ends[sender], ends[1-sender]
			requireCover(t, peer.neighbor.WriteNested(make([]byte, 33000)))
			<-c.blocked
			synctest.Wait()
			start := time.Now()
			p.r.ReleaseJoined()
			synctest.Wait()
			if time.Since(start) != 0 || p.q.used != 3839520 || p.entry.joins.dispatch.returns[0] != 20 ||
				p.child.creditDone == nil || p.entry.activeEnd != p.child.end {
				t.Fatal("shared CREDIT lost its remaining owner")
			}
			time.Sleep(125 * time.Millisecond)
			now := time.Now()
			p.neighbor.ReleaseJoined()
			if time.Since(now) != time.Second || p.entry.used-p.base[2] != 33264 || !errors.Is(p.child.creditErr, os.ErrDeadlineExceeded) {
				t.Fatal("unbounded shared return", time.Since(now), p.child.creditErr)
			}
			verifySiblingsGone(t, p)
		})
	}
}

func TestJoinLimitNestedSiblingsEnclosedDeadline(t *testing.T) {
	for sender := range 2 {
		nestedSynctest(t, fmt.Sprint(sender), func(t *testing.T) {
			c := &nestedPausedReader{blocked: make(chan struct{}), resume: make(chan struct{})}
			ends := nestedFixture(t, 1-sender, func(peer net.Conn) net.Conn { c.Conn = peer; return c }, true)
			p, peer := ends[sender], ends[1-sender]
			requireCover(t, peer.r.WriteNested(make([]byte, 33000)))
			synctest.Wait()
			c.pause = true
			dst := make([]byte, 65536)
			_, err := p.r.ReadNested(dst)
			requireCover(t, err)
			<-c.blocked
			p.r.Release()
			synctest.Wait()
			if p.r.released || p.entry.active != p.child || p.interior.active != p.role || p.entry.activeEnd != time.Now().Add(time.Second) {
				t.Error("missing selected enclosed CREDIT")
			}
			close(c.resume)
			p.r.ReleaseJoined()
			synctest.Wait()
			time.Sleep(2 * time.Second)
			requireCover(t, p.neighbor.WriteNested([]byte{42}))
			got, err := peer.neighbor.ReadNested(dst)
			if got != 1 || err != nil || dst[0] != 42 {
				t.Fatal("stale deadline", got, err)
			}
			verifySiblingsGone(t, p)
		})
	}
}

func TestJoinLimitNestedSiblingsFinishInFlight(t *testing.T) {
	for sender := range 2 {
		for child := range 2 {
			for _, order := range []string{"attached", "released", "finished"} {
				nestedSynctest(t, fmt.Sprintf("%d/%d/%s", sender, child, order), func(t *testing.T) {
					c := &nestedPausedReader{blocked: make(chan struct{}), resume: make(chan struct{})}
					ends := nestedFixture(t, 1-sender, func(peer net.Conn) net.Conn { c.Conn = peer; return c }, true)
					src, dst := ends[sender], ends[1-sender]
					old, live := dst.r, dst.neighbor
					writer, other := src.r, src.neighbor
					if child == 1 {
						old, live, writer, other = live, old, other, writer
					}
					lane := old.nested.lane
					held := live.held
					synctest.Wait()
					c.pause = true
					done := make(chan error, 1)
					go func() { done <- writer.WriteNested([]byte{7}) }()
					<-c.blocked // Entry header accepted, its body still in flight.
					synctest.Wait()
					start := time.Now()
					if order != "finished" {
						old.ReleaseJoined()
					}
					if order != "attached" {
						lane.FinishDiscardInput()
					}
					synctest.Wait()
					if (dst.interior.lanes[lane.id] == nil) != (order != "attached") ||
						src.entry.used-src.base[2] != 93 || src.interior.used-src.base[1] != 55 ||
						writer.gross != src.base[0]-17 || dst.entry.used != dst.base[2] || dst.interior.used != dst.base[1] {
						t.Error("unexpected physical admission or lane state")
					}
					close(c.resume)
					requireCover(t, <-done)
					synctest.Wait()
					lane.FinishDiscardInput()
					old.ReleaseJoined()
					synctest.Wait()
					if dst.interior.stopped || dst.entry.stopped || dst.interior.used-dst.base[1] != 55 || dst.entry.used-dst.base[2] != 93 ||
						old.flow[1].position != 0 || old.gross != dst.base[0] || writer.flow[0].position != 17 || live.held != held ||
						dst.interior.queued != 0 || dst.entry.joins.dispatch.data != 0 || time.Since(start) != 0 {
						t.Errorf("late input: stopped=%v cause=%v Interior=%d Entry=%d", dst.interior.stopped, dst.interior.failure, dst.interior.used-dst.base[1], dst.entry.used-dst.base[2])
					}
					buf := make([]byte, 65536)
					for _, pair := range [][2]*JoinReservation{{live, other}, {other, live}} {
						if err := pair[0].WriteNested([]byte{8}); err != nil {
							t.Fatal("sibling write", err)
						}
						if n, err := pair[1].ReadNested(buf); n != 1 || err != nil || buf[0] != 8 {
							t.Fatal("sibling read", n, err)
						}
					}
					synctest.Wait()
					for _, p := range ends {
						if p.interior.used-p.base[1] != 165 || p.entry.used-p.base[2] != 279 {
							t.Fatal("duplicate or missing parent charges")
						}
						verifySiblingsGone(t, p)
					}
				})
			}
		}
	}
}

func TestJoinLimitNestedSiblingsDetachedCover(t *testing.T) {
	for _, short := range []string{"interior", "entry", "neither"} {
		nestedSynctest(t, short, func(t *testing.T) {
			ends := nestedFixture(t, 0, nil, true)
			src, dst := ends[0], ends[1]
			dst.r.ReleaseJoined()
			dst.role.FinishDiscardInput()
			synctest.Wait()
			held := dst.neighbor.held
			// Leave only the price of the late record outside the surviving
			// child's promises, then remove one byte at either level.
			dst.interior.limit = dst.interior.used + dst.interior.joins.live + 55
			dst.entry.limit = dst.entry.used + dst.entry.joins.live + 93
			switch short {
			case "interior":
				dst.interior.limit--
			case "entry":
				dst.entry.limit--
			}
			// Let the sender observe its completed write before the receiver
			// can close the shared transport on an intentional shortage.
			dispatch := make(chan struct{})
			dst.interior.check = func() error {
				<-dispatch
				return nil
			}
			err := src.r.WriteNested([]byte{42})
			close(dispatch)
			requireCover(t, err)
			synctest.Wait()
			if dst.neighbor.held != held || dst.interior.queued != 0 || dst.entry.used-dst.base[2] < 93 {
				t.Fatal("late input borrowed from sibling or lost Entry debit")
			}
			if short == "neither" {
				if dst.interior.stopped || dst.entry.stopped || dst.interior.used-dst.base[1] != 55 ||
					dst.entry.used-dst.base[2] != 93 || dst.interior.availableLocked() != 0 || dst.entry.availableLocked() != 0 {
					t.Fatal("exact cover not honored")
				}
			} else if !dst.interior.stopped || dst.interior.used != dst.base[1] {
				t.Fatal("uncovered late frame accepted")
			}
			verifySiblingsGone(t, dst)
		})
	}
}
