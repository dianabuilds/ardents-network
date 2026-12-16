package channel

import (
	"bytes"
	"errors"
	"net"
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

type joinOutputConn struct {
	net.Conn
	write       func([]byte) (int, error)
	deadline    func()
	interrupted chan struct{}
}

func (c *joinOutputConn) Write(raw []byte) (int, error) { return c.write(raw) }
func (c *joinOutputConn) SetWriteDeadline(end time.Time) error {
	if c.deadline != nil {
		c.deadline()
	}
	return c.Conn.SetWriteDeadline(end)
}
func (c *joinOutputConn) Close() error {
	err := c.Conn.Close()
	close(c.interrupted)
	return err
}

func newJoinOutputLane(t *testing.T, budget *Budget) (*Lane, *joinOutputConn) {
	t.Helper()
	raw, peer := net.Pipe()
	end := time.Now().Add(5 * time.Second)
	conn := &joinOutputConn{Conn: raw, interrupted: make(chan struct{})}
	parent := Prepare(t.Context(), conn, end, 2<<20, nil, false, budget, Handlers{})
	reserve, err := parent.ReserveJoinReceive()
	if err != nil {
		t.Fatal(err)
	}
	lifetime, lane, err := parent.PrepareNegotiatedJoined(t.Context(), conn, end, 1<<20, nil, reserve, 768<<10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close(); _ = lifetime.Close(); parent.cancel() })
	return lane, conn
}

func outputBudgetState(q *Budget) (uint64, *Session, []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.used, q.idleJoinOwner, q.idleJoinOutput
}

func requireClearedOutput(t *testing.T, output []byte) {
	t.Helper()
	if len(output) == 0 || !bytes.Equal(output, make([]byte, len(output))) {
		t.Fatal("original envelope was not fully cleared")
	}
}

func writeJoinOutput(t *testing.T, lane *Lane, body []byte) {
	t.Helper()
	n, err := lane.WriteFunded(body, func() (ReadFunding, error) { return nil, nil })
	if n != len(body) || err != nil {
		t.Fatalf("paid JOIN output = %d, %v, want %d", n, err, len(body))
	}
}

func TestJoinOutputReusesExactClearedEnvelope(t *testing.T) {
	q := NewBudget(4 << 20)
	lane, conn := newJoinOutputLane(t, q)
	sibling, siblingConn := newJoinOutputLane(t, q)
	floor, _, _ := outputBudgetState(q)
	const width = 48 << 10
	const wire = width + ardp.HeaderSize
	var raw, original []byte
	var charges []uint64
	lane.s.chargeOutput = func(n uint64) (time.Time, error) {
		charges = append(charges, n)
		return time.Time{}, nil
	}
	// The write fixture holds these references only as an oracle. Real
	// net.Conn writers may use the slice only during the physical call.
	conn.write = func(p []byte) (int, error) {
		raw = p
		if used, owner, _ := outputBudgetState(q); used != floor+wire || owner != nil {
			t.Fatal("selected frame must own the full original charge", used, owner)
		}
		lane.s.mu.Lock()
		queued := lane.queuedOutput
		lane.s.mu.Unlock()
		if queued != wire {
			t.Fatal("incorrect selected queue charge", queued)
		}
		if !bytes.Equal(raw[:ardp.HeaderSize], []byte{'A', 'R', 'D', 'P', 0, 3, 6, 0, 0, 0, 0, 1, 0, 0, 192, 0}) {
			t.Fatal("noncanonical wire header", raw[:ardp.HeaderSize])
		}
		if !bytes.Equal(raw[ardp.HeaderSize:], bytes.Repeat([]byte{byte(len(charges))}, width)) {
			t.Fatal("wire body differs")
		}
		return len(p), nil
	}
	for i := byte(1); i <= 3; i++ {
		writeJoinOutput(t, lane, bytes.Repeat([]byte{i}, width))
		if i == 1 {
			original = raw
		}
		if &raw[0] != &original[0] || cap(raw) != wire {
			t.Fatal("equal-sized frames did not reuse an exact-size envelope")
		}
		requireClearedOutput(t, raw)
	}
	if used, owner, idle := outputBudgetState(q); used != floor+wire || owner != lane.s || &idle[0] != &original[0] {
		t.Fatal("joined frame did not transfer its exact charge to the idle block", used, owner)
	}
	if got := q.takeJoinOutput(sibling.s, wire); got != nil {
		t.Fatal("a stale/foreign borrow acquired the retained envelope")
	}
	if got := q.takeJoinOutput(lane.s, wire-1); got != nil {
		t.Fatal("an unmatched size borrowed the retained envelope")
	}
	var temporary []byte
	siblingConn.write = func(p []byte) (int, error) {
		temporary = p
		if &p[0] == &original[0] {
			t.Fatal("a sibling Session shared the retained envelope")
		}
		return len(p), nil
	}
	writeJoinOutput(t, sibling, bytes.Repeat([]byte{4}, width))
	requireClearedOutput(t, temporary)
	if used, owner, _ := outputBudgetState(q); used != floor+wire || owner != lane.s {
		t.Fatal("sibling's temporary frame replaced the retained block", used, owner)
	}
	conn.write = func(p []byte) (int, error) {
		temporary = p
		if &p[0] == &original[0] || len(p) != wire-1 {
			t.Fatal("unmatched size used the idle block")
		}
		return len(p), nil
	}
	writeJoinOutput(t, lane, make([]byte, width-1))
	requireClearedOutput(t, temporary)
	if lane.s.used != 4*wire-1 || lane.credit != 768<<10-4*width+1 || lane.payloadAttempts != 4 ||
		len(charges) != 4 || charges[0] != wire || charges[1] != wire || charges[2] != wire || charges[3] != wire-1 {
		t.Fatal("debit, credit, Hosting, or physical counters differ", lane.s.used, lane.credit, lane.payloadAttempts, charges)
	}
	_ = sibling.s.Close()
	if _, owner, _ := outputBudgetState(q); owner != lane.s {
		t.Fatal("closing a sibling dropped the original block")
	}
	_ = lane.s.Close()
	if used, owner, idle := outputBudgetState(q); used != 0 || owner != nil || idle != nil {
		t.Fatal("joined owners retained budget claims", used, owner)
	}
}

func TestJoinOutputPromotesLargerEnvelopeAfterShortWrite(t *testing.T) {
	q := NewBudget(4 << 20)
	lane, conn := newJoinOutputLane(t, q)
	neighbor, neighborConn := newJoinOutputLane(t, q)
	floor, _, _ := outputBudgetState(q)
	const short, large = 256, 48 << 10
	widths := [...]int{short, large, large, short, large}
	var envelopes [len(widths)][]byte
	distinctLarge := make(map[*byte]bool)
	for i, width := range widths {
		body := bytes.Repeat([]byte{byte(i + 1)}, width)
		conn.write = func(p []byte) (int, error) {
			if len(p) != ardp.HeaderSize+width || !bytes.Equal(p[ardp.HeaderSize:], body) {
				t.Fatal("wire size or body changed", len(p), width)
			}
			envelopes[i] = p
			return len(p), nil
		}
		writeJoinOutput(t, lane, body)
		requireClearedOutput(t, envelopes[i])
		if width == large {
			distinctLarge[&envelopes[i][0]] = true
		}
		want := envelopes[0]
		if i > 0 {
			want = envelopes[1]
		}
		if used, owner, idle := outputBudgetState(q); used != floor+uint64(len(want)) ||
			owner != lane.s || len(idle) != len(want) || &idle[0] != &want[0] {
			t.Errorf("frame %d retained %d bytes, want %d at the promoted address", i, used-floor, len(want))
		}
	}
	if len(distinctLarge) != 1 {
		t.Errorf("three equal large writes used %d envelope allocations, want one", len(distinctLarge))
	}
	requireClearedOutput(t, envelopes[0])

	usedBefore, ownerBefore, idleBefore := outputBudgetState(q)
	neighborConn.write = func(p []byte) (int, error) {
		if &p[0] == &idleBefore[0] {
			t.Fatal("a neighboring Session acquired the original envelope")
		}
		return len(p), nil
	}
	writeJoinOutput(t, neighbor, make([]byte, ardp.MaximumJoinBytes))
	if used, owner, idle := outputBudgetState(q); used != usedBefore ||
		owner != ownerBefore || len(idle) != len(idleBefore) || &idle[0] != &idleBefore[0] {
		t.Error("a larger frame from a neighboring Session replaced the original block")
	}
	_ = neighbor.s.Close()
	_ = lane.s.Close()
	if used, owner, idle := outputBudgetState(q); used != 0 || owner != nil || idle != nil {
		t.Fatal("Close retained an envelope charge", used, owner)
	}
	requireClearedOutput(t, envelopes[1])
}

func TestJoinOutputQueuedRefusalKeepsPaidStateAndIdleBlock(t *testing.T) {
	for _, expiry := range []bool{false, true} {
		name, want := "cancel", net.ErrClosed
		if expiry {
			name, want = "deadline", os.ErrDeadlineExceeded
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := NewBudget(2 << 20)
				l, conn := newJoinOutputLane(t, q)
				body := bytes.Repeat([]byte{34}, 48<<10)
				controlStarted, resumeControl := make(chan struct{}), make(chan struct{})
				resume := sync.OnceFunc(func() { close(resumeControl) })
				defer resume()
				conn.write = func(p []byte) (int, error) {
					if p[6] == ardp.KindCredit {
						close(controlStarted)
						<-resumeControl
					}
					return len(p), nil
				}
				writeJoinOutput(t, l, body)
				before, _, idle := outputBudgetState(q)
				l.queuedCredit = 1
				creditDone := make(chan error, 1)
				go func() {
					creditDone <- l.s.write(l, ardp.Frame{Kind: ardp.KindCredit, Lane: 1, Body: []byte{0, 0, 0, 1}}, false)
				}()
				<-controlStarted
				baseDebit, baseCredit := l.s.used, l.credit
				result := make(chan error, 1)
				go func() {
					n, err := l.WriteFunded(body, func() (ReadFunding, error) { return nil, nil })
					if n != 0 {
						t.Error("queued refusal counted payload bytes", n)
					}
					result <- err
				}()
				synctest.Wait()
				l.s.mu.Lock()
				queued, outbound := len(l.s.output), l.s.outbound
				l.s.mu.Unlock()
				if queued != 1 || outbound != uint64(ardp.HeaderSize+len(body)) {
					t.Fatal("paid BYTES did not reach the occupied output queue")
				}
				if used, owner, cached := outputBudgetState(q); used != before+outbound || owner != l.s || &cached[0] != &idle[0] {
					t.Fatal("queued output changed the idle charge or borrowed it", used)
				}
				if expiry {
					if err := l.SetWriteDeadline(time.Now()); err != nil {
						t.Fatal(err)
					}
				} else {
					l.s.cancel()
				}
				if err := <-result; !errors.Is(err, want) {
					t.Fatal("wrong queued refusal", err)
				}
				synctest.Wait()
				if l.s.used != baseDebit || l.credit != baseCredit || l.s.outbound != 0 ||
					l.payloadAttempts != 1 || l.s.paidOutputHeld != 0 {
					t.Fatal("queued refusal admitted BYTES")
				}
				if used, _, _ := outputBudgetState(q); used != before {
					t.Fatal("queued refusal did not return the exact charge", used)
				}
				requireClearedOutput(t, idle)
				resume()
				if err := <-creditDone; err != nil {
					t.Fatal("already started CREDIT failed", err)
				}
			})
		})
	}
}

func TestJoinOutputKeepsActiveEnvelopeUntilPartialWriteJoins(t *testing.T) {
	q := NewBudget(2 << 20)
	l, conn := newJoinOutputLane(t, q)
	floor, _, _ := outputBudgetState(q)
	body := bytes.Repeat([]byte{72}, 48<<10)
	wire := uint64(ardp.HeaderSize + len(body))
	var original []byte
	conn.write = func(p []byte) (int, error) { original = p; return len(p), nil }
	writeJoinOutput(t, l, body)
	started, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	failure := errors.New("late partial lower write")
	conn.write = func(p []byte) (int, error) {
		if len(p) == int(wire) {
			return 7, nil
		}
		if len(p) != int(wire)-7 || &p[0] != &original[7] {
			t.Error("partial output lost the original envelope suffix")
		}
		close(started)
		<-release
		return 1, failure
	}
	written := make(chan error, 1)
	go func() {
		n, err := l.WriteFunded(body, func() (ReadFunding, error) { return nil, nil })
		if n != 0 {
			t.Error("partial lower output completed an upper frame", n)
		}
		written <- err
	}()
	select {
	case <-started:
	case err := <-written:
		t.Fatal("write did not reach the partial lower effect", err)
	}
	closed := make(chan error, 1)
	go func() { closed <- l.s.Close() }()
	<-conn.interrupted
	<-l.s.Done()
	if _, err := q.HoldChild(q.maximum - floor); err == nil {
		t.Fatal("an active frame was reclaimed as idle")
	}
	if used, owner, _ := outputBudgetState(q); used != floor+wire || owner != nil ||
		!bytes.Equal(original[ardp.HeaderSize:], body) {
		t.Fatal("close cleared or released the active frame before physical join", used, owner)
	}
	select {
	case err := <-closed:
		t.Fatal("Close returned before lower Write", err)
	default:
	}
	resume()
	if err := <-written; !errors.Is(err, failure) {
		t.Fatal("partial write lost its original cause", err)
	}
	if err := <-closed; !errors.Is(err, failure) || !errors.Is(l.s.PhysicalFailure(), failure) {
		t.Fatal("joined Close lost original physical failure", err)
	}
	requireClearedOutput(t, original)
	if used, owner, _ := outputBudgetState(q); used != 0 || owner != nil {
		t.Fatal("physical failure leaked the exact claim", used, owner)
	}
	if l.s.used != 2*wire || l.credit != 768<<10-2*uint32(len(body)) ||
		l.physicalAttempts != 2 || l.payloadAttempts != 2 || l.s.outbound != 0 || l.s.paidOutputHeld != 0 {
		t.Fatal("partial frame changed started debit, credit, or attempts")
	}
}

func TestJoinOutputIdleEvictionPreservesOriginalSharedCapacity(t *testing.T) {
	const wire = 48<<10 + ardp.HeaderSize
	const receive = 768<<10 + joinBatchMemory
	q := NewBudget(2*receive + joinOutputHeadroom)
	first, firstConn := newJoinOutputLane(t, q)
	neighbor, neighborConn := newJoinOutputLane(t, q)
	pressure, err := q.HoldChild(joinOutputHeadroom - wire)
	if err != nil {
		t.Fatal(err)
	}
	defer pressure()

	body := bytes.Repeat([]byte{12}, wire-ardp.HeaderSize)
	var original, other []byte
	firstConn.write = func(p []byte) (int, error) { original = p; return len(p), nil }
	neighborConn.write = func(p []byte) (int, error) {
		other = p
		if used, owner, _ := outputBudgetState(q); used != q.maximum || owner != nil {
			t.Fatal("live neighbor did not replace only the idle charge", used, owner)
		}
		return len(p), nil
	}
	writeJoinOutput(t, first, body)
	if used, owner, _ := outputBudgetState(q); used != q.maximum || owner != first.s {
		t.Fatal("first sender did not fill the budget with one idle envelope", used, owner)
	}
	writeJoinOutput(t, neighbor, body)
	if &other[0] == &original[0] {
		t.Fatal("neighbor borrowed the evicted owner's storage")
	}
	if got := q.takeJoinOutput(first.s, wire); got != nil {
		t.Fatal("the evicted Session took the neighbor's replacement")
	}
	_ = first.s.Close()
	if used, owner, _ := outputBudgetState(q); used != q.maximum-receive || owner != neighbor.s {
		t.Fatal("stale close removed a live neighbor's idle charge", used, owner)
	}
	_ = neighbor.s.Close()
	pressure()
	if used, owner, _ := outputBudgetState(q); used != 0 || owner != nil || q.children != 0 {
		t.Fatal("shared Budget retained claims after join", used, owner, q.children)
	}
}

func TestJoinOutputSameSessionReservationCanEvictBeforeBorrow(t *testing.T) {
	const wire = 48<<10 + ardp.HeaderSize
	const receive = 768<<10 + joinBatchMemory
	q := NewBudget(receive + joinOutputHeadroom)
	l, conn := newJoinOutputLane(t, q)
	pressure, err := q.HoldChild(joinOutputHeadroom - 2*wire)
	if err != nil {
		t.Fatal(err)
	}
	defer pressure()
	body := bytes.Repeat([]byte{19}, wire-ardp.HeaderSize)
	var raw []byte
	conn.write = func(p []byte) (int, error) { raw = p; return len(p), nil }
	writeJoinOutput(t, l, body)
	original := raw

	started, resume := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	conn.deadline = func() { close(started); <-resume }
	writeDone := make(chan error, 1)
	go func() {
		n, err := l.WriteFunded(body, func() (ReadFunding, error) { return nil, nil })
		if err == nil && n != len(body) {
			t.Error("short paid write", n)
		}
		writeDone <- err
	}()
	select {
	case <-started:
	case err := <-writeDone:
		t.Fatal("selected writer did not reach its deadline effect", err)
	}
	if used, owner, cached := outputBudgetState(q); used != q.maximum || owner != l.s || &cached[0] != &original[0] {
		t.Fatal("encoding began before physical admission", used, owner)
	}
	requireClearedOutput(t, original)
	l.s.mu.Lock()
	_, release, err := l.s.reserveOutputLocked(l, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body}, false)
	l.s.mu.Unlock()
	if err != nil {
		t.Fatal("same Session lost capacity to its idle block", err)
	}
	returnCompeting := sync.OnceFunc(release)
	defer returnCompeting()
	if used, owner, _ := outputBudgetState(q); used != q.maximum || owner != nil {
		t.Fatal("competing reservation did not evict only the idle block", used, owner)
	}
	unblock()
	if err := <-writeDone; err != nil {
		t.Fatal("selected writer did not fall back after eviction", err)
	}
	if &raw[0] == &original[0] {
		t.Fatal("an evicted envelope was still in use")
	}
	requireClearedOutput(t, original)
	requireClearedOutput(t, raw)
	returnCompeting()
	_ = l.s.Close()
	pressure()
	if used, owner, _ := outputBudgetState(q); used != 0 || owner != nil {
		t.Fatal("same Session leaked claims", used, owner)
	}
}
