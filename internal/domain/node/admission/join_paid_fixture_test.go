//go:build linux || darwin

package admission

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/allocation"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/token"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/join/pairing"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	epochfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	"github.com/dianabuilds/ardents-network/tests/networkfixture"
)

const (
	paidFixtureUnits       = uint64(1 << 20)
	paidWorkTraffic        = uint64(32 << 20)
	paidTerminationTraffic = uint64(64 << 10)
	paidInitialReserved    = (paidWorkTraffic * 2) + (paidTerminationTraffic * 2)
	paidRefillReserved     = uint64(32 << 20)
	paidInitialLimit       = uint64(32 << 20)
	paidQueueBudget        = uint64(327744)
	paidSharedBudget       = uint64(262208)
)

func paidLoopbackInterface() string {
	if goruntime.GOOS == "darwin" {
		return "lo0"
	}
	return "lo"
}

type paidFixture struct {
	t          *testing.T
	Signed     *networkfixture.SignedAdmission
	Facts      admission.AuthorityFacts
	Now        time.Time
	Hour       time.Time
	BudgetRoot string
	Budget     *hosting.Budget
	Bindings   [2]receiving.Receiver
	observe    func(int, receiving.Receiver) func() (receiving.Observation, error)
}

func openPaidFixture(t *testing.T) *paidFixture {
	t.Helper()
	return openPaidFixtureUnits(t, paidFixtureUnits)
}

func openPaidFixtureUnits(t *testing.T, units uint64) *paidFixture {
	t.Helper()
	signed := networkfixture.OpenSignedAdmission(t, func(spec *epochfixture.ClosedSpec) {
		node := spec.Nodes[1]
		node.NodeID = [32]byte{13}
		node.Generation = 10
		node.Endpoint = "127.0.0.1:4403"
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		node.PrivateKey = key
		spec.Nodes = append(append([]epochfixture.ClosedNode(nil), spec.Nodes...), node)
	})
	facts, now, err := signed.ObserveIssuer()
	if err != nil {
		t.Fatal(err)
	}
	hour := now.UTC().Truncate(time.Hour)
	var bindings [2]receiving.Receiver
	for i := range bindings {
		member := signed.Spec.Nodes[i+1]
		bindings[i] = receiving.Receiver{
			NetworkID: facts.NetworkID, StateGeneration: facts.StateGeneration, StateDigest: facts.StateDigest,
			ProfileDigest: facts.Digest, NodeID: member.NodeID, DutyGeneration: member.Generation,
		}
	}
	root := filepath.Join(t.TempDir(), "hosting")
	if err := hosting.Initialize(root, hosting.Policy{
		Provider: "JOIN paid owners fixture", Start: hour, End: hour.Add(4 * time.Hour),
		Unit: "MiB", Quantity: units, Directions: "tx+rx",
		Interfaces: []string{paidLoopbackInterface()}, LowWatermarkBytes: 1 << 20,
	}); err != nil {
		t.Fatal(err)
	}
	budget, err := hosting.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := budget.Close(); err != nil {
			t.Error(err)
		}
	})
	return &paidFixture{
		t: t, Signed: signed, Facts: facts, Now: now, Hour: hour,
		BudgetRoot: root, Budget: budget, Bindings: bindings,
	}
}

func paidFacts(signed *networkfixture.SignedAdmission) (admission.AuthorityFacts, time.Time, error) {
	view, err := signed.State.CurrentRuntime()
	if err != nil {
		return admission.AuthorityFacts{}, time.Time{}, err
	}
	return networkfixture.AdmissionFacts(view)
}

func paidObservation(signed *networkfixture.SignedAdmission, binding receiving.Receiver) (receiving.Observation, error) {
	view, err := signed.State.CurrentRuntime()
	if err != nil {
		return receiving.Observation{}, err
	}
	facts, now, err := networkfixture.AdmissionFacts(view)
	if err != nil {
		return receiving.Observation{}, err
	}
	return receiving.ObserveCurrentAuthority(view, facts, now, binding, facts.NotAfter)
}

func issuePaidStock(t *testing.T, fixture *paidFixture, holder *stock.Owner, side int, binding receiving.Receiver, count uint32) {
	t.Helper()
	if count == 0 || count > 32 {
		t.Fatalf("paid stock token count out of range: %d", count)
	}
	maxima := [3]uint32{0, count, 0}
	raw, digest, err := holder.Request(maxima)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := allocation.Prepare(raw, fixture.Facts.NetworkID, fixture.Now)
	if err != nil {
		t.Fatal(err)
	}
	decision, err := prepared.Decide(nil, fixture.Facts.IssuanceAuthorityKey, fixture.Now)
	if err != nil {
		t.Fatal(err)
	}
	permission := decision.Permission()
	copy(permission.Signature[:], ed25519.Sign(fixture.Signed.Spec.Authority, admission.PermissionTranscript(permission)))
	encoded, err := admission.EncodePermission(permission)
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Import(digest, encoded); err != nil {
		t.Fatal(err)
	}
	challenge := token.ClosedTokenContext{
		NetworkID: fixture.Facts.NetworkID, ProfileDigest: fixture.Facts.Digest,
		IssuerNodeID: fixture.Facts.IssuerNodeID, ReceiverNodeID: binding.NodeID,
		ReceiverDutyGeneration: binding.DutyGeneration, Class: uint8(admission.ForwardClass), WindowStart: fixture.Hour,
	}
	challenges := make([]token.ClosedTokenContext, count)
	for i := range challenges {
		challenges[i] = challenge
	}
	selection := stock.ExchangeBinding{ID: [32]byte{byte(0x40 + side)}, ProfileDigest: fixture.Facts.Digest}
	attempt, err := holder.Begin(stock.IssuanceIntent{
		Challenges: challenges, Selection: selection, Bootstrap: true, Deadline: fixture.Facts.NotAfter,
	})
	if err != nil {
		t.Fatal(err)
	}
	batch, _, err := attempt.Request()
	if err != nil {
		t.Fatal(err)
	}
	result := issuer.IssueCurrent(t.Context(), fixture.Signed.Plan, batch, quota.Bootstrap, fixture.Signed.ObserveIssuer)
	if result.Outcome != "issued-offline" || result.Response == nil {
		t.Fatalf("paid stock issuance: phase=%s outcome=%s cleanup=%v", result.Phase, result.Outcome, result.Cleanup)
	}
	err = attempt.Complete(result.Response, nil)
	clear(result.Response)
	if err != nil {
		t.Fatal(err)
	}
}

type paidWire struct {
	net.Conn
	mu             sync.Mutex
	writes         [256]int
	attemptedBytes uint64
	writeBytes     uint64
	readBytes      uint64
	frames         map[byte][][]byte
	sample         func()
	progress       func()
	writeHook      func([]byte) (int, error, bool)
}

func newPaidWire(conn net.Conn) *paidWire {
	return &paidWire{Conn: conn, frames: make(map[byte][][]byte)}
}

func (w *paidWire) NetConn() net.Conn { return w.Conn }

func (w *paidWire) Read(b []byte) (int, error) {
	n, err := w.Conn.Read(b)
	w.mu.Lock()
	w.readBytes += uint64(n)
	sample, progress := w.sample, w.progress
	w.mu.Unlock()
	if sample != nil {
		sample()
	}
	if progress != nil {
		progress()
	}
	return n, err
}

func (w *paidWire) Write(b []byte) (int, error) {
	kind := byte(0)
	if len(b) >= 7 {
		kind = b[6]
	}
	w.mu.Lock()
	hook := w.writeHook
	w.mu.Unlock()
	if hook != nil {
		if n, err, handled := hook(b); handled {
			w.recordWrite(kind, b, n)
			return n, err
		}
	}
	n, err := w.Conn.Write(b)
	w.recordWrite(kind, b, n)
	return n, err
}

func (w *paidWire) recordWrite(kind byte, b []byte, n int) {
	w.mu.Lock()
	w.writes[kind]++
	w.attemptedBytes += uint64(len(b))
	w.writeBytes += uint64(n)
	switch kind {
	case ardp.KindAdmit, ardp.KindAccept, ardp.KindClose,
		ardp.KindJoinOffer, ardp.KindJoinGrant, ardp.KindJoinDemand:
		w.frames[kind] = append(w.frames[kind], bytes.Clone(b))
	}
	sample, progress := w.sample, w.progress
	w.mu.Unlock()
	if sample != nil {
		sample()
	}
	if progress != nil {
		progress()
	}
}

func (w *paidWire) setSample(fn func()) {
	w.mu.Lock()
	w.sample = fn
	w.mu.Unlock()
}

func (w *paidWire) setProgress(fn func()) {
	w.mu.Lock()
	w.progress = fn
	w.mu.Unlock()
}

func (w *paidWire) setWriteHook(fn func([]byte) (int, error, bool)) {
	w.mu.Lock()
	w.writeHook = fn
	w.mu.Unlock()
}

func (w *paidWire) kindCount(kind byte) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writes[kind]
}

func (w *paidWire) kindFrames(kind byte) [][]byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	result := make([][]byte, len(w.frames[kind]))
	for i, frame := range w.frames[kind] {
		result[i] = bytes.Clone(frame)
	}
	return result
}

func (w *paidWire) bytesWritten() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writeBytes
}

func (w *paidWire) writeExtra() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.attemptedBytes <= w.writeBytes {
		return 0
	}
	return w.attemptedBytes - w.writeBytes
}

type paidSide struct {
	index    int
	fixture  *paidFixture
	binding  receiving.Receiver
	hello    ardp.Hello
	request  ardp.JoinRequest
	deadline time.Time

	receiverRoot string
	receiver     *receiving.Owner
	stockRoot    string
	holder       *stock.Owner

	capacity *pairing.InitialCapacity
	queue    *channel.Budget
	initial  receiving.Grant
	custody  *JoinCustody
	refill   *JoinRefill

	progress   func()
	holderWire *paidWire
	relayWire  *paidWire
	holderConn net.Conn
	relayConn  net.Conn
	nested     *paidObservedLeg
	check      func() error
	refillFn   func(context.Context, uint64, []byte) (uint64, error)

	present   channel.LimitedPresentation
	tokenMu   sync.Mutex
	tokens    [][]byte
	grants    []receiving.Grant
	grantsMu  sync.Mutex
	refillErr error

	stream    *channel.LimitedJoin
	openErr   error
	charged   uint64
	serveErr  error
	openDone  chan struct{}
	serveDone chan struct{}
}

func (s *paidSide) wireBytes() uint64 {
	if s.nested != nil {
		return s.nested.wireBytes()
	}
	return s.holderWire.bytesWritten() + s.relayWire.bytesWritten()
}

func (s *paidSide) admitFrames() [][]byte {
	if s.nested != nil {
		return s.nested.admitFrames()
	}
	return s.holderWire.kindFrames(ardp.KindAdmit)
}

func (s *paidSide) acceptCount() int {
	if s.nested != nil {
		return s.nested.acceptCount()
	}
	return len(s.relayWire.kindFrames(ardp.KindAccept))
}

func (s *paidSide) recordToken(raw []byte) {
	s.tokenMu.Lock()
	s.tokens = append(s.tokens, bytes.Clone(raw))
	s.tokenMu.Unlock()
	if s.progress != nil {
		s.progress()
	}
}

func (s *paidSide) tokenCopy(index int) []byte {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	if index < 0 || index >= len(s.tokens) {
		return nil
	}
	return bytes.Clone(s.tokens[index])
}

func (s *paidSide) tokenCount() int {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	return len(s.tokens)
}

func (s *paidSide) recordGrant(grant receiving.Grant) {
	s.grantsMu.Lock()
	s.grants = append(s.grants, grant)
	s.grantsMu.Unlock()
	if s.progress != nil {
		s.progress()
	}
}

func (s *paidSide) grantsCopy() []receiving.Grant {
	s.grantsMu.Lock()
	defer s.grantsMu.Unlock()
	return append([]receiving.Grant(nil), s.grants...)
}

type paidPair struct {
	t        *testing.T
	fixture  *paidFixture
	pair     *pairing.Pairing
	shared   *channel.Budget
	sides    [2]*paidSide
	ctx      context.Context
	cancel   context.CancelFunc
	once     sync.Once
	progress chan struct{}
}

func (p *paidPair) signalProgress() {
	select {
	case p.progress <- struct{}{}:
	default:
	}
}

func preparePaidSide(t *testing.T, p *paidPair, index int, tokensPerSide uint32, queueBudget uint64) *paidSide {
	t.Helper()
	fixture := p.fixture
	side := &paidSide{index: index, fixture: fixture, binding: fixture.Bindings[index],
		deadline: time.Now().UTC().Add(5 * time.Minute).Truncate(time.Second),
		openDone: make(chan struct{}), serveDone: make(chan struct{})}
	side.progress = p.signalProgress
	side.receiverRoot = t.TempDir()
	observer := func() (receiving.Observation, error) {
		return paidObservation(fixture.Signed, side.binding)
	}
	if fixture.observe != nil {
		observer = fixture.observe(index, side.binding)
	}
	receiver, err := receiving.Open(side.receiverRoot, side.binding, observer)
	if err != nil {
		t.Fatal(err)
	}
	side.receiver = receiver
	t.Cleanup(func() {
		if err := side.receiver.Close(); err != nil {
			t.Error(err)
		}
	})
	side.stockRoot = t.TempDir()
	if err := os.Chmod(side.stockRoot, 0700); err != nil {
		t.Fatal(err)
	}
	holder, err := stock.Open(side.stockRoot, admission.AllocationUser, func() (admission.AuthorityFacts, time.Time, error) {
		return paidFacts(fixture.Signed)
	})
	if err != nil {
		t.Fatal(err)
	}
	side.holder = holder
	t.Cleanup(func() {
		if err := side.holder.Close(); err != nil {
			t.Error(err)
		}
	})
	issuePaidStock(t, fixture, holder, index, side.binding, tokensPerSide)
	capacity, err := pairing.ReserveInitialCapacity(p.shared, paidInitialLimit)
	if err != nil {
		t.Fatal(err)
	}
	side.capacity = capacity
	side.queue = channel.NewBudget(queueBudget)
	side.hello = ardp.Hello{
		NetworkID: fixture.Facts.NetworkID, StateGeneration: fixture.Facts.StateGeneration,
		StateDigest: fixture.Facts.StateDigest, ProfileDigest: fixture.Facts.Digest,
		RecipientNodeID: side.binding.NodeID, RecipientDutyGeneration: side.binding.DutyGeneration,
		Purpose: ardp.PurposeDataJoin, Deadline: side.deadline,
		ChannelNonce: [32]byte{byte(0x30 + index), byte(0x71 + index), 0x22, 0x09},
	}
	side.request = ardp.JoinRequest{
		Side: byte(index + 1), Secret: [32]byte{0x41}, Context: [32]byte{0x52},
		Nonce: [32]byte{byte(0x60 + index)}, Deadline: side.deadline,
	}
	rawPresent, err := JoinPresentation(holder, side.hello, nil)
	if err != nil {
		t.Fatal(err)
	}
	side.present = func(ctx context.Context) ([]byte, error) {
		raw, err := rawPresent(ctx)
		if err != nil {
			return nil, err
		}
		side.recordToken(raw)
		out := bytes.Clone(raw)
		clear(raw)
		return out, nil
	}
	initialRaw, err := side.present(p.ctx)
	if err != nil {
		t.Fatal(err)
	}
	grant, custody, err := AcceptJoin(p.ctx, JoinAdmission{
		Owner: receiver, Receiver: side.binding, Hello: side.hello, Budget: fixture.Budget, Capacity: capacity,
		Work:        hosting.Traffic{Tx: paidWorkTraffic, Rx: paidWorkTraffic},
		Termination: hosting.Traffic{Tx: paidTerminationTraffic, Rx: paidTerminationTraffic},
	}, initialRaw)
	clear(initialRaw)
	if err != nil {
		t.Fatal(err)
	}
	side.initial, side.custody = grant, custody
	side.recordGrant(grant)
	refill, err := NewJoinRefill(JoinRefillConfig{
		Owner: receiver, Receiver: side.binding, Hello: side.hello, Budget: fixture.Budget,
		Custody: custody, Prior: grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	side.refill = refill
	side.refillFn = side.refill.Refill
	side.check = func() error {
		_, err := paidObservation(fixture.Signed, side.binding)
		return err
	}
	return side
}

func openPaidPairAdvanced(t *testing.T, tokens [2]uint32, queueBudget, units uint64, connect func(*testing.T, *paidPair, *paidSide) (net.Conn, net.Conn, bool)) *paidPair {
	t.Helper()
	fixture := openPaidFixtureUnits(t, units)
	return openPaidPairFixture(t, fixture, tokens, queueBudget, connect)
}

func openPaidPairFixture(t *testing.T, fixture *paidFixture, tokens [2]uint32, queueBudget uint64, connect func(*testing.T, *paidPair, *paidSide) (net.Conn, net.Conn, bool)) *paidPair {
	t.Helper()
	p := &paidPair{t: t, fixture: fixture, pair: pairing.NewPairing(nil), shared: channel.NewBudget(paidSharedBudget), progress: make(chan struct{}, 1)}
	p.ctx, p.cancel = context.WithTimeout(t.Context(), 90*time.Second)
	for i := range p.sides {
		side := preparePaidSide(t, p, i, tokens[i], queueBudget)
		p.sides[i] = side
		holderConn, relayConn, wrap := connect(t, p, side)
		if wrap {
			side.holderWire = newPaidWire(holderConn)
			side.relayWire = newPaidWire(relayConn)
			side.holderWire.setProgress(p.signalProgress)
			side.relayWire.setProgress(p.signalProgress)
			side.holderConn, side.relayConn = side.holderWire, side.relayWire
		} else {
			side.holderConn, side.relayConn = holderConn, relayConn
		}
		if side.nested != nil {
			side.nested.setProgress(p.signalProgress)
		}
	}
	t.Cleanup(func() {
		p.close()
	})
	p.start()
	return p
}

func openPaidPair(t *testing.T, tokensPerSide uint32) *paidPair {
	t.Helper()
	return openPaidPairTokens(t, [2]uint32{tokensPerSide, tokensPerSide})
}

func openPaidPairTokens(t *testing.T, tokens [2]uint32) *paidPair {
	t.Helper()
	return openPaidPairAdvanced(t, tokens, paidQueueBudget, paidFixtureUnits, func(t *testing.T, _ *paidPair, _ *paidSide) (net.Conn, net.Conn, bool) {
		holderEnd, relayEnd := net.Pipe()
		return holderEnd, relayEnd, true
	})
}

func openPaidPairHook(t *testing.T, tokens uint32, setup func(int, *paidSide)) *paidPair {
	t.Helper()
	return openPaidPairAdvanced(t, [2]uint32{tokens, tokens}, paidQueueBudget, paidFixtureUnits,
		func(t *testing.T, _ *paidPair, side *paidSide) (net.Conn, net.Conn, bool) {
			if setup != nil {
				setup(side.index, side)
			}
			holderEnd, relayEnd := net.Pipe()
			return holderEnd, relayEnd, true
		})
}

func openPaidPairUnits(t *testing.T, tokens uint32, units uint64) *paidPair {
	t.Helper()
	return openPaidPairAdvanced(t, [2]uint32{tokens, tokens}, paidQueueBudget, units,
		func(t *testing.T, _ *paidPair, _ *paidSide) (net.Conn, net.Conn, bool) {
			holderEnd, relayEnd := net.Pipe()
			return holderEnd, relayEnd, true
		})
}

func (p *paidPair) start() {
	p.t.Helper()
	for _, side := range p.sides {
		side := side
		go func() {
			defer close(side.serveDone)
			side.charged, side.serveErr = p.pair.ServeLimited(p.ctx, side.relayConn, side.hello,
				side.initial.Allowance().Bytes(), side.check, side.capacity, nil,
				func(ctx context.Context, remaining uint64, raw []byte) (uint64, error) {
					next, err := side.refillFn(ctx, remaining, raw)
					if err == nil {
						side.recordGrant(side.refill.Current())
					}
					side.refillErr = err
					return next, err
				})
		}()
		go func() {
			defer close(side.openDone)
			stream, err := channel.OpenLimitedJoin(p.ctx, side.holderConn, side.request, side.deadline,
				side.initial.Allowance().Bytes(), side.check, side.queue, side.present)
			side.stream, side.openErr = stream, err
		}()
	}
	for _, side := range p.sides {
		select {
		case <-side.openDone:
		case <-p.ctx.Done():
			p.t.Fatal("paid JOIN open did not return", p.ctx.Err())
		}
		if side.openErr != nil {
			p.t.Fatal("paid JOIN open", side.index, side.openErr)
		}
	}
}

func (p *paidPair) finish(t *testing.T) {
	t.Helper()
	for _, side := range p.sides {
		if err := side.stream.CloseWrite(); err != nil {
			t.Fatal("paid JOIN EOF", side.index, err)
		}
	}
	var eofs sync.WaitGroup
	eofs.Add(2)
	for _, side := range p.sides {
		side := side
		go func() {
			defer eofs.Done()
			var b [1]byte
			if _, err := side.stream.Read(b[:]); !errors.Is(err, io.EOF) {
				t.Errorf("paid JOIN read EOF %d: %v", side.index, err)
			}
		}()
	}
	eofs.Wait()
	if err := p.sides[0].stream.Finish(); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal("paid JOIN finish", err)
	}
	for _, side := range p.sides {
		select {
		case <-side.serveDone:
		case <-p.ctx.Done():
			t.Fatal("paid JOIN serve did not join", p.ctx.Err())
		}
		used, err := side.stream.Wait()
		wire := uint64(617) + side.wireBytes()
		if side.serveErr != nil || !errors.Is(err, io.EOF) || used != wire || side.charged != wire {
			t.Fatalf("paid JOIN joined side %d: serve=%v wait=%v used=%d charged=%d wire=%d",
				side.index, side.serveErr, err, used, side.charged, wire)
		}
	}
}

func (p *paidPair) releaseGrants() error {
	var err error
	for _, side := range p.sides {
		grants := side.grantsCopy()
		for i := len(grants) - 1; i >= 0; i-- {
			err = errors.Join(err, grants[i].Release())
		}
	}
	return err
}

func (p *paidPair) releaseCapacity() error {
	var err error
	for _, side := range p.sides {
		err = errors.Join(err, side.capacity.ReleaseJoined())
	}
	return err
}

func (p *paidPair) close() {
	p.once.Do(func() {
		if p.cancel != nil {
			p.cancel()
		}
		for _, side := range p.sides {
			if side == nil {
				continue
			}
			if side.holderWire != nil {
				_ = side.holderWire.Close()
			}
			if side.relayWire != nil {
				_ = side.relayWire.Close()
			}
		}
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for _, side := range p.sides {
			if side == nil {
				continue
			}
			if side.openDone != nil {
				select {
				case <-side.openDone:
				case <-deadline.C:
				}
			}
			if side.serveDone != nil {
				select {
				case <-side.serveDone:
				case <-deadline.C:
				}
			}
		}
		_ = p.releaseGrants()
		_ = p.releaseCapacity()
	})
}

func assertPaidBudgetFree(t *testing.T, budget *channel.Budget, want uint64) {
	t.Helper()
	if release, err := budget.HoldChild(want + 1); err == nil {
		release()
		t.Fatalf("paid budget has more than %d free bytes", want)
	}
	if want > 0 {
		release, err := budget.HoldChild(want)
		if err != nil {
			t.Fatalf("paid budget did not return %d bytes: %v", want, err)
		}
		release()
	}
}

func paidReserved(t *testing.T, budget *hosting.Budget) uint64 {
	t.Helper()
	view, err := budget.Observe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return view.ReservedBytes
}

// JoinPresentation binds one original Stock owner to the exact data JOIN
// channel. Each successful presentation is durably marked by Stock before its
// returned token can be emitted. Only a definitive local shortage before
// consumption is classified as an empty RefillShortage.
func JoinPresentation(holder *stock.Owner, hello ardp.Hello, guard func(stock.Presentation) error) (channel.LimitedPresentation, error) {
	if holder == nil {
		return nil, errors.New("original JOIN stock owner unavailable")
	}
	class, err := role.AdmissionClass(hello.Purpose)
	if err != nil || class != admission.ForwardClass || hello.Purpose != ardp.PurposeDataJoin ||
		hello.NetworkID == [32]byte{} || hello.StateGeneration == [32]byte{} || hello.StateDigest == [32]byte{} ||
		hello.ProfileDigest == [32]byte{} || hello.RecipientNodeID == [32]byte{} || hello.RecipientDutyGeneration == 0 ||
		hello.ChannelNonce == [32]byte{} || hello.Deadline.IsZero() {
		return nil, errors.New("original JOIN presentation binding unavailable")
	}
	presentation := stock.Presentation{
		NetworkID: hello.NetworkID, StateGeneration: hello.StateGeneration, StateDigest: hello.StateDigest,
		ProfileDigest: hello.ProfileDigest, RecipientNodeID: hello.RecipientNodeID,
		RecipientDutyGeneration: hello.RecipientDutyGeneration, ChannelNonce: hello.ChannelNonce, Deadline: hello.Deadline,
	}
	return func(ctx context.Context) ([]byte, error) {
		if ctx == nil {
			return nil, errors.New("original JOIN presentation caller unavailable")
		}
		if guard != nil {
			if err := guard(presentation); err != nil {
				return nil, err
			}
		}
		raw, missing, takeErr := holder.TakeAvailable(ctx, presentation, uint8(class))
		if missing && len(raw) == 0 {
			if takeErr == nil {
				takeErr = errors.New("admission token stock unavailable")
			}
			return nil, &channel.RefillShortage{Cause: takeErr}
		}
		if takeErr != nil {
			clear(raw)
			return nil, takeErr
		}
		if len(raw) != joinClosedTokenBytes {
			clear(raw)
			return nil, errors.New("route refill token length invalid")
		}
		return raw, nil
	}, nil
}
