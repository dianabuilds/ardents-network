//go:build join_limits && (linux || darwin)

package admission

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"math/big"
	"net"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

type paidParentFrames struct {
	Offers                  [2]int
	Data                    [2]uint64
	Pieces                  [2]int
	Credit, Terminal, Other [2]uint64
}

func (p paidParentFrames) since(base paidParentFrames) paidParentFrames {
	for d := range 2 {
		p.Data[d] -= base.Data[d]
		p.Pieces[d] -= base.Pieces[d]
		p.Credit[d] -= base.Credit[d]
		p.Terminal[d] -= base.Terminal[d]
		p.Other[d] -= base.Other[d]
		p.Offers[d] -= base.Offers[d]
	}
	return p
}

type paidFrameDecoder struct {
	entry                         bool
	offers                        int
	header                        [16]byte
	have                          int
	left                          uint32
	data, credit, terminal, other uint64
	pieces                        int
}

func (d *paidFrameDecoder) observe(b []byte) {
	for len(b) > 0 {
		if d.have != len(d.header) {
			n := copy(d.header[d.have:], b)
			b = b[n:]
			d.have += n
			if d.have < len(d.header) {
				continue
			}
			d.left = binary.BigEndian.Uint32(d.header[12:])
		}
		n := min(len(b), int(d.left))
		b = b[n:]
		d.left -= uint32(n)
		if d.left != 0 {
			continue
		}
		size := 16 + uint64(binary.BigEndian.Uint32(d.header[12:]))
		if d.header[6] == 6 && size == 70 {
			d.offers++
		}
		switch {
		case d.header[6] == 6 && size > 200:
			d.data += size
			d.pieces++
		case d.header[6] == 7 || d.entry && d.header[6] == 6 && size == 58:
			d.credit += size
		case d.header[6] == 9 || d.entry && d.header[6] == 6 && size == 55:
			d.terminal += size
		default:
			d.other += size
		}
		d.have = 0
	}
}

type paidParentWire struct {
	net.Conn
	mu     sync.Mutex
	frames [2]paidFrameDecoder
}

func (c *paidParentWire) NetConn() net.Conn { return c.Conn }
func (c *paidParentWire) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.mu.Lock()
	c.frames[0].observe(b[:n])
	c.mu.Unlock()
	return n, err
}
func (c *paidParentWire) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.mu.Lock()
	c.frames[1].observe(b[:n])
	c.mu.Unlock()
	return n, err
}
func (c *paidParentWire) totals() (v paidParentFrames) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, d := range c.frames {
		v.Offers[i] = d.offers
		v.Data[i], v.Pieces[i], v.Credit[i], v.Terminal[i], v.Other[i] = d.data, d.pieces, d.credit, d.terminal, d.other
	}
	return
}

type paidObservedLeg struct {
	net.Conn
	mu                    sync.Mutex
	frames                [17]int
	sent, received        uint64
	recordsIn, recordsOut int
	admits                [][]byte
	pendingKind           byte
	pendingBodyLen        int
	pendingHeader         [16]byte
	pendingBody           []byte
	gateMu                sync.Mutex
	sample                func()
	progress              func()
}

func (l *paidObservedLeg) onSample(f func()) {
	l.gateMu.Lock()
	defer l.gateMu.Unlock()
	l.sample = f
}

func (l *paidObservedLeg) setProgress(fn func()) {
	l.gateMu.Lock()
	defer l.gateMu.Unlock()
	l.progress = fn
}

func (l *paidObservedLeg) sampleNow() {
	l.gateMu.Lock()
	f, progress := l.sample, l.progress
	l.gateMu.Unlock()
	if f != nil {
		f()
	}
	if progress != nil {
		progress()
	}
}

func (l *paidObservedLeg) wireBytes() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sent + l.received
}

func (l *paidObservedLeg) admitFrames() [][]byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	frames := make([][]byte, len(l.admits))
	for i, raw := range l.admits {
		frames[i] = bytes.Clone(raw)
	}
	return frames
}

func (l *paidObservedLeg) acceptCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.frames[ardp.KindAccept]
}

func (l *paidObservedLeg) kindCount(kind byte) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.frames[kind]
}

func (l *paidObservedLeg) state() (sent, received uint64, recordsIn, recordsOut int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sent, l.received, l.recordsIn, l.recordsOut
}

func (l *paidObservedLeg) Read(b []byte) (int, error) {
	n, err := l.Conn.Read(b)
	l.mu.Lock()
	l.received += uint64(n)
	if n == 16 && string(b[:4]) == "ARDP" {
		k := b[6]
		l.frames[k]++
		body := int(binary.BigEndian.Uint32(b[12:]))
		l.recordsIn += (16 + body + 16255) / 16256
		if k == ardp.KindAdmit {
			l.pendingKind = k
			l.pendingBodyLen = body
			copy(l.pendingHeader[:], b[:16])
			l.pendingBody = l.pendingBody[:0]
		}
	} else if l.pendingKind == ardp.KindAdmit && l.pendingBodyLen > 0 {
		take := min(n, l.pendingBodyLen)
		l.pendingBody = append(l.pendingBody, b[:take]...)
		l.pendingBodyLen -= take
		if l.pendingBodyLen == 0 {
			frame := append(bytes.Clone(l.pendingHeader[:]), l.pendingBody...)
			l.admits = append(l.admits, frame)
			l.pendingKind = 0
		}
	}
	l.mu.Unlock()
	l.sampleNow()
	return n, err
}

func (l *paidObservedLeg) Write(b []byte) (int, error) {
	k := b[6]
	l.mu.Lock()
	l.frames[k]++
	l.recordsOut += (len(b) + 16255) / 16256
	l.mu.Unlock()
	n, err := l.Conn.Write(b)
	l.mu.Lock()
	l.sent += uint64(n)
	l.mu.Unlock()
	l.sampleNow()
	return n, err
}

type paidNestedMeta struct {
	wire     *paidObservedLeg
	totals   func() [2]uint64
	receipts func() [2]paidParentFrames
}

func paidNestedTLS(t *testing.T, al, bl net.Conn, end time.Time) (*tls.Conn, *tls.Conn) {
	t.Helper()
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: end, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, public, key)
	if err != nil {
		t.Fatal(err)
	}
	var server *tls.Conn
	accepted := make(chan error, 1)
	go func() {
		conn, err := roletls.AcceptRole(t.Context(), bl, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, end)
		server = conn
		accepted <- err
	}()
	var pinned [32]byte
	copy(pinned[:], public)
	secured, err := roletls.OpenRole(t.Context(), al, pinned, end)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-accepted; err != nil {
		t.Fatal(err)
	}
	return secured, server
}

const paidNestedParentLimit = 64 << 20

func paidNestedHolderPath(t *testing.T, end time.Time, allowance uint64) (net.Conn, *channel.Budget, net.Conn, func() [2]uint64, func() [2]paidParentFrames) {
	t.Helper()
	left, right := net.Pipe()
	observed := [2]*paidParentWire{nil, {Conn: right, frames: [2]paidFrameDecoder{{entry: true}, {entry: true}}}}
	q, peerBudget := channel.NewBudget(4<<20), channel.NewBudget(4<<20)
	parent := func(b *channel.Budget, wire net.Conn) (*channel.Session, chan *channel.Lane) {
		t.Helper()
		var in chan *channel.Lane
		handler := channel.Handlers{}
		if b == peerBudget {
			in = make(chan *channel.Lane, 1)
			handler.Open = func(ctx context.Context, l *channel.Lane, _ []byte) error { in <- l; <-ctx.Done(); return nil }
		}
		release, err := b.HoldControl()
		if err != nil {
			t.Fatal(err)
		}
		s := channel.Prepare(t.Context(), wire, end, paidNestedParentLimit, nil, false, b, handler)
		window, err := b.ReserveForwardingReceive()
		if err == nil {
			err = s.UseForwardingReceive(window)
		}
		if err != nil {
			t.Fatal(err)
		}
		s.Start()
		t.Cleanup(func() { _ = s.Close(); release() })
		return s, in
	}
	target := ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Deadline: end, Purpose: uint8(ardp.PurposeForwarding)}
	entry, _ := parent(q, left)
	_, outer := parent(peerBudget, observed[1])
	child, err := entry.Open(t.Context(), t.Context(), ardp.EncodeOpen(target, false))
	if err != nil {
		t.Fatal("Entry OPEN", err)
	}
	a, b := paidNestedTLS(t, child, <-outer, end)
	interior, _ := parent(q, transport.Retain(a))
	observed[0] = &paidParentWire{Conn: transport.Retain(b)}
	_, inner := parent(peerBudget, observed[0])
	target.Purpose = uint8(ardp.PurposeDataJoin)
	target.RecipientNodeID = [32]byte{2}
	res, err := interior.ReserveJoinTarget(t.Context(), t.Context(), entry, child, allowance, false, target)
	if err != nil {
		t.Fatal("reserve", err)
	}
	t.Cleanup(res.ReleaseJoined)
	role, err := res.OpenTarget()
	if err != nil {
		t.Fatal("Interior OPEN", err)
	}
	t.Cleanup(role.FinishDiscardInput)
	a, b = paidNestedTLS(t, role, <-inner, end)
	if err := role.BeginRole(); err != nil {
		t.Fatal(err)
	}
	if err := res.BindNested(a); err != nil {
		t.Fatal("bind", err)
	}
	remote, err := transport.RetainBoundedTLS(b, 16256)
	if err != nil {
		t.Fatal(err)
	}
	used := func(s *channel.Session) uint64 {
		return paidNestedParentLimit + 1 - uint64(sort.Search(int(paidNestedParentLimit)+1, func(i int) bool { return !s.HasRemaining(uint64(i)) }))
	}
	base := [2]uint64{used(interior), used(entry)}
	initial := [2]paidParentFrames{observed[0].totals(), observed[1].totals()}
	return a, q, remote, func() [2]uint64 { return [2]uint64{used(interior) - base[0], used(entry) - base[1]} }, func() [2]paidParentFrames {
		return [2]paidParentFrames{observed[0].totals().since(initial[0]), observed[1].totals().since(initial[1])}
	}
}

type paidNestedPeak struct {
	mu              sync.Mutex
	offers, grants  [2]uint8
	demands         [2]uint8
	busy, protected uint64
	samples         int
}

func (p *paidNestedPeak) observe(s channel.JoinFeedbackSnapshot) {
	if s.Protected == 0 && s.Busy == 0 && s.Offers == [2]uint8{} && s.Grants == [2]uint8{} && s.Demands == [2]uint8{} {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.samples++
	for d := range 2 {
		p.offers[d] = max(p.offers[d], s.Offers[d])
		p.grants[d] = max(p.grants[d], s.Grants[d])
		p.demands[d] = max(p.demands[d], s.Demands[d])
	}
	p.busy = max(p.busy, s.Busy)
	if p.protected == 0 || s.Protected < p.protected {
		p.protected = s.Protected
	}
}

func (p *paidNestedPeak) check(t *testing.T, side int) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.samples == 0 || p.busy > 8<<10 || p.protected < 16<<10 {
		t.Fatalf("paid holder bounds side %d: samples=%d busy=%d protected=%d", side, p.samples, p.busy, p.protected)
	}
	for d := range 2 {
		if p.offers[d] > 12 || p.grants[d] > 12 || p.demands[d] > 12 {
			t.Fatalf("paid holder slots side %d: offers=%v grants=%v demands=%v", side, p.offers, p.grants, p.demands)
		}
	}
}

func openPaidNestedPair(t *testing.T, tokensPerSide uint32) (*paidPair, [2]*paidNestedMeta) {
	t.Helper()
	var metas [2]*paidNestedMeta
	p := openPaidPairAdvanced(t, [2]uint32{tokensPerSide, tokensPerSide}, 4<<20, paidFixtureUnits, func(t *testing.T, _ *paidPair, side *paidSide) (net.Conn, net.Conn, bool) {
		local, queue, remote, totals, receipts := paidNestedHolderPath(t, side.deadline, paidInitialLimit)
		side.queue = queue
		observed := &paidObservedLeg{Conn: remote}
		side.nested = observed
		metas[side.index] = &paidNestedMeta{wire: observed, totals: totals, receipts: receipts}
		return local, observed, false
	})
	return p, metas
}

func TestJoinPaidRefillNestedTLS(t *testing.T) {
	const perDirection = 25 << 20
	p, metas := openPaidNestedPair(t, 6)
	if got := paidReserved(t, p.fixture.Budget); got != 2*paidInitialReserved {
		t.Fatalf("paid nested initial Hosting coverage: got=%d", got)
	}
	var peaks [2]paidNestedPeak
	for i, side := range p.sides {
		i, side := i, side
		sample := func() { peaks[i].observe(side.stream.FeedbackSnapshot()) }
		if side.nested != nil {
			side.nested.onSample(sample)
		} else {
			side.relayWire.setSample(sample)
		}
	}
	sent := [2]int{}
	first := 0
	const chunk = 1 << 20
	for sent[0] < perDirection || sent[1] < perDirection {
		dir := first
		if sent[dir] >= perDirection {
			dir = 1 - dir
		}
		n := min(perDirection-sent[dir], chunk)
		p.transferOne(t, dir, n)
		sent[dir] += n
		p.assertLiveBounds(t)
		first = 1 - first
	}
	p.waitRefillsSettled(t)
	p.assertStableAccounting(t)
	p.finish(t)
	for i := range p.sides {
		peaks[i].check(t, i)
	}
	for i, meta := range metas {
		sent, received, recordsIn, recordsOut := meta.wire.state()
		for level, observed := range meta.receipts() {
			projected := sent + received + uint64((recordsIn+recordsOut)*(level+1)*38)
			controls := observed.Credit[0] + observed.Credit[1] + observed.Terminal[0] + observed.Terminal[1]
			actual := observed.Data[0] + observed.Data[1] + observed.Other[0] + observed.Other[1]
			if actual != projected || meta.totals()[level] != projected+controls {
				t.Fatalf("paid nested path side %d level %d: totals=%d observed=%+v projected=%d",
					i, level, meta.totals()[level], observed, projected)
			}
		}
	}
	var refills uint64
	for i, side := range p.sides {
		refills += uint64(len(side.grantsCopy()) - 1)
		if len(side.grantsCopy()) < 3 {
			t.Fatalf("paid nested expected two sequential refills side %d", i)
		}
		if metas[i].wire.kindCount(ardp.KindJoinOffer) <= 12 || metas[i].wire.kindCount(ardp.KindJoinGrant) <= 12 {
			t.Fatalf("paid nested expected more than twelve controls side %d: offers=%d grants=%d",
				i, metas[i].wire.kindCount(ardp.KindJoinOffer), metas[i].wire.kindCount(ardp.KindJoinGrant))
		}
	}
	if got, want := paidReserved(t, p.fixture.Budget), 2*paidInitialReserved+refills*paidRefillReserved; got != want {
		t.Fatalf("paid nested Hosting coverage after join: got=%d want=%d", got, want)
	}
	if err := p.releaseGrants(); err != nil {
		t.Fatal("paid nested grant release", err)
	}
	if err := p.releaseCapacity(); err != nil {
		t.Fatal("paid nested capacity release", err)
	}
	if got := paidReserved(t, p.fixture.Budget); got != 0 {
		t.Fatalf("paid nested Hosting coverage after release: got=%d", got)
	}
	for _, side := range p.sides {
		if side.refillErr != nil {
			t.Fatalf("paid nested refill error side %d: %v", side.index, side.refillErr)
		}
		assertPaidBudgetFree(t, side.queue, 1015808)
	}
	assertPaidBudgetFree(t, p.shared, paidSharedBudget)
}
