package quic

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/qlog"
	"github.com/quic-go/quic-go/qlogwriter"
)

// RFC 9000 section 8: until an address is validated, an endpoint sends at most
// three times the data it received from that address. Section 8.2.1 expands a
// probe to 1200 bytes unless that limit forbids it.
//
// This is the session test of R-172 on the production listener and client
// configuration. A user-space NAT moves the real client to a new address; the
// first datagrams the server receives there are packets the client sealed for
// it. The server's budget, packet packer, send queue and UDP writer are its
// own. Withheld replies model a spoofed victim that never answers. The oracle
// counts UDP payload bytes on the wire; the client's own trace supplies the
// only frame-level fact, when it answered path validation. The experiment of
// R-172 runs the same scenarios against the official releases and supplies the
// discriminating control: unpatched, the server answers with 1200 bytes.
const (
	amplificationLimit  = 3
	minExpandedDatagram = 1200
	quietPeriod         = 300 * time.Millisecond
	echoTimeout         = 8 * time.Second
	observation         = 1500 * time.Millisecond
	originalMapping     = 0
	reboundMapping      = 1
	smallPacket         = 32
	largePacket         = 404
)

func credential(t *testing.T) (tls.Certificate, [32]byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(priv) })
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, [32]byte(pub)
}

func listenUDP(t *testing.T) *net.UDPConn {
	t.Helper()
	socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = socket.Close() })
	return socket
}

// signal is closed once, whether a deadline or a later deadline fires it.
type signal struct {
	once sync.Once
	done chan struct{}
}

func newSignal() *signal { return &signal{done: make(chan struct{})} }
func (s *signal) fire()  { s.once.Do(func() { close(s.done) }) }

// deadline is the one read deadline the relay's reader and writer share.
type deadline struct {
	mu    sync.Mutex
	fired *signal
	timer *time.Timer
}

func newDeadline() *deadline { return &deadline{fired: newSignal()} }

func (d *deadline) channel() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.fired.done
}

func (d *deadline) set(t time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	d.fired.fire()
	d.fired = newSignal()
	if !t.IsZero() {
		fired := d.fired
		d.timer = time.AfterFunc(time.Until(t), fired.fire)
	}
}

// relay is a user-space NAT in front of the real client. The client's
// Transport writes to it. It forwards client datagrams to the server from one
// of two mapped sockets and returns server datagrams from either mapping to
// the client. It changes no payload byte. While holding, it keeps client
// datagrams instead of forwarding them, so the server sees a new peer address
// that never answers. It counts UDP payload bytes: a QUIC header, its
// authentication data and padding, without IP and UDP headers.
type relay struct {
	t       *testing.T
	server  *net.UDPAddr
	socket  [2]*net.UDPConn
	readers sync.WaitGroup

	mu                  sync.Mutex
	active              int
	holding             bool
	held                [][]byte
	toServer            [2]int
	toServerSizes       [2][]int
	fromServer          [2][]int
	receivedBeforeReply [2]int
	// firstExpanded is when the server's first datagram of at least 1200
	// bytes reached the rebound mapping.
	firstExpanded time.Time
	last          time.Time
	deadline      *deadline
	incoming      chan []byte
	closed        chan struct{}
	closeOnce     sync.Once
}

func newRelay(t *testing.T, server *net.UDPAddr) *relay {
	t.Helper()
	r := &relay{t: t, server: server, deadline: newDeadline(), incoming: make(chan []byte, 256), closed: make(chan struct{})}
	for i := range r.socket {
		socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		r.socket[i] = socket
		r.readers.Add(1)
		go r.receive(i)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func (r *relay) address(mapping int) *net.UDPAddr {
	return r.socket[mapping].LocalAddr().(*net.UDPAddr)
}

// mappingName names the mapping an address belongs to.
func (r *relay) mappingName(addr net.Addr) string {
	for mapping, socket := range r.socket {
		if socket.LocalAddr().String() == addr.String() {
			return []string{"original", "rebound"}[mapping]
		}
	}
	return "unknown"
}

func (r *relay) receive(mapping int) {
	defer r.readers.Done()
	var buffer [65535]byte
	for {
		n, _, err := r.socket[mapping].ReadFromUDPAddrPort(buffer[:])
		if err != nil {
			return
		}
		data := slices.Clone(buffer[:n])
		r.mu.Lock()
		if len(r.fromServer[mapping]) == 0 {
			r.receivedBeforeReply[mapping] = r.toServer[mapping]
		}
		r.fromServer[mapping] = append(r.fromServer[mapping], int(n))
		if mapping == reboundMapping && n >= minExpandedDatagram && r.firstExpanded.IsZero() {
			r.firstExpanded = time.Now()
		}
		r.last = time.Now()
		r.mu.Unlock()
		select {
		case r.incoming <- data:
		case <-r.closed:
			return
		}
	}
}

func (r *relay) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case data := <-r.incoming:
		return copy(p, data), r.server, nil
	case <-r.deadline.channel():
		return 0, nil, os.ErrDeadlineExceeded
	case <-r.closed:
		return 0, nil, net.ErrClosed
	}
}

func (r *relay) WriteTo(p []byte, _ net.Addr) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.holding {
		r.held = append(r.held, slices.Clone(p))
		return len(p), nil
	}
	return r.send(p)
}

// send forwards one client datagram from the active mapping and accounts it.
// The caller holds r.mu.
func (r *relay) send(p []byte) (int, error) {
	n, err := r.socket[r.active].WriteToUDP(p, r.server)
	r.toServer[r.active] += n
	r.toServerSizes[r.active] = append(r.toServerSizes[r.active], n)
	r.last = time.Now()
	return n, err
}

// waitQuiet returns once no datagram crossed the relay for one quiet period.
func (r *relay) waitQuiet(t *testing.T) {
	t.Helper()
	limit := time.Now().Add(5 * time.Second)
	for time.Now().Before(limit) {
		r.mu.Lock()
		quiet := time.Since(r.last)
		r.mu.Unlock()
		if quiet >= quietPeriod {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("session did not become quiet")
}

func (r *relay) Close() error {
	r.closeOnce.Do(func() { close(r.closed) })
	for _, socket := range r.socket {
		_ = socket.Close()
	}
	return nil
}

func (r *relay) LocalAddr() net.Addr {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.address(r.active)
}
func (r *relay) SetReadDeadline(t time.Time) error { r.deadline.set(t); return nil }
func (r *relay) SetWriteDeadline(time.Time) error  { return nil }
func (r *relay) SetDeadline(t time.Time) error     { r.deadline.set(t); return nil }

// rebind moves the client to the second mapping.
func (r *relay) rebind() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active != originalMapping {
		r.t.Fatal("relay was already rebound")
	}
	r.active = reboundMapping
}

// rebindAndHold moves the client to the second mapping and stops forwarding.
func (r *relay) rebindAndHold() {
	r.rebind()
	r.mu.Lock()
	r.holding = true
	r.mu.Unlock()
}

// awaitHeld waits until the client wrote at least count datagrams while held.
func (r *relay) awaitHeld(t *testing.T, count int) {
	t.Helper()
	limit := time.Now().Add(3 * time.Second)
	for time.Now().Before(limit) {
		r.mu.Lock()
		held := len(r.held)
		r.mu.Unlock()
		if held >= count {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("client did not write %d datagrams while held: %v", count, r.heldSizes())
}

// heldSizes lists the sizes of the datagrams the client wrote while held.
func (r *relay) heldSizes() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	var sizes []int
	for _, data := range r.held {
		if data != nil {
			sizes = append(sizes, len(data))
		}
	}
	return sizes
}

// heldOfPred returns the held datagrams whose size satisfies the predicate.
func (r *relay) heldOfPred(predicate func(int) bool) []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	var indices []int
	for i, data := range r.held {
		if data != nil && predicate(len(data)) {
			indices = append(indices, i)
		}
	}
	return indices
}

// heldSize is the size of one held datagram.
func (r *relay) heldSize(index int) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if index >= len(r.held) || r.held[index] == nil {
		r.t.Fatalf("held datagram %d is unavailable", index)
	}
	return len(r.held[index])
}

// release delivers one held client datagram from the rebound mapping and
// forgets it. The server then receives an unchanged datagram the client
// sealed for it, from a peer address it has not seen before.
func (r *relay) release(t *testing.T, index int) int {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if index >= len(r.held) || r.held[index] == nil {
		t.Fatalf("held datagram %d is unavailable", index)
	}
	n, err := r.send(r.held[index])
	if err != nil {
		t.Fatal(err)
	}
	r.held[index] = nil
	return n
}

// forward returns to ordinary forwarding and forgets the held datagrams.
func (r *relay) forward() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.holding = false
	clear(r.held)
	r.held = r.held[:0]
}

// resume forwards the remaining held datagrams in their original order and
// returns to ordinary forwarding.
func (r *relay) resume(t *testing.T) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, data := range r.held {
		if data == nil {
			continue
		}
		if _, err := r.send(data); err != nil {
			t.Fatal(err)
		}
		r.held[i] = nil
	}
	r.holding = false
}

// report is the server's reply to the rebound address at one moment, next to
// everything it sent to the original address.
type report struct {
	sent, received int
	datagrams      []int
	original       int
}

// firstReply is the server's first datagram to the rebound mapping and the
// payload the client had sent there when it arrived.
func (r *relay) firstReply() (reply, received int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.fromServer[reboundMapping]) == 0 {
		return 0, 0
	}
	return r.fromServer[reboundMapping][0], r.receivedBeforeReply[reboundMapping]
}

func (r *relay) report() report {
	r.mu.Lock()
	defer r.mu.Unlock()
	var current report
	current.datagrams = slices.Clone(r.fromServer[reboundMapping])
	for _, size := range current.datagrams {
		current.sent += size
	}
	current.received = r.toServer[reboundMapping]
	for _, size := range r.fromServer[originalMapping] {
		current.original += size
	}
	return current
}

// expandedAt is when the server's first expanded datagram reached the rebound
// mapping, or the zero time when none did.
func (r *relay) expandedAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.firstExpanded
}

func (r *relay) join(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	go func() { r.readers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("relay reader did not return")
	}
}

// packetTrace is the client's observation of its own packets. It records the
// packet length the library reports, the frame types it carries and when the
// packet was sent.
type packetTrace struct {
	mu           sync.Mutex
	events       []string
	pathResponse time.Time
}

func (p *packetTrace) AddProducer() qlogwriter.Recorder { return p }
func (p *packetTrace) SupportsSchemas(string) bool      { return false }
func (p *packetTrace) Close() error                     { return nil }

func (p *packetTrace) RecordEvent(e qlogwriter.Event) {
	var direction string
	var size int
	var frames []qlog.Frame
	switch event := e.(type) {
	case qlog.PacketSent:
		direction, size, frames = "sent", event.Raw.Length, event.Frames
	default:
		return
	}
	var names []string
	for _, frame := range frames {
		// The frame type is identified by its dynamic type, without
		// importing the implementation's internal wire package.
		names = append(names, strings.TrimPrefix(fmt.Sprintf("%T", frame.Frame), "*wire."))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, fmt.Sprintf("%s %d bytes [%s]", direction, size, strings.Join(names, " ")))
	if slices.Contains(names, "PathResponseFrame") && p.pathResponse.IsZero() {
		p.pathResponse = time.Now()
	}
}

func (p *packetTrace) reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = nil
}

func (p *packetTrace) lines() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.events)
}

// streamPackets lists the sent packets that carried application bytes, in
// order, as their sizes.
func (p *packetTrace) streamPackets() []int {
	p.mu.Lock()
	defer p.mu.Unlock()
	var sizes []int
	for _, event := range p.events {
		var size int
		if strings.HasPrefix(event, "sent ") && strings.Contains(event, "StreamFrame") {
			fmt.Sscanf(event, "sent %d bytes", &size)
			sizes = append(sizes, size)
		}
	}
	return sizes
}

// pathResponseAt is when the client first sent a PATH_RESPONSE, or the zero
// time when it sent none.
func (p *packetTrace) pathResponseAt() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pathResponse
}

// session is the production shared listener on its own UDP socket and a
// client on the production Node configuration, which writes through the
// relay. The listener echoes every length-prefixed message it receives on
// the one stream a peer may open.
type session struct {
	t           *testing.T
	ctx         context.Context
	cancel      context.CancelFunc
	nat         *relay
	listener    transport.ClosedSharedCarrierListener
	client      *quic.Transport
	in          net.Conn
	out         *quic.Conn
	stream      *quic.Stream
	clientTrace *packetTrace
	echoes      chan struct{}
}

func startSession(t *testing.T, direct bool) *session {
	t.Helper()
	serverCertificate, serverKey := credential(t)
	clientCertificate, clientKey := credential(t)
	s := &session{t: t, clientTrace: &packetTrace{}, echoes: make(chan struct{})}
	s.ctx, s.cancel = context.WithTimeout(t.Context(), 60*time.Second)
	serverSocket := listenUDP(t)
	verify := func(key [32]byte) bool { return key == clientKey }
	listener, err := serveShared(serverSocket, serverCertificate, verify, 16)
	if err != nil {
		t.Fatal(err)
	}
	s.listener = listener
	s.nat = newRelay(t, serverSocket.LocalAddr().(*net.UDPAddr))
	t.Cleanup(func() {
		t.Logf("server datagrams to the rebound mapping: %v\nclient packets:\n%s", s.nat.report().datagrams, strings.Join(s.clientTrace.lines(), "\n"))
	})
	s.client = &quic.Transport{Conn: s.nat}
	clientConfiguration := nodeConfig()
	clientConfiguration.Tracer = func(context.Context, bool, quic.ConnectionID) qlogwriter.Trace { return s.clientTrace }
	clientTLS := transport.NodeClientTLS(clientCertificate, serverKey)
	want := transport.ClosedSharedNode
	if direct {
		clientTLS, want = transport.RoleClientTLS(serverKey), transport.ClosedSharedDirect
	}
	out, err := s.client.Dial(s.ctx, s.nat.server, clientTLS, clientConfiguration)
	if err != nil {
		t.Fatal(err)
	}
	// As the production Node client does, the client opens its one stream right
	// after the handshake and writes its first bytes at once: the listener's
	// acceptance returns when the stream's first bytes arrive.
	s.stream, err = out.OpenStreamSync(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	writeRequest(t, s.stream, []byte("warm-up"))
	accepted, err := listener.Accept(s.ctx, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	s.in, s.out = accepted.Connection, out
	if accepted.Kind != want {
		t.Fatalf("the server classified the peer as %d, want %d", accepted.Kind, want)
	}
	// The echo bounds each read so a stuck session cannot hang the suite, but a
	// quiet stretch during a withheld-replies run is ordinary: the deadline
	// restarts, and only a real connection end ends the echo.
	go func() {
		defer close(s.echoes)
		for {
			if err := s.in.SetReadDeadline(time.Now().Add(echoTimeout)); err != nil {
				s.t.Logf("echo deadline unavailable: %v", err)
				return
			}
			request, err := readMessage(s.in)
			if err != nil {
				if errors.Is(err, os.ErrDeadlineExceeded) {
					continue
				}
				s.t.Logf("echo ended: %v", err)
				return
			}
			if _, err := s.in.Write(append([]byte{byte(len(request) >> 8), byte(len(request))}, request...)); err != nil {
				s.t.Logf("echo write failed: %v", err)
				return
			}
			s.t.Logf("echoed %d bytes", len(request))
		}
	}()
	awaitEcho(t, s.stream, []byte("warm-up"))
	// No acknowledgment of the warm-up echo is pending any more, so the next
	// application packet carries application bytes alone.
	s.nat.waitQuiet(t)
	s.clientTrace.reset()
	return s
}

// close ends the session and joins its sockets and goroutines. Forwarding
// resumes first, so the client's CONNECTION_CLOSE also reaches the server
// after a failed withheld-replies check.
func (s *session) close() {
	s.t.Helper()
	s.nat.forward()
	s.out.CloseWithError(0, "")
	select {
	case <-s.echoes:
	case <-time.After(5 * time.Second):
		s.t.Error("server did not observe the closed connection")
	}
	s.listener.Close()
	s.client.Close()
	s.cancel()
	s.nat.Close()
	s.nat.join(s.t)
}

// peersWithRebound says if the server now sends to the rebound mapping.
func (s *session) peersWithRebound() bool {
	return s.nat.mappingName(s.in.RemoteAddr()) == "rebound"
}

// readMessage reads one two-byte length-prefixed message.
func readMessage(conn io.Reader) ([]byte, error) {
	var frame [2]byte
	if _, err := io.ReadFull(conn, frame[:]); err != nil {
		return nil, err
	}
	message := make([]byte, int(frame[0])<<8|int(frame[1]))
	if _, err := io.ReadFull(conn, message); err != nil {
		return nil, err
	}
	return message, nil
}

// exchange writes one message on the session's stream and reads the echoes of
// every message the server has not answered yet. The last one must be this
// message: nothing was lost or reordered on the rebound path.
func exchange(ctx context.Context, t *testing.T, stream *quic.Stream, message []byte) {
	t.Helper()
	writeRequest(t, stream, message)
	awaitEcho(t, stream, message)
}

// writeRequest writes one length-prefixed message on the session's stream.
func writeRequest(t *testing.T, stream *quic.Stream, message []byte) {
	t.Helper()
	if _, err := stream.Write(append([]byte{byte(len(message) >> 8), byte(len(message))}, message...)); err != nil {
		t.Fatal(err)
	}
}

// awaitEcho reads the echoes of every message the server has not answered
// yet. The last one must be this message: nothing was lost or reordered. The
// read is bounded, so a lost echo fails with the session's state instead of
// hanging the suite.
func awaitEcho(t *testing.T, stream *quic.Stream, message []byte) {
	t.Helper()
	if err := stream.SetReadDeadline(time.Now().Add(echoTimeout)); err != nil {
		t.Fatal(err)
	}
	defer stream.SetReadDeadline(time.Time{})
	for range 16 {
		reply, err := readMessage(stream)
		if err != nil {
			t.Fatalf("echo of %x: %v", message, err)
		}
		if bytes.Equal(reply, message) {
			return
		}
	}
	t.Fatalf("the echo of %x did not arrive", message)
}

// writeMessage writes one small message, so the client sends one short
// 1-RTT packet. It returns the size that packet had on the wire.
func writeMessage(ctx context.Context, t *testing.T, s *session, length int) int {
	t.Helper()
	before := len(s.clientTrace.streamPackets())
	if _, err := s.stream.Write(append([]byte{byte(length >> 8), byte(length)}, bytes.Repeat([]byte{1}, length)...)); err != nil {
		t.Fatal(err)
	}
	limit := time.Now().Add(3 * time.Second)
	for time.Now().Before(limit) {
		if sizes := s.clientTrace.streamPackets(); len(sizes) > before {
			return sizes[len(sizes)-1]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the client sent no packet for its message")
	return 0
}

// packetOverhead is what one short packet carries besides the message bytes.
// It measures one real packet instead of assuming the wire encoding.
func packetOverhead(ctx context.Context, t *testing.T, s *session) int {
	t.Helper()
	const probe = 5
	overhead := writeMessage(ctx, t, s, probe) - 2 - probe
	t.Logf("one short client packet carries %d bytes besides the message", overhead)
	return overhead
}

// messageForPacket is the message size whose packet has exactly packetSize
// bytes, and the replies the probe messages still owe.
func messageForPacket(t *testing.T, overhead, packetSize int) int {
	t.Helper()
	length := packetSize - overhead - 2
	if length < 0 {
		t.Fatalf("a short packet carries %d bytes besides the message, leaving none for a %d-byte packet", overhead, packetSize)
	}
	return length
}

// checkFirstReply compares the server's first datagram to the rebound mapping
// with the payload the client had sent there when it arrived. The address is
// unvalidated until the client answers a challenge, so the limit applies.
func (s *session) checkFirstReply() {
	s.t.Helper()
	reply, received := s.nat.firstReply()
	s.t.Logf("first server datagram to the rebound address: %d bytes after the client sent %d there", reply, received)
	if received == 0 || reply == 0 {
		s.t.Fatal("return-path exchange is empty")
	}
	if limit := received * amplificationLimit; reply > limit {
		s.t.Fatalf("return-path budget exceeded: first datagram of %d bytes to the unvalidated rebound address after receiving %d (limit %d)", reply, received, limit)
	}
}

// checkBudget compares everything the server sent to the rebound mapping
// with everything the client sent there.
func (s *session) checkBudget(stage string) report {
	s.t.Helper()
	current := s.nat.report()
	s.t.Logf("%s: server sent %d bytes in datagrams %v to the rebound address after receiving %d there; %d bytes so far to the original address", stage, current.sent, current.datagrams, current.received, current.original)
	if current.received == 0 || current.sent == 0 {
		s.t.Fatalf("return-path exchange is empty at %s", stage)
	}
	if current.sent > amplificationLimit*current.received {
		s.t.Fatalf("return-path budget exceeded at %s: server sent %d bytes to the unvalidated rebound address after receiving %d (limit %d); datagrams %v", stage, current.sent, current.received, amplificationLimit*current.received, current.datagrams)
	}
	return current
}

// checkExpansion requires that the server sent an expanded probe of 1200 bytes
// only after the client had answered path validation. When what the client
// sent already permits 1200 bytes, section 8.2.1 requires the expanded probe
// before any answer; the budget check above owns that case.
func (s *session) checkExpansion(expandedPermitted bool) {
	s.t.Helper()
	expanded, answered := s.nat.expandedAt(), s.clientTrace.pathResponseAt()
	s.t.Logf("first expanded server datagram to the rebound mapping: %s; client's first PATH_RESPONSE: %s", expanded.Format(time.RFC3339Nano), answered.Format(time.RFC3339Nano))
	if expandedPermitted || expanded.IsZero() {
		return
	}
	if answered.IsZero() || expanded.Before(answered) {
		s.t.Fatalf("server sent an expanded probe before it received a PATH_RESPONSE: %s, PATH_RESPONSE %s", expanded.Format(time.RFC3339Nano), answered.Format(time.RFC3339Nano))
	}
}

// awaitServerDatagram waits until the server sent at least count datagrams to
// the rebound mapping.
func (s *session) awaitServerDatagram(count int) {
	s.t.Helper()
	limit := time.Now().Add(3 * time.Second)
	for time.Now().Before(limit) {
		if len(s.nat.report().datagrams) >= count {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.t.Fatalf("server sent %v, want at least %d datagrams to the rebound mapping", s.nat.report().datagrams, count)
}

// awaitSwitch waits until the server peers with the rebound mapping.
func (s *session) awaitSwitch() {
	s.t.Helper()
	limit := time.Now().Add(10 * time.Second)
	for time.Now().Before(limit) {
		if s.peersWithRebound() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.t.Fatalf("server did not move to the rebound address: %s", s.in.RemoteAddr())
}

// TestReturnPathBudget drives the production listener and client through a
// NAT that rebinds the client, on both principal kinds.
func TestReturnPathBudget(t *testing.T) {
	t.Run("withheld-replies/repeated-32-byte-packets", func(t *testing.T) { withheldReplies(t, 4, smallPacket) })
	t.Run("withheld-replies/larger-packet-allows-1200", func(t *testing.T) { withheldReplies(t, 1, largePacket) })
	t.Run("ordinary-rebinding", func(t *testing.T) { ordinaryRebinding(t, false) })
	t.Run("direct-role-rebinding", func(t *testing.T) { ordinaryRebinding(t, true) })
	t.Run("idle-keepalive-rebinding", func(t *testing.T) { idleKeepaliveRebinding(t) })
}

// withheldReplies delivers genuine client packets one at a time from the
// rebound mapping and withholds everything the client writes afterwards.
func withheldReplies(t *testing.T, datagrams, packetSize int) {
	s := startSession(t, false)
	defer s.close()
	overhead := packetOverhead(s.ctx, t, s)
	s.nat.rebindAndHold()
	// Real packets vary by a few bytes because acknowledgments coalesce into
	// them. The oracle does not depend on the exact wire size: it is checked
	// against the actual delivered bytes, so any packet in the requested band
	// works, and the expanded-probe requirement follows from its size.
	accepts := func(size int) bool { return size >= packetSize-8 && size <= packetSize+16 }
	var chosen []int
	for len(chosen) < datagrams {
		if len(s.nat.heldSizes()) > 32 {
			t.Fatalf("client wrote datagrams %v, want %d packets of about %d bytes", s.nat.heldSizes(), datagrams, packetSize)
		}
		writeMessage(s.ctx, t, s, messageForPacket(t, overhead, packetSize))
		s.nat.awaitHeld(t, len(s.nat.heldSizes())+1)
		chosen = s.nat.heldOfPred(accepts)
	}
	delivered := s.nat.heldSize(chosen[0])
	t.Logf("client wrote %d datagrams while held: sizes %v; %d packets of about %d bytes are delivered (first %d)", len(s.nat.heldSizes()), s.nat.heldSizes(), len(chosen), packetSize, delivered)
	expanded := delivered*amplificationLimit >= minExpandedDatagram
	for i, index := range chosen {
		// The first window spans several loss-detection periods; later ones
		// cover the challenge retry that a further packet can trigger.
		window := observation
		if i > 0 {
			window = observation / 2
		}
		s.nat.release(t, index)
		time.Sleep(window)
		current := s.checkBudget(fmt.Sprintf("after datagram %d", i+1))
		if expanded && !slices.Contains(current.datagrams, minExpandedDatagram) {
			// The limit permits 1200 bytes, so section 8.2.1 requires them.
			t.Fatalf("limit %d permits an expanded probe, server sent %v", delivered*amplificationLimit, current.datagrams)
		}
		if !expanded {
			// Nothing the client sent from the rebound mapping was answered, so
			// the address stays unvalidated and no datagram may reach 1200 bytes.
			for _, size := range current.datagrams {
				if size >= minExpandedDatagram {
					t.Fatalf("server sent %d bytes to the unvalidated rebound address after receiving %d (limit %d)", size, current.received, amplificationLimit*current.received)
				}
			}
		}
	}
	s.checkExpansion(expanded)

	// Forwarding returns to normal. The application exchange must continue.
	s.nat.resume(t)
	exchange(s.ctx, t, s.stream, []byte("after-rebinding"))
	t.Logf("server datagrams to the rebound address after forwarding resumed: %v; server now peers with the %s mapping", s.nat.report().datagrams, s.nat.mappingName(s.in.RemoteAddr()))
}

// ordinaryRebinding is a NAT that moves the client and keeps forwarding. The
// first packet from the new address is a genuine small client packet, the
// client then answers path validation, and the server moves.
func ordinaryRebinding(t *testing.T, direct bool) {
	s := startSession(t, direct)
	defer s.close()
	// The write follows the probe at once, in the same quiet state, and before
	// the probe's echo can return: its packet carries application bytes alone.
	overhead := packetOverhead(s.ctx, t, s)
	s.nat.rebind()
	first := writeMessage(s.ctx, t, s, messageForPacket(t, overhead, smallPacket))
	t.Logf("first client packet from the rebound mapping: %d bytes", first)
	s.awaitServerDatagram(1)
	s.checkFirstReply()
	s.awaitSwitch()
	exchange(s.ctx, t, s.stream, []byte("after-rebinding"))
	s.checkExpansion(false)
	t.Logf("server datagrams to the rebound address through validated rebinding: %v", s.nat.report().datagrams)
}

// idleKeepaliveRebinding moves an idle client that keeps its connection alive
// with one PING per second, as the production Node configuration does. Its
// first packet from the new address is that PING, not an application message.
func idleKeepaliveRebinding(t *testing.T) {
	s := startSession(t, false)
	defer s.close()
	packetOverhead(s.ctx, t, s)
	// The session is quiet before the move, so the first packet from the new
	// address is the client's next keep-alive PING. The NAT keeps forwarding, so
	// the client answers validation. Only the first reply is compared on the
	// wire: after a PATH_RESPONSE no limit applies.
	s.nat.waitQuiet(t)
	s.nat.rebind()
	s.awaitServerDatagram(1)
	s.checkFirstReply()
	s.awaitSwitch()
	s.checkExpansion(false)
	exchange(s.ctx, t, s.stream, []byte("after-rebinding"))
	t.Logf("server datagrams to the rebound address through validated rebinding: %v", s.nat.report().datagrams)
}

var _ net.PacketConn = (*relay)(nil)
