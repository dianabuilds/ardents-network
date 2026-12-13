//go:build linux || darwin

package receiver

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	descriptorstore "github.com/dianabuilds/ardents-network/internal/domain/reachability/store"
	"github.com/dianabuilds/ardents-network/internal/domain/route"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/bootstrap"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/introduction"
	issuertransport "github.com/dianabuilds/ardents-network/internal/domain/route/issuer"
	"github.com/dianabuilds/ardents-network/internal/domain/route/join/pairing"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	rolequic "github.com/dianabuilds/ardents-network/internal/domain/route/transport/quic"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

// Each forwarding direction borrows one buffer through its last physical write.
var forwardCopyBuffers = sync.Pool{New: func() any { b := make([]byte, ardp.HeaderSize+ardp.MaximumBodySize); return &b }}

// ReceiverConfig binds one actual new receiving forwarding duty. Admit must
// call receiving.Owner.Accept with its genuine Hosting capacity callback.
type ReceiverConfig struct {
	Authority   role.Authority
	Certificate tls.Certificate
	Admit       Admit
	Refill      Refill
	// ReserveBootstrap reserves actual Hosting work and termination before
	// pending child TLS. Its return is retained through physical lane finish.
	// It supplies resources only, never Admission or issuer authority.
	ReserveBootstrap func(context.Context, time.Time) (func() error, error)
	// Issue calls the genuine issuing owner with the exact canonical batch.
	// The transport derives bootstrap from its immutable incoming claim.
	Issue            func(context.Context, []byte, bool) ([]byte, error)
	DecidePermission role.PermissionDecision
	// Introduction is borrowed from a ready original Route owner. Composition
	// alone closes its native History after this Receiver's physical join.
	Introduction *introduction.Registry
	// DescriptorStore is the genuine separately owned receiving Store. Command
	// composition closes its root only after this Receiver has physically joined.
	DescriptorStore *descriptorstore.Store
}

// Receiver owns its listener, in-flight handshakes, admitted parents and all
// forwarding descendants. Admission/spend roots are closed by composition only
// after Close returns its retained joined result.
type Receiver struct {
	config                ReceiverConfig
	listener              transport.ClosedSharedCarrierListener
	ctx                   context.Context
	cancel                context.CancelFunc
	mu                    sync.Mutex
	connections           map[net.Conn]struct{}
	acceptedFrames        map[*framing.Session]struct{}
	workers               sync.WaitGroup
	done                  chan struct{}
	once                  sync.Once
	interruptOnce         sync.Once
	listenerOnce          sync.Once
	listenerErr           error
	queues                *framing.Budget
	bootstrap             *bootstrap.Budget
	pool                  nodePool
	err, closeErr         error
	peerErr, peerCloseErr error
	registrations         *introduction.Registry
	joins                 *pairing.Pairing
	issuerWork            chan struct{}
	issuerWaiting         chan struct{}
}

func Listen(ctx context.Context, config ReceiverConfig) (*Receiver, error) {
	if ctx == nil || config.Admit == nil {
		return nil, errors.New("route receiving composition absent")
	}
	m, err := config.Authority.Member()
	if err != nil {
		return nil, err
	}
	key, ok := config.Certificate.PrivateKey.(ed25519.PrivateKey)
	forwarding := (m.RoleDomain == 1 || m.RoleDomain == 3 || m.RoleDomain == 4) && (m.Subrole == 1 || m.Subrole == 2)
	introductionDuty := m.RoleDomain == 4 && m.Subrole == 3
	joinDuty := m.RoleDomain == 2 && m.Subrole == 4
	issuerDuty := m.RoleDomain == 2 && m.Subrole == 6
	authorizationDuty := m.RoleDomain == 2 && m.Subrole == 7
	resolutionDuty := m.RoleDomain == 2 && m.Subrole == 5
	if !ok || len(key) != ed25519.PrivateKeySize || string(key.Public().(ed25519.PublicKey)) != string(m.PublicKey[:]) || (!forwarding && !introductionDuty && !joinDuty && !issuerDuty && !authorizationDuty && !resolutionDuty) || (issuerDuty && config.Issue == nil) || authorizationDuty != (config.DecidePermission != nil) || (resolutionDuty != (config.DescriptorStore != nil)) {
		return nil, errors.New("route receiving duty or private key differs")
	}
	if err := ValidateCarrier(m.CarrierProfile); err != nil {
		return nil, err
	}
	child, cancel := context.WithCancel(ctx)
	r := &Receiver{config: config, ctx: child, cancel: cancel, connections: make(map[net.Conn]struct{}), done: make(chan struct{}), queues: framing.NewBudget(64 << 20), bootstrap: bootstrap.NewBudget()}
	r.joins = r.newJoinPairing()
	if issuerDuty || authorizationDuty {
		r.issuerWork = make(chan struct{}, 1)
		r.issuerWaiting = make(chan struct{}, 1)
	}
	if introductionDuty {
		if config.Introduction == nil {
			cancel()
			return nil, errors.New("introduction independent roots absent")
		}
		binding := introduction.Binding{NetworkID: config.Authority.Profile.Network, ProfileDigest: config.Authority.Profile.Digest, ReceiverNodeID: m.NodeID, ReceiverDutyGeneration: m.DutyGeneration}
		if err := config.Introduction.BindReceiver(binding); err != nil {
			cancel()
			return nil, err
		}
		r.registrations = config.Introduction
	} else if config.Introduction != nil {
		cancel()
		return nil, errors.New("introduction history supplied to another duty")
	}
	verify := func(key [32]byte) bool {
		_, err := r.peer(key)
		return err == nil
	}
	err = transport.ValidateSharedListener(m.Endpoint, config.Certificate, verify, 16)
	if err == nil {
		switch transport.CarrierProfile(m.CarrierProfile) {
		case transport.ClosedCarrierTCP:
			r.listener, err = roletls.ListenShared(m.Endpoint, config.Certificate, verify, 16)
		case transport.ClosedCarrierQUIC:
			r.listener, err = rolequic.ListenShared(m.Endpoint, config.Certificate, verify, 16)
		default:
			err = errors.New("closed shared carrier profile is unsupported")
		}
	}
	if err != nil {
		cancel()
		return nil, err
	}
	if _, err := r.currentMember(); err != nil {
		cancel()
		return nil, errors.Join(err, r.closeListener())
	}
	go r.run()
	return r, nil
}

func (r *Receiver) peer(key [32]byte) (network.Member, error) {
	if r.registrations == nil {
		v, m, err := r.config.Authority.ObserveMember()
		if err != nil {
			return network.Member{}, err
		}
		return adjacentPeer(v, m, key)
	}
	m, err := r.currentMember()
	if err != nil {
		return network.Member{}, err
	}
	v, err := r.config.Authority.Current()
	if err != nil {
		return network.Member{}, err
	}
	return adjacentPeer(v, m, key)
}

// One pure adjacency policy consumes the exact local and peer facts from its
// caller's fresh observation. It grants no observation or lifetime itself.
func adjacentPeer(v network.RuntimeView, m network.Member, key [32]byte) (network.Member, error) {
	peer, err := v.MemberByKey(key, time.Now())
	expectedSubrole := uint8(1)
	allowedDomain := peer.RoleDomain == m.RoleDomain
	if m.Subrole == 3 {
		expectedSubrole = 2
		if m.RoleDomain == 4 {
			allowedDomain = peer.RoleDomain == 1 || peer.RoleDomain == 4
		}
	}
	if m.RoleDomain == 2 && m.Subrole == 4 {
		expectedSubrole = 2
		allowedDomain = peer.RoleDomain == 1 || peer.RoleDomain == 3
	}
	if m.RoleDomain == 2 && (m.Subrole == 5 || m.Subrole == 6 || m.Subrole == 7) {
		expectedSubrole = 2
		allowedDomain = peer.RoleDomain == 1
	}
	if err != nil || !route.CarrierPermitted(peer.CarrierProfile) || role.Conflicting(m, peer) || !allowedDomain || peer.Subrole != expectedSubrole {
		return network.Member{}, errors.Join(errors.New("route adjacent Node peer unavailable"), err)
	}
	return peer, nil
}

// currentMember keeps native Introduction checks outside foreign observations
// and lifecycle locks. A native read is followed by a fresh original authority
// observation; History never calls back into this Receiver or its borrower.
func (r *Receiver) currentMember() (network.Member, error) {
	m, err := r.config.Authority.Member()
	if err != nil || r.registrations == nil {
		return m, err
	}
	p := r.config.Authority.Profile
	if err := r.registrations.Check(introduction.Binding{NetworkID: p.Network, ProfileDigest: p.Digest, ReceiverNodeID: m.NodeID, ReceiverDutyGeneration: m.DutyGeneration}); err != nil {
		if original := r.registrations.Failure(); original != nil {
			err = original
		}
		return network.Member{}, err
	}
	return r.config.Authority.Member()
}

func (r *Receiver) run() {
	defer close(r.done)
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-r.ctx.Done():
				r.interrupt()
				return
			case <-ticker.C:
				if _, err := r.currentMember(); err != nil {
					r.record(err)
					r.cancel()
				}
			}
		}
	}()
	defer func() {
		r.cancel()
		r.interrupt()
		r.workers.Wait()
		r.record(r.pool.Close())
		<-watchDone
	}()
	for {
		accepted, err := r.listener.Accept(r.ctx, 10*time.Second)
		if err != nil {
			if transport.IsClosedSharedPeerFailure(err) {
				continue
			}
			if r.ctx.Err() == nil || (err != r.ctx.Err() && !transport.IsSharedListenerStop(err)) {
				r.record(err)
			}
			return
		}
		accepted.Connection = transport.Retain(accepted.Connection)
		r.mu.Lock()
		if r.ctx.Err() != nil || len(r.connections) >= 1024 {
			r.mu.Unlock()
			r.record(accepted.Connection.Close())
			continue
		}
		r.connections[accepted.Connection] = struct{}{}
		r.workers.Add(1)
		r.mu.Unlock()
		go func() {
			defer r.workers.Done()
			conn := accepted.Connection
			defer func() {
				r.recordAcceptedClose(conn, conn.Close())
				r.mu.Lock()
				delete(r.connections, conn)
				r.mu.Unlock()
			}()
			if accepted.Kind == transport.ClosedSharedDirect {
				m, err := r.config.Authority.Member()
				if err == nil && m.Subrole == 1 {
					_ = r.serveRole(r.ctx, conn, nil, nil, nil)
				}
			} else {
				_ = r.serveOuter(r.ctx, accepted)
			}
		}()
	}
}

func (r *Receiver) record(err error) {
	r.recordWithPeerEvidence(err, err)
}

func (r *Receiver) recordWithPeerEvidence(err, evidence error) {
	if err != nil {
		r.mu.Lock()
		r.err = errors.Join(r.err, err)
		r.peerErr = errors.Join(r.peerErr, evidence)
		r.mu.Unlock()
	}
}
func (r *Receiver) interrupt() {
	// The generation is already canceled, so run cannot publish another accepted
	// borrower. Interrupt accepted connections while the shared transport still
	// exists: QUIC Transport.Close otherwise destroys them without sending their
	// connection-close packet, leaving peers to discover retirement by timeout.
	r.interruptOnce.Do(func() {
		// The pool stops its outgoing sessions now and joins their physical Close
		// independently: a slow outgoing Close must not hold a distinct incoming
		// request or the listener. The final wait retains that join.
		poolStopped := r.pool.interrupt()
		r.mu.Lock()
		connections := make([]net.Conn, 0, len(r.connections))
		for conn := range r.connections {
			connections = append(connections, conn)
		}
		r.mu.Unlock()

		var interrupted sync.WaitGroup
		for _, conn := range connections {
			interrupted.Go(func() {
				_ = conn.SetDeadline(time.Now())
				_ = conn.Close()
			})
		}
		interrupted.Wait()
		// Listener close interrupts unaccepted handshakes and releases its shared
		// socket. Worker/resource join remains the responsibility of run and Close.
		_ = r.closeListener()
		<-poolStopped
	})
}

// Done signals joined listener retirement. Close retains the terminal result.
func (r *Receiver) Done() <-chan struct{} { return r.done }
func (r *Receiver) Close() error {
	if r == nil {
		return nil
	}
	r.once.Do(func() {
		r.cancel()
		r.interrupt()
		<-r.done
		r.mu.Lock()
		listenerErr := r.closeListener()
		r.closeErr = errors.Join(r.err, listenerErr)
		r.peerCloseErr = errors.Join(r.peerErr, listenerErr)
		r.mu.Unlock()
	})
	return r.closeErr
}

func (r *Receiver) serveOuter(ctx context.Context, accepted transport.ClosedSharedCarrier) (result error) {
	releaseControl, err := r.queues.HoldControl()
	if err != nil {
		return err
	}
	defer releaseControl()
	conn := accepted.Connection
	if err := r.setOuterDeadline(conn, time.Now().Add(10*time.Second)); err != nil {
		return err
	}
	h, err := framing.ReadHello(conn)
	if err != nil {
		return err
	}
	member, err := r.config.Authority.Hello(h, true)
	if err != nil {
		return err
	}
	peer, err := r.peer(accepted.NodeKey)
	if err != nil {
		return err
	}
	if err := framing.Accept(conn); err != nil {
		return err
	}
	if err := r.setOuterDeadline(conn, h.Deadline); err != nil {
		return err
	}
	check := func() error { return r.checkOuterPeer(h, peer, accepted.NodeKey) }
	adjacency := r.bootstrap.Adjacency()
	defer adjacency.Seal()
	// Preparation is synchronous; Open owns the later physical work. A
	// handler's Finish and parent Close join that work before returning its
	// reservation. The map transfers only that exact lane's resource lifetime.
	type bootstrapWork struct {
		claim    *bootstrap.Claim
		terminal *bootstrap.Termination
		release  func() error
	}
	var bootstrapChildren sync.Map
	s := framing.PrepareNodeCarrier(ctx, conn, h.Deadline, check, true, r.queues, framing.Handlers{PrepareOpen: func(l *framing.Lane, body []byte) error {
		nodeOpen, err := ardp.DecodeNodeOpen(body)
		if err != nil {
			return errors.New("route Node OPEN restriction unavailable")
		}
		var claim *bootstrap.Claim
		var bootstrapState *bootstrapWork
		if nodeOpen.Restriction == ardp.IssuerBootstrapChild {
			terminal, terminalErr := r.bootstrap.HoldTermination(l.Deadline())
			work := &bootstrapWork{terminal: terminal}
			bootstrapState = work
			if terminal != nil {
				if err := l.RetainUntilFinish(func() {
					bootstrapChildren.Delete(l)
					if work.release != nil {
						r.record(work.release())
					}
					work.terminal.ReleaseAfterJoin()
					claim.ReleaseAfterJoin()
				}); err != nil {
					terminal.ReleaseAfterJoin()
					return err
				}
			}
			if err := l.ConstrainTraffic(bootstrap.LaneBytes, func(cost uint64, closing bool) error {
				if closing {
					if cost != ardp.HeaderSize+1 || terminal == nil {
						return errors.Join(errors.New("bootstrap terminal output unavailable"), terminalErr)
					}
					return terminal.Emit()
				}
				return claim.ChargeOutput(cost)
			}); err != nil {
				return err
			}
			if terminalErr != nil {
				return terminalErr
			}
			if err := l.ConstrainQueues(r.bootstrap.Queues()); err != nil {
				return err
			}
			bootstrapChildren.Store(l, work)
		}
		opened := nodeOpen.Recipient
		if !time.Now().Before(opened.Deadline) {
			return errors.New("route OPEN facts invalid")
		}
		if opened.RecipientNodeID != h.RecipientNodeID || opened.RecipientDutyGeneration != h.RecipientDutyGeneration || opened.Deadline.After(h.Deadline) {
			return errors.New("route Node child binding differs")
		}
		if err := l.Bound(opened.Deadline); err != nil {
			return err
		}
		// The frame check reobserves this same immutable outer binding.
		// Capacity preparation adds no storage observation to the sole reader.
		m := member
		if m.RoleDomain == 4 && m.Subrole == 3 && !introductionChildPermitted(peer.RoleDomain, opened.Purpose) {
			return errors.New("route Introduction child purpose differs from adjacent Node")
		}
		if !((m.Subrole == 2 && opened.Purpose == 7) || (m.RoleDomain == 4 && m.Subrole == 3 && (opened.Purpose == 4 || opened.Purpose == 5)) || (m.RoleDomain == 2 && m.Subrole == 4 && opened.Purpose == 6) || (m.RoleDomain == 2 && m.Subrole == 5 && opened.Purpose == 3) || (m.RoleDomain == 2 && m.Subrole == 6 && opened.Purpose == 1) || (m.RoleDomain == 2 && m.Subrole == 7 && opened.Purpose == uint8(ardp.PurposeAuthorization))) {
			return errors.New("route Interior child unavailable")
		}
		if nodeOpen.Restriction == ardp.IssuerBootstrapChild {
			if !(m.RoleDomain == 1 && m.Subrole == 2 && opened.Purpose == uint8(ardp.PurposeForwarding)) && !(m.RoleDomain == 2 && m.Subrole == 6 && opened.Purpose == uint8(ardp.PurposeIssuer)) && !(m.RoleDomain == 2 && m.Subrole == 7 && opened.Purpose == uint8(ardp.PurposeAuthorization)) {
				return errors.New("bootstrap child duty unavailable")
			}
			claim, err = adjacency.Reserve(opened.Deadline)
			if err != nil {
				return err
			}
			bootstrapState.claim = claim
			if restriction, err := claim.Restriction(); err != nil || restriction != nodeOpen.Restriction {
				return errors.Join(errors.New("bootstrap child reservation unavailable"), err)
			}
			opened.Deadline = claim.Deadline()
			if err := l.Bound(opened.Deadline); err != nil {
				return err
			}
		}
		return nil
	}, Open: func(ctx context.Context, l *framing.Lane, body []byte) error {
		nodeOpen, err := ardp.DecodeNodeOpen(body)
		if err != nil {
			return err
		}
		opened := nodeOpen.Recipient
		_, err = r.config.Authority.Hello(h, true)
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		var bootstrapClaim *bootstrap.Claim
		if nodeOpen.Restriction == ardp.IssuerBootstrapChild {
			value, ok := bootstrapChildren.Load(l)
			if !ok || r.config.ReserveBootstrap == nil {
				return errors.New("bootstrap physical reservation unavailable")
			}
			work := value.(*bootstrapWork)
			bootstrapClaim = work.claim
			// No storage I/O runs on the sole framing reader. Even a late or
			// refused reservation return remains owned until this handler joins.
			work.release, err = r.config.ReserveBootstrap(ctx, l.Deadline())
			if err != nil || work.release == nil {
				r.recordReservationReturn(err)
				return errors.Join(errors.New("bootstrap physical capacity unavailable"), err)
			}
			_, err = r.config.Authority.Hello(h, true)
			if err = errors.Join(err, ctx.Err()); err != nil {
				return err
			}
		}
		accept := roletls.AcceptRole
		if opened.Purpose == uint8(ardp.PurposeDataJoin) {
			accept = roletls.AcceptJoinRole
		}
		secured, err := accept(ctx, l, r.config.Certificate, l.Deadline())
		if err != nil {
			return err
		}
		if err := l.BeginRole(); err != nil {
			return errors.Join(err, secured.Close())
		}
		return r.serveRole(ctx, transport.Retain(secured), l, &opened, bootstrapClaim)
	}})
	defer r.trackAcceptedSession(s)()
	s.Start()
	<-s.Done()
	return r.finishSession(s)
}

// Before framing takes ownership, the Receiver retains deadline failures on
// the accepted Carrier. A closed socket from our own interruption is expected.
func (r *Receiver) setOuterDeadline(conn net.Conn, deadline time.Time) error {
	err := conn.SetDeadline(deadline)
	if err == nil {
		return nil
	}
	closed := err == net.ErrClosed || err == io.ErrClosedPipe
	if op, ok := err.(*net.OpError); ok {
		closed = op.Err == net.ErrClosed
	}
	if r.ctx.Err() == nil || !closed {
		r.record(fmt.Errorf("route receiving Carrier setup deadline: %w", err))
	}
	return err
}

func (r *Receiver) finishSession(s *framing.Session) error {
	err := s.Close()
	if physical := s.PhysicalFailure(); physical != nil {
		r.recordWithPeerEvidence(fmt.Errorf("route receiving framing retirement: %w", physical), r.frameEvidence(physical))
	}
	return err
}

// Pairing retains the lower lane's CLOSE as well as the enclosing Session.
// Both sides are still tracked until Serve returns. Keep the original result
// and check each side's physical owner before either handler can leave.
func (r *Receiver) newJoinPairing() *pairing.Pairing {
	return pairing.NewPairing(func(err error) {
		if err != nil {
			r.recordWithPeerEvidence(err, r.frameEvidence(err))
		}
	})
}

func (r *Receiver) frameEvidence(err error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.frameEvidenceLocked(err)
}

func (r *Receiver) frameEvidenceLocked(err error) error {
	for accepted := range r.acceptedFrames {
		if accepted.OwnsPeerPhysicalFailure(err) {
			return &acceptedPeerFailure{cause: err, session: accepted}
		}
	}
	// A paired result can contain one physical failure from each Carrier.
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return err
	}
	children := joined.Unwrap()
	if len(children) == 0 {
		return err
	}
	evidence := make([]error, len(children))
	for i, child := range children {
		if child == nil {
			return err
		}
		evidence[i] = r.frameEvidenceLocked(child)
	}
	return errors.Join(evidence...)
}

func (r *Receiver) trackAcceptedSession(s *framing.Session) func() {
	r.mu.Lock()
	if r.acceptedFrames == nil {
		r.acceptedFrames = make(map[*framing.Session]struct{})
	}
	r.acceptedFrames[s] = struct{}{}
	r.mu.Unlock()
	return func() { r.mu.Lock(); delete(r.acceptedFrames, s); r.mu.Unlock() }
}

// acceptedPeerFailure is minted only for an accepted Carrier's own joined
// physical result. It preserves the original error for all other consumers.
type acceptedPeerFailure struct {
	cause   error
	session *framing.Session
	carrier net.Conn
}

func (e *acceptedPeerFailure) Error() string { return e.cause.Error() }
func (e *acceptedPeerFailure) Unwrap() error { return e.cause }

func (r *Receiver) recordAcceptedClose(conn net.Conn, err error) {
	evidence := err
	if conn != nil && transport.IsPeerRetirementCause(err) {
		evidence = &acceptedPeerFailure{cause: err, carrier: conn}
	}
	r.recordWithPeerEvidence(err, evidence)
}

// PeerRetirementOnly reports whether the complete retained Close result is
// exclusively physical peer retirement on accepted Carriers. Call after Close.
func (r *Receiver) PeerRetirementOnly() bool {
	if r == nil {
		return false
	}
	return acceptedPeerFailureTree(r.peerCloseErr)
}

func acceptedPeerFailureTree(err error) bool {
	switch failure := err.(type) {
	case *acceptedPeerFailure:
		return failure.cause != nil && (failure.session != nil) != (failure.carrier != nil)
	case interface{ Unwrap() []error }:
		children := failure.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !acceptedPeerFailureTree(child) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return acceptedPeerFailureTree(failure.Unwrap())
	default:
		return false
	}
}

// The outer Carrier accepts both Introduction and Source Interiors, but each
// retains its own permitted child purpose before any role TLS or admission.
func introductionChildPermitted(parentDomain, purpose uint8) bool {
	return parentDomain == 4 && purpose == uint8(ardp.PurposeIntroduction) ||
		parentDomain == 1 && purpose == uint8(ardp.PurposeSubmission)
}

func (r *Receiver) serveRole(ctx context.Context, conn net.Conn, outer *framing.Lane, opened *ardp.Open, bootstrapClaim *bootstrap.Claim) (result error) {
	end := time.Now().Add(10 * time.Second)
	if callerEnd, ok := ctx.Deadline(); ok {
		end = framing.MinDeadline(callerEnd, end)
	}
	if outer != nil {
		end = framing.MinDeadline(outer.Deadline(), end)
	}
	releaseControl, err := r.queues.HoldControl()
	if err != nil {
		return err
	}
	defer releaseControl()
	if err := conn.SetDeadline(end); err != nil {
		return err
	}
	wait, finishWait := context.WithDeadline(ctx, end)
	defer finishWait()
	capacity := &admissionRetirement{registry: r.registrations, joinQueues: r.queues}
	start, err := readChannelStart(wait, conn, r.config.Authority, opened, capacity)
	h := start.Hello
	var grant receiving.Grant
	var s *framing.Session
	var untrackAccepted func()
	var additions []receiving.Grant
	var releaseIssuer func()
	var releaseDescriptor func()
	var ordinaryIssuer, issuerComplete bool
	defer func() {
		defer func() {
			if capacity.issuerTerminal != nil {
				err := capacity.issuerTerminal()
				r.record(err)
				result = errors.Join(result, err)
			}
		}()
		if issuerComplete && outer != nil {
			// Serve joined the TLS directions and its cancellation callback.
			// Join lower payload output before returning work. The separately
			// held Hosting termination share still covers the final CLOSE.
			returned := sync.OnceValue(func() error {
				releaseErr := errors.Join(capacity.finish(), grant.Release())
				r.record(releaseErr)
				releaseIssuer()
				return releaseErr
			})
			closeErr := outer.CloseAfterJoin(returned)
			result = errors.Join(result, returned(), closeErr)
			return
		}
		// Interrupt nested physical work, join every borrower, then return the
		// finite reservation. A retained token spend is never refunded here.
		if s != nil {
			result = errors.Join(result, r.finishSession(s))
			if untrackAccepted != nil {
				untrackAccepted()
			}
		} else if outer != nil && ordinaryIssuer {
			result = errors.Join(result, outer.CloseRefused())
		} else {
			result = errors.Join(result, conn.Close())
		}
		var additionalErr error
		for i := len(additions) - 1; i >= 0; i-- {
			additionalErr = errors.Join(additionalErr, additions[i].Release())
		}
		releaseErr := errors.Join(additionalErr, capacity.finish(), grant.Release())
		r.record(releaseErr)
		result = errors.Join(result, releaseErr)
		if releaseIssuer != nil {
			releaseIssuer()
		}
		if releaseDescriptor != nil {
			releaseDescriptor()
		}
	}()
	if err != nil {
		return err
	}
	if h.InitialEnd().Before(end) {
		var cancel context.CancelFunc
		wait, cancel = context.WithDeadline(wait, h.InitialEnd())
		defer cancel()
		if err := conn.SetDeadline(h.InitialEnd()); err != nil {
			return err
		}
	}
	first, err := readAdmissionFrame(wait, conn, r.config.Authority, start, bootstrapClaim != nil)
	if err != nil {
		return err
	}
	if h.Purpose.AdmissionService() {
		ordinaryIssuer = bootstrapClaim == nil
		releaseIssuer, err = r.holdIssuer(wait, bootstrapClaim != nil)
		if err == nil {
			err = observeAdmissionHello(wait, r.config.Authority, h)
		}
		if err != nil {
			clear(first.Body)
			return err
		}
	}
	if h.Purpose == ardp.PurposeReachability {
		releaseDescriptor, err = r.queues.HoldChild(6 * (ardp.HeaderSize + ardp.DescriptorResultBodySize))
		if err != nil {
			clear(first.Body)
			return err
		}
	}
	if !h.FirstUntil.IsZero() && (first.Kind == ardp.KindBootstrap || r.config.Refill == nil) {
		clear(first.Body)
		return errors.New("short Forward payment requires a renewable role")
	}
	if first.Kind == ardp.KindBootstrap {
		defer clear(first.Body)
		if first.Body[0] != 2 {
			return errors.New("public evidence bootstrap unavailable")
		}
		return r.serveBootstrap(ctx, wait, conn, outer, h, bootstrapClaim)
	}
	if bootstrapClaim != nil {
		clear(first.Body)
		return errors.New("restricted child refuses private Admission")
	}
	grant, err = receiveAdmission(wait, r.config.Authority, r.config.Admit, start, first)
	if err != nil {
		r.recordReservationReturn(err)
		return err
	}
	finishWait()
	if h.Purpose.AdmissionService() && capacity.issuerTerminal == nil {
		return errors.New("route Issuer termination reservation absent")
	}
	if err := conn.SetDeadline(h.Deadline); err != nil {
		return err
	}
	if outer != nil {
		if err := outer.Admit(h.InitialEnd()); err != nil {
			return err
		}
	}
	if err := framing.Accept(conn); err != nil {
		return err
	}
	var successorEnd atomic.Pointer[time.Time]
	var delegated bool
	if h.Purpose == ardp.PurposeForwarding || h.Purpose == ardp.PurposeDataJoin {
		view, _, err := r.config.Authority.ObserveHello(h, false)
		if err != nil {
			return err
		}
		delegated = view.AuthorizationNodeID() != [32]byte{}
	}
	// Keep the immutable HELLO for binding and OPEN. Only paid effects
	// follow the confirmed interval, including after the first cutover.
	authorityHello := h
	authorityHello.FirstUntil = time.Time{}
	check := func() error {
		active := authorityHello
		active.Deadline = h.InitialEnd()
		if end := successorEnd.Load(); end != nil {
			active.Deadline = *end
		}
		_, err := r.config.Authority.Hello(active, false)
		return err
	}
	if err := check(); err != nil {
		return err
	}
	if h.Purpose == ardp.PurposeAuthorization {
		err := role.ServePermission(ctx, conn, h, r.config.DecidePermission, check)
		issuerComplete = err == nil
		return err
	}
	if h.Purpose == ardp.PurposeIssuer {
		err := issuertransport.Serve(ctx, conn, h, grant.Allowance().Bytes()-role.AdmissionWireBytes, check, func(ctx context.Context, request []byte) ([]byte, error) { return r.config.Issue(ctx, request, false) })
		issuerComplete = err == nil
		return err
	}
	if h.Purpose == ardp.PurposeReachability {
		return r.serveDescriptor(ctx, conn, h, grant.Allowance().Bytes()-role.AdmissionWireBytes, check)
	}
	if h.Purpose == ardp.PurposeIntroduction {
		if outer == nil {
			return errors.New("route Introduction original lane unavailable")
		}
		return r.registrations.ServeRegistration(ctx, conn, capacity.registration, introduction.RegistrationChannel{
			Hello: h, Authority: r.config.Authority, Bytes: grant.Allowance().Bytes(),
			Deadline: grant.Allowance().Deadline(), Record: r.record, InterruptIO: outer.InterruptIO,
		})
	}
	if h.Purpose == ardp.PurposeSubmission {
		return r.registrations.ServeSubmission(ctx, conn, introduction.RegistrationChannel{
			Hello: h, Authority: r.config.Authority, Bytes: grant.Allowance().Bytes(),
			Deadline: grant.Allowance().Deadline(), Record: r.record,
		})
	}
	// The original binding contains the verified HELLO and exporter of this
	// exact role channel. New rights remain held until physical retirement.
	var refill pairing.Refill
	var renew pairing.Renew
	var last ardp.ForwardReceipt
	if r.config.Refill != nil && (h.Purpose == ardp.PurposeForwarding || h.Purpose == ardp.PurposeDataJoin) {
		currentGrant := grant
		redeem := func(ctx context.Context, remaining uint64, token []byte, effects receiving.ForwardRenewal) (uint64, error) {
			if err := errors.Join(ctx.Err(), check()); err != nil {
				return 0, err
			}
			next, err := r.config.Refill(ctx, start, currentGrant, remaining, token, effects)
			if next.Allowance().Bytes() != 0 {
				additions = append(additions, next)
			}
			if currentErr := errors.Join(ctx.Err(), check()); currentErr != nil {
				return 0, currentErr
			}
			if err != nil {
				return 0, err
			}
			if !next.Allowance().Deadline().Equal(effects.Until) {
				return 0, errors.New("route refill horizon differs")
			}
			currentGrant = next
			return next.Allowance().Bytes(), nil
		}
		refill = func(ctx context.Context, remaining uint64, raw []byte) (uint64, error) {
			return redeem(ctx, remaining, raw, receiving.ForwardRenewal{Until: currentGrant.Allowance().Deadline(), RefillBytes: true})
		}
		renew = func(ctx context.Context, remaining uint64, frame ardp.Frame) (ardp.ForwardReceipt, bool, error) {
			if err := errors.Join(ctx.Err(), check()); err != nil {
				return ardp.ForwardReceipt{}, false, err
			}
			request, replay, err := last.CheckNext(frame, start.Binding)
			if err != nil || replay {
				return last, replay, err
			}
			prior := currentGrant.Allowance().Deadline()
			if !request.Until.Equal(prior) {
				// The direct parent has no enclosing OPEN. A nested role must
				// also fit its independently confirmed enclosing Carrier lane.
				candidate := authorityHello
				candidate.Deadline = request.Until
				_, authorityErr := r.config.Authority.Hello(candidate, false)
				nestedCovered := outer == nil && opened == nil || outer != nil && opened != nil && !request.Until.After(opened.Deadline) && outer.CheckRoleSuccessor(prior, request.Until) == nil
				maximum, limited := ctx.Deadline()
				if request.Until.After(h.Deadline) || !delegated || !nestedCovered || authorityErr != nil || limited && request.Until.After(maximum) {
					last, err = ardp.RefuseForward(frame, prior)
					return last, false, err
				}
			} else if !request.RefillBytes {
				last, err = ardp.RefuseForward(frame, prior)
				return last, false, err
			}
			bytes, err := redeem(ctx, remaining, request.Token, receiving.ForwardRenewal{Until: request.Until, RefillBytes: request.RefillBytes})
			if err != nil {
				if errors.Is(err, ErrSuccessorCapacity) && ctx.Err() == nil && check() == nil && time.Now().Before(prior) {
					last, err = ardp.RefuseForward(frame, prior)
					return last, false, err
				}
				return ardp.ForwardReceipt{}, false, err
			}
			if !request.Until.Equal(prior) {
				if outer != nil {
					if err := outer.InstallRoleSuccessor(prior, request.Until); err != nil {
						return ardp.ForwardReceipt{}, false, err
					}
				}
				if h.Purpose == ardp.PurposeForwarding {
					if err := s.InstallForwardTime(prior, request.Until); err != nil {
						return ardp.ForwardReceipt{}, false, err
					}
				}
				until := request.Until
				successorEnd.Store(&until)
			}
			last, err = ardp.CommitForward(frame, request.Until, bytes)
			return last, false, err
		}
	}
	if h.Purpose == ardp.PurposeDataJoin {
		if outer == nil {
			return errors.New("route JOIN original lane unavailable")
		}
		return r.joins.Serve(ctx, conn, h, grant.Allowance().Bytes(), check, capacity.join, outer.InterruptIO, refill, renew)
	}
	handlers := framing.Handlers{RenewableForward: delegated && refill != nil, FirstUntil: h.FirstUntil, Open: func(ctx context.Context, l *framing.Lane, body []byte) error {
		return r.forward(ctx, l, authorityHello, body, ardp.OrdinaryChild)
	}}
	if refill != nil {
		handlers.ParentControl = func(ctx context.Context, f ardp.Frame, witness, remaining uint64) error {
			if f.Kind == ardp.KindForwardRenew {
				receipt, replay, err := renew(ctx, remaining, f)
				if err != nil {
					return err
				}
				if replay {
					reply, err := receipt.Frame()
					if err != nil {
						return err
					}
					return s.WriteParentReceipt(ctx, reply)
				}
				return s.AcceptForwardReceipt(ctx, witness, receipt)
			}
			if last.Sequence != 0 {
				return errors.New("unsequenced refill after a forward receipt")
			}
			added, err := refill(ctx, remaining, f.Body[1:])
			if err != nil {
				return err
			}
			if err := s.AcceptParent(ctx, witness, added); err != nil {
				return err
			}
			return errors.Join(ctx.Err(), check())
		}
	}
	s = framing.Prepare(ctx, conn, h.Deadline, grant.Allowance().Bytes()-role.ForwardingAdmissionWireBytes-h.PaymentBytes(), check, false, r.queues, handlers)
	if outer == nil {
		untrackAccepted = r.trackAcceptedSession(s)
	}
	if err := s.UseForwardingReceive(capacity.forwarding); err != nil {
		return err
	}
	s.Start()
	<-s.Done()
	return nil
}

func decodeOpen(body []byte) (ardp.Open, error) {
	o, err := ardp.DecodeOpen(body)
	if err != nil {
		return ardp.Open{}, err
	}
	if !time.Now().Before(o.Deadline) {
		return ardp.Open{}, errors.New("route OPEN facts invalid")
	}
	return o, nil
}

func (r *Receiver) forward(ctx context.Context, source *framing.Lane, parent ardp.Hello, body []byte, restriction ardp.ChildRestriction) (result error) {
	local, err := r.config.Authority.Hello(parent, false)
	if err != nil {
		return err
	}
	opened, err := decodeOpen(body)
	if err != nil {
		return err
	}
	forwarding := local.Subrole == 1 && opened.Purpose == 7
	registration := local.RoleDomain == 4 && local.Subrole == 2 && opened.Purpose == 4
	join := (local.RoleDomain == 1 || local.RoleDomain == 3) && local.Subrole == 2 && opened.Purpose == 6
	issuance := local.RoleDomain == 1 && local.Subrole == 2 && opened.Purpose == uint8(ardp.PurposeIssuer)
	authorization := local.RoleDomain == 1 && local.Subrole == 2 && opened.Purpose == uint8(ardp.PurposeAuthorization)
	resolution := local.RoleDomain == 1 && local.Subrole == 2 && opened.Purpose == uint8(ardp.PurposeReachability)
	submission := local.RoleDomain == 1 && local.Subrole == 2 && opened.Purpose == uint8(ardp.PurposeSubmission)
	if restriction == ardp.IssuerBootstrapChild && (local.RoleDomain != 1 || (!forwarding && !issuance && !authorization)) {
		return errors.New("restricted forwarding destination unavailable")
	}
	if (!forwarding && !registration && !join && !issuance && !authorization && !resolution && !submission) || opened.Deadline.After(parent.Deadline) {
		return errors.New("route prefix next-hop unavailable")
	}
	if err := source.Bound(opened.Deadline); err != nil {
		return err
	}
	// Bound can update the active writer's physical deadline. Reobserve the
	// parent HELLO and select the next hop together after that boundary.
	v, local, err := r.config.Authority.ObserveHello(parent, false)
	if err != nil {
		return err
	}
	next, err := v.Member(opened.RecipientNodeID, time.Now())
	expectedSubrole := uint8(2)
	expectedDomain := local.RoleDomain
	if registration {
		expectedSubrole = 3
	}
	if submission {
		expectedSubrole, expectedDomain = 3, 4
	}
	if join {
		expectedSubrole, expectedDomain = 4, 2
	}
	if issuance {
		expectedSubrole, expectedDomain = 6, 2
		if next.NodeID != v.IssuerNodeID() {
			return errors.New("route exact current issuer unavailable")
		}
	}
	if authorization {
		expectedSubrole, expectedDomain = 7, 2
		if next.NodeID != v.AuthorizationNodeID() {
			return errors.New("route exact current authorization duty unavailable")
		}
	}
	if resolution {
		expectedSubrole, expectedDomain = 5, 2
	}
	if err != nil || next.Subrole != expectedSubrole || next.RoleDomain != expectedDomain || next.DutyGeneration != opened.RecipientDutyGeneration || role.Conflicting(local, next) {
		return errors.Join(errors.New("route next Interior unavailable"), err)
	}
	duty, err := v.RetainDuty(next.NodeID, time.Now())
	if err != nil {
		return err
	}
	a := role.Authority{Current: r.config.Authority.Current, Duty: duty, Profile: v.ProfileBinding()}
	pooled, err := r.pool.borrow(ctx, a, func() error { _, err := a.Member(); return err }, func(ctx context.Context) (*framing.Session, <-chan struct{}, func(), error) {
		return r.openNode(ctx, a)
	})
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, pooled.release()) }()
	downstream := pooled.session
	forwarded, err := ardp.EncodeNodeOpen(ardp.NodeOpen{Recipient: opened, Restriction: restriction})
	if err != nil {
		return err
	}
	target, err := downstream.Open(ctx, ctx, forwarded)
	if err != nil {
		return err
	}
	defer target.FinishDiscardInput()
	if restriction == ardp.OrdinaryChild {
		// Every byte relayed here passes through the verified paying parent.
		if err := target.Admit(opened.Deadline); err != nil {
			return errors.Join(err, target.CloseRefused())
		}
	}
	var beforeReverseEOF func(context.Context) error
	if issuance && restriction == ardp.OrdinaryChild {
		// The Issuer releases its exclusive work slot before its clean CLOSE.
		beforeReverseEOF = target.WaitPeerRetirement
	}
	return relayLanes(ctx, source, target, beforeReverseEOF)
}

func relayLanes(ctx context.Context, source, target *framing.Lane, beforeReverseEOF func(context.Context) error) error {
	results := make(chan error, 2)
	go func() { results <- forwardLane(ctx, target, source, nil) }()
	go func() { results <- forwardLane(ctx, source, target, beforeReverseEOF) }()

	remaining := 2
	var err error
	for remaining > 0 && err == nil {
		select {
		case err = <-results:
			remaining--
		case <-ctx.Done():
			err = context.Cause(ctx)
		}
	}
	if err = errors.Join(err, context.Cause(ctx)); err == nil {
		return target.Close()
	}
	if remaining > 0 {
		// Wake queued work and interrupt active I/O without emitting CLOSE.
		// The OPEN handler owns the source terminal after forward returns.
		target.Seal()
		source.Seal()
		err = errors.Join(err, target.InterruptIO(), source.InterruptIO())
		for range remaining {
			err = errors.Join(err, <-results)
		}
	}
	return errors.Join(err, target.CloseRefused())
}

func forwardLane(ctx context.Context, destination *framing.Lane, source io.Reader, beforeEOF func(context.Context) error) error {
	buffer := forwardCopyBuffers.Get().(*[]byte)
	defer forwardCopyBuffers.Put(buffer)
	if err := destination.RelayFrom(source, *buffer); err != nil {
		return err
	}
	if beforeEOF != nil {
		if err := beforeEOF(ctx); err != nil {
			return err
		}
	}
	return destination.FinishRelayWrite(ctx)
}

func (r *Receiver) openNode(ctx context.Context, a role.Authority) (_ *framing.Session, _ <-chan struct{}, release func(), result error) {
	next, err := a.Member()
	if err != nil {
		return nil, nil, nil, err
	}
	local, err := r.config.Authority.Member()
	if err != nil {
		return nil, nil, nil, err
	}
	end := framing.MinDeadline(framing.MinDeadline(next.NotAfter(), local.NotAfter()), a.Profile.NotAfter)
	control, err := r.queues.HoldControl()
	if err != nil {
		return nil, nil, nil, err
	}
	defer func() {
		if result != nil {
			control()
		}
	}()
	request := transport.ClosedNodeCarrierRequest{CarrierProfile: transport.CarrierProfile(next.CarrierProfile), Endpoint: next.Endpoint, Certificate: r.config.Certificate, ExpectedPeerKey: next.PublicKey, Deadline: framing.MinDeadline(end, time.Now().Add(10*time.Second))}
	if err := transport.ValidateNodeRequest(ctx, request); err != nil {
		return nil, nil, nil, err
	}
	var physical transport.Carrier
	switch request.CarrierProfile {
	case transport.ClosedCarrierTCP:
		physical, err = roletls.OpenNode(ctx, request)
	case transport.ClosedCarrierQUIC:
		physical, err = rolequic.OpenNode(ctx, request)
	default:
		err = errors.New("closed Node Carrier profile is unsupported")
	}
	if err != nil {
		return nil, nil, nil, err
	}
	witness, ok := physical.(interface{ CloseStarted() <-chan struct{} })
	if !ok || witness.CloseStarted() == nil {
		return nil, nil, nil, errors.Join(errors.New("route Node Carrier missing close witness"), physical.Close())
	}
	closeStarted := witness.CloseStarted()
	conn, ok := physical.(net.Conn)
	if !ok {
		return nil, nil, nil, errors.Join(errors.New("route Node Carrier missing connection contract"), physical.Close())
	}
	conn = transport.Retain(conn)
	interrupted := make(chan struct{})
	sealed := false
	stop := context.AfterFunc(ctx, func() { defer close(interrupted); _ = conn.SetDeadline(time.Now()); _ = conn.Close() })
	defer func() {
		if !sealed && !stop() {
			<-interrupted
		}
	}()
	defer func() {
		if result != nil {
			result = errors.Join(result, conn.Close())
		}
	}()
	h, err := a.FreshHello(end, ardp.PurposeForwarding, true)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := conn.SetDeadline(framing.MinDeadline(h.Deadline, time.Now().Add(10*time.Second))); err != nil {
		return nil, nil, nil, err
	}
	if err := framing.SendHello(conn, h); err != nil {
		return nil, nil, nil, err
	}
	if err := framing.Accepted(conn); err != nil {
		return nil, nil, nil, err
	}
	if _, err := a.Member(); err != nil {
		return nil, nil, nil, err
	}
	if err := conn.SetDeadline(h.Deadline); err != nil {
		return nil, nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	// Seal setup cancellation before publishing into the shared pool.
	if !stop() {
		<-interrupted
		return nil, nil, nil, ctx.Err()
	}
	sealed = true
	check := func() error {
		return r.config.Authority.CheckPeerDuty(a.Duty, a.Profile)
	}
	if err := check(); err != nil {
		return nil, nil, nil, err
	}
	s := framing.PrepareNodeCarrier(r.ctx, conn, h.Deadline, check, false, r.queues, framing.Handlers{})
	s.Start()
	return s, closeStarted, control, nil
}

func (r *Receiver) closeListener() error {
	r.listenerOnce.Do(func() { r.listenerErr = r.listener.Close() })
	return r.listenerErr
}
