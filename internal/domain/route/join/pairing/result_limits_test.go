package pairing

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// Local, already admitted sides. The pipes carry the actual operation and
// result. No authority, installation, TLS negotiation or data relay is claimed.
type initialPeer struct {
	conn    net.Conn
	cancel  context.CancelFunc
	cap     *InitialCapacity
	done    chan struct{}
	receipt InitialReceipt
	err     error
}

func initialRequest(side int) []byte {
	b := make([]byte, 4096)
	b[0], b[1], b[33], b[65], b[66] = 5, byte(90+side), 4, byte(side+1), 5
	binary.BigEndian.PutUint64(b[98:], uint64(time.Now().Unix()+10))
	b[106] = 3
	binary.BigEndian.PutUint64(b[107:], 262144)
	binary.BigEndian.PutUint64(b[115:], 262144)
	return b
}

func startInitial(t *testing.T, o *Pairing, q *framing.Budget, body []byte, limit uint64, check func() error, wrap func(net.Conn) net.Conn) *initialPeer {
	t.Helper()
	capacity, err := ReserveInitialCapacity(q, 32<<20)
	if err != nil {
		t.Fatal(err)
	}
	if check == nil {
		// The fixture starts with an already admitted, current side.
		check = func() error { return nil }
	}
	local, remote := net.Pipe()
	if wrap != nil {
		local = wrap(local)
	}
	ctx, cancel := context.WithCancel(t.Context())
	p := &initialPeer{conn: remote, cancel: cancel, cap: capacity, done: make(chan struct{})}
	t.Cleanup(func() { cancel(); _ = remote.Close(); capacity.Release() })
	hello := ardp.Hello{Purpose: ardp.PurposeDataJoin, ProfileDigest: [32]byte{3}, Deadline: time.Now().Add(time.Minute)}
	go func() {
		defer close(p.done)
		p.receipt, p.err = o.ServeInitial(ctx, local, hello, limit, check, capacity, nil)
	}()
	if err := ardp.WriteFrame(remote, ardp.Frame{Kind: ardp.KindOperation, Lane: 1, Body: body}); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	return p
}

func readInitial(t *testing.T, p *initialPeer, side int, success bool) {
	t.Helper()
	f, err := ardp.ReadFrame(p.conn)
	want := make([]byte, 16384)
	want[0], want[33] = byte(90+side), 3
	if success {
		want[39], want[47] = 4, 4
	} else {
		want[32] = 1
	}
	if err != nil || f.Lane != 1 || f.Kind != ardp.KindResult || !bytes.Equal(f.Body, want) {
		t.Fatal("wrong local RESULT", side, err, len(f.Body))
	}
	synctest.Wait()
}

func assertInitialBudget(t *testing.T, q *framing.Budget, want uint64) {
	t.Helper()
	if extra, err := q.HoldChild(want + 1); err == nil {
		extra()
		t.Fatal("unexpected free byte")
	}
	if want > 0 {
		release, err := q.HoldChild(want)
		if err != nil {
			t.Fatal("capacity not returned", err)
		}
		release()
	}
}

func initialJoined(t *testing.T, p *initialPeer, cost uint64, paired bool) {
	t.Helper()
	<-p.done
	if (p.err == nil) != paired || p.receipt != (InitialReceipt{Charged: cost, Paired: paired}) {
		t.Fatal("setup outcome", p.receipt, p.err)
	}
	var one [1]byte
	if n, err := p.conn.Read(one[:]); n != 0 || err != io.EOF {
		t.Fatal("unexpected extra output or open leg", n, err)
	}
	p.cap.Release()
	p.cap.Release()
	if p.cap.take() {
		t.Fatal("reused capacity")
	}
}

func TestJoinLimitInitialResults(t *testing.T) {
	// Per account G after admission and operation is 610937-617-4112.
	// 606208 covers two 262144 ends, 65536 control and a 16384 floor.
	for _, limits := range [][2]uint64{{32 << 20, 32 << 20}, {610937, 610937}, {610936, 32 << 20}, {32 << 20, 610936}, {37513, 37513}} {
		for first := range 2 {
			t.Run(fmt.Sprint(limits, first), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var owner Pairing
					q := framing.NewBudget(262208)
					var peers [2]*initialPeer
					for _, i := range []int{first, 1 - first} {
						peers[i] = startInitial(t, &owner, q, initialRequest(i), limits[i], nil, nil)
					}
					pair := owner.entries[[32]byte{4}]
					if pair == nil {
						t.Fatal("missing pair")
					}
					ok := min(limits[0], limits[1]) >= 610937
					ends, protected := [2]uint64{}, uint64(16384)
					if ok {
						ends = [2]uint64{262144, 262144}
						protected = 60791
					}
					for _, s := range pair.sides {
						if s.ends != ends || s.protected != protected || s.used != 21129 || s.selected != 0 || s.barrier || s.activeKind != ardp.KindResult {
							t.Fatal("bad initial accounting", s.resultSetup, s.used)
						}
					}
					readInitial(t, peers[first], first, ok)
					for _, s := range pair.sides {
						if s.barrier || s.ends != ends {
							t.Fatal("single write crossed barrier")
						}
					}
					// No reader may take even a header from the first peer.
					sent := make(chan error, 1)
					go func() {
						_, err := peers[first].conn.Write([]byte{'A'})
						sent <- err
					}()
					synctest.Wait()
					if len(sent) != 0 {
						t.Fatal("early payload")
					}
					for _, p := range peers {
						p.cap.Release()
						p.cap.Release()
					}
					assertInitialBudget(t, q, 0)
					readInitial(t, peers[1-first], 1-first, ok)
					if err := <-sent; err == nil {
						t.Fatal("payload escaped setup")
					}
					for _, p := range peers {
						initialJoined(t, p, 21129, ok)
						if !ok && !errors.Is(p.err, errInitialCover) {
							t.Fatal("wrong refusal", p.err)
						}
					}
					for _, s := range pair.sides {
						if s.ends != [2]uint64{} || s.selected != 0 || s.protected != 0 {
							t.Fatal("paid hold retained")
						}
					}
					if len(owner.entries) != 0 {
						t.Fatal("retained pair")
					}
					assertInitialBudget(t, q, 262208)
				})
			})
		}
	}
}

func TestJoinLimitInitialRefusalReservationCeiling(t *testing.T) {
	for original := range 2 {
		t.Run(fmt.Sprint(original), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var o Pairing
				q := framing.NewBudget(3 * 131104)
				first := startInitial(t, &o, q, initialRequest(original), 610937, nil, nil)
				body := initialRequest(original)
				start := time.Now()
				binary.BigEndian.PutUint64(body[98:], uint64(start.Unix()+45))
				// Five seconds elapse before the conflict is discovered. The
				// writer must not get another thirty seconds from that point.
				delayed := false
				other := startInitial(t, &o, q, body, 610937, func() error {
					if !delayed {
						delayed = true
						time.Sleep(5 * time.Second)
					}
					return nil
				}, nil)
				other.cap.Release()
				time.Sleep(5 * time.Second)
				synctest.Wait()
				second := startInitial(t, &o, q, initialRequest(1-original), 610937, nil, nil)
				readInitial(t, first, original, true)
				readInitial(t, second, 1-original, true)
				initialJoined(t, first, 21129, true)
				initialJoined(t, second, 21129, true)
				time.Sleep(25*time.Second - time.Nanosecond)
				synctest.Wait()
				assertInitialBudget(t, q, 2*131104)
				time.Sleep(time.Nanosecond)
				synctest.Wait()
				assertInitialBudget(t, q, 3*131104)
				initialJoined(t, other, 21129, false)
				if elapsed := time.Since(start); elapsed != 30*time.Second {
					t.Fatal("renewed reservation", elapsed)
				}
			})
		})
	}
}

func TestJoinLimitInitialRefusalDeadline(t *testing.T) {
	for original := range 2 {
		for _, conflict := range []string{"duplicate", "context"} {
			for _, when := range []string{"before", "at", "after", "unread", "expired", "past", "during-check"} {
				t.Run(fmt.Sprintf("%d/%s/%s", original, conflict, when), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						var o Pairing
						q := framing.NewBudget(262208)
						first := startInitial(t, &o, q, initialRequest(original), 610937, nil, nil)
						side := original
						if conflict == "context" {
							side = 1 - original
						}
						body := initialRequest(side)
						if conflict == "context" {
							body[66]++
						}
						start := time.Now()
						const end = 2 * time.Second
						wait, charge := end, uint64(21129)
						request := start.Add(end)
						switch when {
						case "expired", "past":
							wait, charge = 0, 4729
							request = start
							if when == "past" {
								request = request.Add(-time.Second)
							}
						case "before":
							wait -= time.Nanosecond
						case "after":
							wait += time.Nanosecond
						case "during-check":
							charge = 4729
						}
						binary.BigEndian.PutUint64(body[98:], uint64(request.Unix()))
						checks := 0
						check := func() error {
							checks++
							if when == "during-check" && checks == 2 {
								time.Sleep(end)
							}
							return nil
						}
						other := startInitial(t, &o, q, body, 610937, check, nil)
						other.cap.Release()
						other.cap.Release()
						if wait > 0 {
							time.Sleep(end - time.Nanosecond)
							synctest.Wait()
							assertInitialBudget(t, q, 0)
							time.Sleep(wait - (end - time.Nanosecond))
						}
						synctest.Wait()
						switch when {
						case "before":
							readInitial(t, other, side, false)
						case "after":
							if f, err := ardp.ReadFrame(other.conn); err != io.EOF {
								t.Fatalf("late frame at %v, size=%d err=%v", time.Since(start), 16+len(f.Body), err)
							}
						case "at":
							assertInitialBudget(t, q, 131104)
						}
						<-other.done
						if elapsed := time.Since(start); elapsed != wait {
							t.Fatalf("returned at %v, want %v, charged=%d", elapsed, wait, other.receipt.Charged)
						}
						initialJoined(t, other, charge, false)
						if charge == 4729 && !errors.Is(other.err, context.DeadlineExceeded) {
							t.Fatal("missing pre-output expiry", other.err)
						}
						if charge == 21129 && when != "before" && !errors.Is(other.err, os.ErrDeadlineExceeded) {
							t.Fatal("missing writer timeout", other.err)
						}
						assertInitialBudget(t, q, 131104)
						// The original request still has its own deadline and reservation.
						second := startInitial(t, &o, q, initialRequest(1-original), 610937, nil, nil)
						readInitial(t, first, original, true)
						readInitial(t, second, 1-original, true)
						initialJoined(t, first, 21129, true)
						initialJoined(t, second, 21129, true)
						assertInitialBudget(t, q, 262208)
					})
				})
			}
		}
	}
}

// The second output fails after exposing a real prefix. Hold the physical
// close even after cancellation to distinguish interruption from join.
type partialInitial struct {
	net.Conn
	fail                 error
	closeEntered, resume chan struct{}
}

func (c *partialInitial) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b[:min(55, len(b))])
	return n, errors.Join(err, c.fail)
}

func (c *partialInitial) Close() error {
	close(c.closeEntered)
	<-c.resume
	return c.Conn.Close()
}

func TestJoinLimitInitialPartial(t *testing.T) {
	for failed := range 2 {
		t.Run(fmt.Sprint(failed), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := &partialInitial{fail: errors.New("partial second RESULT"), closeEntered: make(chan struct{}), resume: make(chan struct{})}
				q := framing.NewBudget(262208)
				recorded := make(chan error, 1)
				o := NewPairing(func(err error) { recorded <- err })
				first := startInitial(t, o, q, initialRequest(1-failed), 610937, nil, nil)
				second := startInitial(t, o, q, initialRequest(failed), 610937, nil, func(w net.Conn) net.Conn { c.Conn = w; return c })
				pair := o.entries[[32]byte{4}]
				readInitial(t, first, 1-failed, true)
				if pair.sides[1-failed].activeKind != 0 || pair.sides[failed].activeKind != ardp.KindResult {
					t.Fatal("missing first completion")
				}
				var prefix [55]byte
				if _, err := io.ReadFull(second.conn, prefix[:]); err != nil || prefix[6] != ardp.KindResult || prefix[16] != byte(90+failed) || prefix[48] != 0 || prefix[49] != 3 {
					t.Fatal("missing partial success", err)
				}
				<-c.closeEntered
				synctest.Wait()
				for _, peer := range []*initialPeer{first, second} {
					peer.cap.Release()
					select {
					case <-peer.done:
						t.Error("returned before peer closed")
					default:
					}
				}
				if !pair.sealed || len(recorded) != 0 {
					t.Error("premature completion")
				}
				for _, s := range pair.sides {
					if s.ends != [2]uint64{262144, 262144} || s.used != 21129 || s.barrier {
						t.Error("premature hold return or lost debit")
					}
				}
				assertInitialBudget(t, q, 0)
				close(c.resume)
				for _, peer := range []*initialPeer{first, second} {
					initialJoined(t, peer, 21129, false)
					if !errors.Is(peer.err, c.fail) {
						t.Fatal("lost physical failure", peer.err)
					}
				}
				if len(recorded) != 1 || !errors.Is(<-recorded, c.fail) || len(o.entries) != 0 {
					t.Fatal("missing joined failure")
				}
				assertInitialBudget(t, q, 262208)
			})
		})
	}
}

func TestJoinLimitInitialCancelSelected(t *testing.T) {
	for stopped := range 2 {
		t.Run(fmt.Sprint(stopped), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := framing.NewBudget(262208)
				var owner Pairing
				first := startInitial(t, &owner, q, initialRequest(1-stopped), 610937, nil, nil)
				resume := make(chan struct{})
				check := func() error {
					owner.mu.Lock()
					p := owner.entries[[32]byte{4}]
					selected := p != nil && p.sides[stopped] != nil && p.sides[stopped].selected > 0
					owner.mu.Unlock()
					if selected {
						<-resume
					}
					return nil
				}
				second := startInitial(t, &owner, q, initialRequest(stopped), 610937, check, nil)
				pair := owner.entries[[32]byte{4}]
				readInitial(t, first, 1-stopped, true)
				second.cancel()
				synctest.Wait()
				s := pair.sides[stopped]
				if !pair.sealed || s.selected != 16400 || s.used != 4729 || s.ends != [2]uint64{262144, 262144} || s.barrier {
					t.Error("unstarted RESULT charged or detached")
				}
				first.cap.Release()
				second.cap.Release()
				assertInitialBudget(t, q, 0)
				close(resume)
				initialJoined(t, first, 21129, false)
				initialJoined(t, second, 4729, false)
				if !errors.Is(second.err, context.Canceled) || s.selected != 0 || s.protected != 0 || s.ends != [2]uint64{} {
					t.Fatal("cancel join", second.err)
				}
				assertInitialBudget(t, q, 262208)
			})
		})
	}
}

func TestJoinLimitInitialDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var o Pairing
		q := framing.NewBudget(262208)
		first := startInitial(t, &o, q, initialRequest(0), 610937, nil, nil)
		body := initialRequest(1)
		binary.BigEndian.PutUint64(body[98:], uint64(time.Now().Unix()+2))
		second := startInitial(t, &o, q, body, 610937, nil, nil)
		readInitial(t, second, 1, true)
		start := time.Now()
		initialJoined(t, first, 21129, false)
		initialJoined(t, second, 21129, false)
		if time.Since(start) != 2*time.Second {
			t.Fatal("setup extended", time.Since(start))
		}
		assertInitialBudget(t, q, 262208)
	})
}

func TestJoinLimitInitialRefusals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var o Pairing
		q := framing.NewBudget(262208)
		if _, err := ReserveInitialCapacity(q, 32<<20-1); err == nil {
			t.Fatal("wrong initial denomination")
		}
		if _, err := ReserveInitialCapacity(framing.NewBudget(131103), 32<<20); err == nil {
			t.Fatal("short frame reservation")
		}
		first := startInitial(t, &o, q, initialRequest(0), 610937, nil, nil)
		for _, i := range []int{0, 1} {
			body := initialRequest(i)
			if i == 1 {
				body[66]++
			}
			conflict := startInitial(t, &o, q, body, 610937, nil, nil)
			readInitial(t, conflict, i, false)
			initialJoined(t, conflict, 21129, false)
		}
		for _, offset := range []int{0, 1, 33, 65, 66, 106, 107, 114, 115, 122, 123, 4095} {
			body := initialRequest(1)
			body[offset]++
			if offset == 1 || offset == 33 || offset == 66 {
				body[offset] = 0
			}
			peer := startInitial(t, &o, q, body, 610937, nil, nil)
			initialJoined(t, peer, 4729, false)
		}
		legacy, err := ardp.EncodeJoinRequest(joinBoundsRequest(2, 7))
		if err != nil {
			t.Fatal(err)
		}
		initialJoined(t, startInitial(t, &o, q, legacy, 610937, nil, nil), 4729, false)
		if _, err := ardp.DecodeJoinRequest(initialRequest(0)); err == nil {
			t.Fatal("serving decoder accepted version 3")
		}
		second := startInitial(t, &o, q, initialRequest(1), 610937, nil, nil)
		if _, err := ReserveInitialCapacity(q, 32<<20); err == nil {
			t.Fatal("overcommitted frame memory")
		}
		readInitial(t, first, 0, true)
		readInitial(t, second, 1, true)
		initialJoined(t, first, 21129, true)
		initialJoined(t, second, 21129, true)
		assertInitialBudget(t, q, 262208)
	})
}

func TestJoinLimitInitialCurrentness(t *testing.T) {
	for lost := range 2 {
		for _, stage := range []string{"matched", "written", "barrier"} {
			t.Run(fmt.Sprint(lost, stage), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var owner Pairing
					q := framing.NewBudget(262208)
					revoked := errors.New("original role no longer current")
					check := func() error {
						// Re-enter the owner to verify callbacks run outside its lock.
						owner.mu.Lock()
						defer owner.mu.Unlock()
						p := owner.entries[[32]byte{4}]
						if p == nil || p.sides[lost] == nil || p.sides[1-lost] == nil {
							return nil
						}
						s, other := p.sides[lost], p.sides[1-lost]
						if stage == "matched" && s.ends[0] == 0 {
							return revoked
						}
						if s.used == 21129 && s.activeKind == 0 && (stage == "written" || stage == "barrier" && other.activeKind == 0 && other.used == 21129) {
							return revoked
						}
						return nil
					}
					first := startInitial(t, &owner, q, initialRequest(lost), 610937, check, nil)
					second := startInitial(t, &owner, q, initialRequest(1-lost), 610937, nil, nil)
					cost := uint64(4729)
					if stage != "matched" {
						readInitial(t, first, lost, true)
						cost = 21129
						if stage == "barrier" {
							readInitial(t, second, 1-lost, true)
						}
					}
					for _, peer := range []*initialPeer{first, second} {
						initialJoined(t, peer, cost, false)
						if !errors.Is(peer.err, revoked) {
							t.Fatal("lost revocation", peer.err)
						}
					}
					assertInitialBudget(t, q, 262208)
				})
			})
		}
	}
}

func TestInitialCapacityRetainsReturnsUntilJoin(t *testing.T) {
	c, err := ReserveInitialCapacity(framing.NewBudget(262208), 32<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	if c.CheckAdmission() != nil || c.CheckRefill() == nil {
		t.Fatal("unexpected rights before admission")
	}
	var released []string
	initial, err := c.HoldReservation(func() error { released = append(released, "initial"); return nil })
	if err != nil || c.CheckAdmission() == nil || !c.take() || c.CheckRefill() != nil {
		t.Fatal("admission did not transition to active refill", err)
	}
	refill, err := c.HoldRefill(func() error { released = append(released, "refill"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(initial(), refill(), c.ReleaseJoined()); err != nil || len(released) != 0 {
		t.Fatal("capacity returned before physical join", err, released)
	}
	if err := errors.Join(c.joined(), initial(), refill(), c.ReleaseJoined()); err != nil || c.CheckRefill() == nil {
		t.Fatal("retired capacity remained live", err)
	}
	if len(released) != 2 || released[0] != "refill" || released[1] != "initial" {
		t.Fatal("expected exactly one return per hold in reverse order", released)
	}
}
