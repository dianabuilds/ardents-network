package connection

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func limitedWait(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", description)
		}
		time.Sleep(time.Millisecond)
	}
}

func limitedOffsets(s *limitedStream) transfer.ReplayOffsets {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow.Offsets()
}

func limitedGeneration(s *limitedStream) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow.Generation()
}

func limitedTerminalComplete(s *limitedStream) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow != nil && s.flow.TerminalComplete()
}

func limitedDeliveryComplete(s *limitedStream) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow != nil && s.flow.DeliveryComplete()
}

func limitedReceiveFull(s *limitedStream) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flow.ReceiveFull()
}

func limitedDetached(s *limitedStream) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detached
}

func limitedTestCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "limited-connection-test"},
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private}
}

func limitedTLSPair(t *testing.T, nested bool) (net.Conn, net.Conn, func()) {
	t.Helper()
	certificate := limitedTestCertificate(t)
	rawClient, rawServer := net.Pipe()
	var once sync.Once
	closeRaw := func() {
		once.Do(func() {
			_ = rawClient.Close()
			_ = rawServer.Close()
		})
	}
	t.Cleanup(closeRaw)
	if err := rawClient.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := rawServer.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	wrap := func(client, server net.Conn) (net.Conn, net.Conn) {
		clientTLS := tls.Client(client, &tls.Config{
			MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
			InsecureSkipVerify: true, ServerName: "limited-connection-test",
			SessionTicketsDisabled: true,
		})
		serverTLS := tls.Server(server, &tls.Config{
			MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
			Certificates: []tls.Certificate{certificate}, SessionTicketsDisabled: true,
		})
		results := make(chan error, 2)
		go func() { results <- clientTLS.HandshakeContext(context.Background()) }()
		go func() { results <- serverTLS.HandshakeContext(context.Background()) }()
		var handshakeErr error
		for range 2 {
			handshakeErr = errors.Join(handshakeErr, <-results)
		}
		if handshakeErr != nil {
			t.Fatalf("TLS handshake failed: %v", handshakeErr)
		}
		return clientTLS, serverTLS
	}
	client, server := wrap(rawClient, rawServer)
	if nested {
		client, server = wrap(client, server)
	}
	if err := rawClient.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := rawServer.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	return client, server, closeRaw
}

func limitedPairTransport(t *testing.T, transport string) (net.Conn, net.Conn, func()) {
	t.Helper()
	switch transport {
	case "pipe":
		client, server := net.Pipe()
		var once sync.Once
		closeRaw := func() {
			once.Do(func() {
				_ = client.Close()
				_ = server.Close()
			})
		}
		t.Cleanup(closeRaw)
		return client, server, closeRaw
	case "tls":
		return limitedTLSPair(t, false)
	case "nested-tls":
		return limitedTLSPair(t, true)
	default:
		t.Fatalf("unknown transport %q", transport)
		return nil, nil, nil
	}
}

type limitedPairSession struct {
	a, b             *limitedStream
	actorsA, actorsB *limitedActors
	cancelA, cancelB context.CancelFunc
	connA, connB     net.Conn
	closeRaw         func()
	once             sync.Once
}

func startLimitedActorSession(t *testing.T, roleA wire.Role, transport string, bound uint64) *limitedPairSession {
	t.Helper()
	return startLimitedActorSessionMode(t, roleA, transport, bound, true)
}

func startLimitedActorSessionMode(t *testing.T, roleA wire.Role, transport string, bound uint64, continuous bool) *limitedPairSession {
	t.Helper()
	roleB := wire.RoleInitiator
	if roleA == wire.RoleInitiator {
		roleB = wire.RolePublisher
	}
	a := openLimited(t, new(LimitedOwner), roleA, bound, continuous)
	b := openLimited(t, new(LimitedOwner), roleB, bound, continuous)
	connA, connB, closeRaw := limitedPairTransport(t, transport)
	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB, cancelB := context.WithCancel(context.Background())
	actorsA, err := startLimitedActors(ctxA, a, 1, connA)
	if err != nil {
		cancelA()
		cancelB()
		closeRaw()
		t.Fatal(err)
	}
	actorsB, err := startLimitedActors(ctxB, b, 1, connB)
	if err != nil {
		cancelA()
		cancelB()
		closeRaw()
		_ = actorsA.Join()
		t.Fatal(err)
	}
	session := &limitedPairSession{a: a, b: b, actorsA: actorsA, actorsB: actorsB,
		cancelA: cancelA, cancelB: cancelB, connA: connA, connB: connB, closeRaw: closeRaw}
	t.Cleanup(func() { session.stop() })
	return session
}

func (session *limitedPairSession) stop() {
	session.once.Do(func() {
		session.cancelA()
		session.cancelB()
		session.closeRaw()
		_ = session.actorsA.Join()
		_ = session.actorsB.Join()
		session.a.Retire()
		session.b.Retire()
	})
}

func limitedWriteAll(t *testing.T, stream *limitedStream, payload []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	chunk := 48 << 10
	if !stream.continuous {
		chunk = wire.MaximumDataBytes
	}
	for offset := 0; offset < len(payload); offset += chunk {
		end := min(len(payload), offset+chunk)
		if err := stream.Write(ctx, payload[offset:end]); err != nil {
			t.Fatalf("limited Write at %d failed: %v", offset, err)
		}
	}
}

func limitedReadAll(t *testing.T, stream *limitedStream, want []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for len(want) > 0 {
		buffer := make([]byte, min(len(want), 48<<10))
		n, err := stream.Read(ctx, buffer)
		if err != nil {
			t.Fatalf("limited Read failed with %d bytes pending: %v", len(want), err)
		}
		if n <= 0 || n > len(buffer) || !bytes.Equal(buffer[:n], want[:n]) {
			t.Fatalf("limited Read returned wrong prefix (%d bytes)", n)
		}
		want = want[n:]
	}
}

func limitedReadEOF(t *testing.T, stream *limitedStream) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	n, err := stream.Read(ctx, make([]byte, 1))
	if n != 0 || err != io.EOF {
		t.Fatalf("limited EOF read = %d, %v", n, err)
	}
}

func limitedPattern(seed byte, size int) []byte {
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = seed + byte(i*7+i/251)
	}
	return payload
}

func TestLimitedV4WireActorsBothRolesAndTransports(t *testing.T) {
	for _, transport := range []string{"pipe", "tls", "nested-tls"} {
		for _, mode := range []struct {
			name       string
			continuous bool
		}{{"stream", true}, {"record", false}} {
			for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
				t.Run(transport+"/"+mode.name+"/"+roleName(role), func(t *testing.T) {
					session := startLimitedActorSessionMode(t, role, transport, 1<<20, mode.continuous)
					payloadA := limitedPattern(0x11, 150000)
					payloadB := limitedPattern(0x71, 49152+17)
					limitedWriteAll(t, session.a, payloadA)
					limitedWriteAll(t, session.b, payloadB)
					limitedReadAll(t, session.a, payloadB)
					limitedReadAll(t, session.b, payloadA)
					limitedOK(t, session.a.CloseInput())
					limitedOK(t, session.b.CloseInput())
					limitedReadEOF(t, session.a)
					limitedReadEOF(t, session.b)
					limitedWait(t, "terminal completion on both limited streams", func() bool {
						return limitedTerminalComplete(session.a) && limitedTerminalComplete(session.b)
					})
					if !limitedDeliveryComplete(session.a) || !limitedDeliveryComplete(session.b) {
						t.Fatal("delivery did not complete through the real wire actors")
					}
					session.stop()
					checkLimitedMemory(t, 0, 0, 0)
				})
			}
		}
	}
}

type limitedCountingReader struct {
	reader io.Reader
	n      int
}

type limitedAmbiguousConn struct {
	net.Conn
	writes int
}

func (c *limitedAmbiguousConn) Write(payload []byte) (int, error) {
	kindIndex := len(testConnectionPrefix) + 4
	if len(payload) > kindIndex && payload[kindIndex] == 4 {
		c.writes++
		return 0, io.ErrUnexpectedEOF
	}
	return c.Conn.Write(payload)
}

func TestLimitedV4TerminalSuppressesGrowth(t *testing.T) {
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		t.Run(roleName(role), func(t *testing.T) {
			s := startLimited(t, new(LimitedOwner), role)
			limitedOK(t, receiveLimited(t, s, 1, limitedBytes(1, 0, []byte{7})))
			limitedOK(t, receiveLimited(t, s, 1, transfer.LimitedRecord{
				Terminal: &wire.Terminal{AttachmentGeneration: 1, Offset: 1},
			}))
			// The final end is fixed at R=1. Reading the retained byte advances D
			// but must not grow the advertised limit beyond the published end.
			readLimited(t, s, []byte{7})
			w := nextLimited(t, s, 1)
			expectPair(t, w, 1, 1, 262144)
			limitedOK(t, s.Finish(w, nil))
		})
	}
}

func TestLimitedV4WireActorAmbiguousWrite(t *testing.T) {
	s := openLimited(t, new(LimitedOwner), wire.RoleInitiator, 1<<20, true)
	limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 0, 262144)))
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	physical := &limitedAmbiguousConn{Conn: server}
	ctx, cancel := context.WithCancel(context.Background())
	actors, err := startLimitedActors(ctx, s, 1, physical)
	limitedOK(t, err)
	if err := client.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	initial, err := wire.Read(client)
	limitedOK(t, err)
	if initial.Acknowledgement == nil || initial.Acknowledgement.Terminal ||
		initial.Acknowledgement.AttachmentGeneration != 1 || initial.Acknowledgement.Offset != 0 ||
		initial.Acknowledgement.Limit != 262144 {
		t.Fatalf("initial wire report differs: %+v", initial.Acknowledgement)
	}
	if err := client.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	limitedOK(t, s.Write(t.Context(), []byte("ambiguous")))
	limitedWait(t, "ambiguous writer actor exit", func() bool {
		select {
		case <-actors.WriterDone():
			return true
		default:
			return false
		}
	})
	cancel()
	_ = client.Close()
	_ = server.Close()
	joinErr := actors.Join()
	if !errors.Is(joinErr, io.ErrUnexpectedEOF) || physical.writes != 1 {
		t.Fatalf("ambiguous actor result = %v, data writes = %d", joinErr, physical.writes)
	}
	wantOffsets := transfer.ReplayOffsets{SendBase: 0, SendEnd: 9}
	if got := limitedOffsets(s); got != wantOffsets {
		t.Fatalf("ambiguous write changed offsets: %+v", got)
	}
	ticket, offsets, err := s.BeginReplacement(0)
	limitedOK(t, err)
	if offsets != wantOffsets {
		t.Fatalf("replacement offsets differ: %+v", offsets)
	}
	if err := s.Reject(ticket, io.ErrUnexpectedEOF); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("joined rejection lost physical cause: %v", err)
	}
	if !s.Retire() {
		t.Fatal("ambiguous stream did not retire after actors joined")
	}
	checkLimitedMemory(t, 0, 0, 0)
}

func (r *limitedCountingReader) Read(body []byte) (int, error) {
	n, err := r.reader.Read(body)
	r.n += n
	return n, err
}

func TestLimitedV4InitialReportWireShapeAndOldEdition(t *testing.T) {
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		t.Run(roleName(role), func(t *testing.T) {
			s := openLimited(t, new(LimitedOwner), role, 1<<30, true)
			client, server := net.Pipe()
			ctx, cancel := context.WithCancel(context.Background())
			actors, err := startLimitedActors(ctx, s, 1, server)
			limitedOK(t, err)
			if err := client.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
				t.Fatal(err)
			}
			counted := &limitedCountingReader{reader: client}
			record, err := wire.Read(counted)
			limitedOK(t, err)
			if record.Acknowledgement == nil || record.Acknowledgement.Terminal {
				t.Fatalf("initial report is not an ordinary ACK: %+v", record.Acknowledgement)
			}
			expectedEnvelope := len(testConnectionPrefix) + 2 + (2 + 1 + 1 + len("ardents-service-connection-profile-v4")) + 24
			if counted.n != expectedEnvelope {
				t.Fatalf("initial report envelope = %d bytes, want %d", counted.n, expectedEnvelope)
			}
			report, err := limitedRecordForWire(wire.StreamRecord{Acknowledgement: record.Acknowledgement})
			limitedOK(t, err)
			if report.Report == nil || report.Report.Generation != 1 || report.Report.Retained != 0 || report.Report.Limit != 262144 {
				t.Fatalf("initial report pair differs: %+v", report.Report)
			}

			oldPrefix := []byte("ardents-service-connection-v3\x00")
			oldBody := []byte{0, 3, 4, 37}
			oldBody = append(oldBody, "ardents-service-connection-profile-v3"...)
			oldBody = append(oldBody, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0x7f)
			old := append(oldPrefix, byte(len(oldBody)>>8), byte(len(oldBody)))
			old = append(old, oldBody...)
			if _, err := client.Write(old); err != nil {
				t.Fatal(err)
			}
			limitedWait(t, "old edition refusal", func() bool {
				s.mu.Lock()
				defer s.mu.Unlock()
				return s.stopErr != nil
			})
			if n, err := s.Read(context.Background(), make([]byte, 1)); n != 0 || !errors.Is(err, transfer.ErrIntegrity) {
				t.Fatalf("old v3 grammar reached Application or lost integrity: %d %v", n, err)
			}
			cancel()
			_ = client.Close()
			_ = server.Close()
			_ = actors.Join()
			if !s.Retire() {
				t.Fatal("stream did not retire after old edition rejection")
			}
			checkLimitedMemory(t, 0, 0, 0)
		})
	}
}

func TestLimitedV4WireActorWindowGrowthToFourMiB(t *testing.T) {
	const bound = uint64(1 << 30)
	const initialWindow = uint64(256 << 10)
	const expandedWindow = uint64(4 << 20)
	payload := limitedPattern(0x31, int(expandedWindow+8192))
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		t.Run(roleName(role), func(t *testing.T) {
			session := startLimitedActorSession(t, role, "pipe", bound)
			writeProgressing := func(start, end uint64) {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				for offset := int(start); offset < int(end); {
					size := min(48<<10, int(end)-offset)
					if err := session.a.Write(ctx, payload[offset:offset+size]); err != nil {
						t.Fatalf("write at %d failed: %v", offset, err)
					}
					offset += size
					wantBase := uint64(offset)
					limitedWait(t, "peer retained progress", func() bool {
						return limitedOffsets(session.a).SendBase >= wantBase
					})
				}
			}
			writeProgressing(0, initialWindow)
			limitedWait(t, "full base ring", func() bool {
				return limitedReceiveFull(session.b) && limitedOffsets(session.b).ReceiveNext == initialWindow
			})
			limitedReadAll(t, session.b, payload[:8192])
			writeProgressing(initialWindow, expandedWindow+8192)
			limitedWait(t, "expanded ring delivery", func() bool {
				return limitedOffsets(session.b).ReceiveNext == expandedWindow+8192
			})
			checkLimitedMemory(t, 2, 0, 1)
			limitedReadAll(t, session.b, payload[8192:expandedWindow+8192])
			session.stop()
			checkLimitedMemory(t, 0, 0, 0)
		})
	}
}

func roleName(role wire.Role) string {
	if role == wire.RoleInitiator {
		return "initiator"
	}
	return "publisher"
}

func TestLimitedV4WirePairsDominationRegressionAndBounds(t *testing.T) {
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		t.Run(roleName(role), func(t *testing.T) {
			s := startLimited(t, new(LimitedOwner), role)
			codecReport := func(g, retained, limit uint64) transfer.LimitedRecord {
				t.Helper()
				var encoded bytes.Buffer
				ack := &wire.Acknowledgement{AttachmentGeneration: g, Offset: retained, Limit: limit}
				if err := wire.WriteContinuousRecord(&encoded, wire.Record{Acknowledgement: ack}); err != nil {
					t.Fatal(err)
				}
				decoded, err := wire.ReadContinuousStream(bytes.NewReader(encoded.Bytes()))
				limitedOK(t, err)
				if decoded.Acknowledgement == nil {
					t.Fatal("ACK did not decode")
				}
				record, err := limitedRecordForWire(decoded)
				limitedOK(t, err)
				return record
			}
			limitedOK(t, receiveLimited(t, s, 1, codecReport(1, 0, 262144)))
			limitedOK(t, s.Write(t.Context(), []byte{1, 2, 3}))
			w := nextLimited(t, s, 1)
			if w.Record.Data == nil || len(w.Record.Data.Payload) != 3 {
				t.Fatal("initial DATA missing")
			}
			limitedOK(t, s.Finish(w, nil))
			before := s.flow.Offsets()
			// Equal and wholly dominated valid pairs grant nothing.
			limitedOK(t, receiveLimited(t, s, 1, codecReport(1, 0, 262144)))
			limitedOK(t, receiveLimited(t, s, 1, codecReport(1, 0, 131072)))
			if s.flow.Offsets() != before {
				t.Fatal("dominated pair changed replay")
			}
			for _, bad := range []transfer.LimitedRecord{
				codecReport(2, 0, 262144),
				codecReport(1, 262145, 262144),
				codecReport(1, 1, 4194304+2),
				codecReport(1, 0, math.MaxUint64),
			} {
				limitedRefusal(t, receiveLimited(t, s, 1, bad))
			}
			// R > L is refused before any ledger transition.
			invalidPair := transfer.LimitedRecord{Report: &transfer.LimitReport{Generation: 1, Retained: 10, Limit: 9}}
			limitedRefusal(t, receiveLimited(t, s, 1, invalidPair))
			// A valid advancing R retires replay; valid advancing L alone
			// authorizes exposure without moving the replay base.
			limitedOK(t, receiveLimited(t, s, 1, codecReport(1, 1, 262144)))
			if s.flow.Offsets().SendBase != 1 {
				t.Fatal("R did not advance replay base")
			}
			limitedOK(t, receiveLimited(t, s, 1, codecReport(1, 1, 262145)))
			if s.flow.Offsets().SendBase != 1 {
				t.Fatal("L changed replay base")
			}
		})
	}
}

type limitedRecordInput interface {
	ReadRecord() (wire.StreamRecord, int, error)
	Discard()
}

// limitedActors owns the two serialized physical record actors of one
// limited Attachment. They use the real v4 codec and bounded record framing;
// the Attachment owner still interrupts physical I/O and retains authority.
type limitedActors struct {
	stream                     *limitedStream
	generation                 uint64
	continuous                 bool
	input                      limitedRecordInput
	output                     io.Writer
	readerDone, writerDone     chan struct{}
	readerResult, writerResult error
}

func startLimitedActors(ctx context.Context, stream *limitedStream, generation uint64, physical io.ReadWriter) (*limitedActors, error) {
	if ctx == nil || stream == nil || stream.flow == nil || physical == nil || generation == 0 ||
		stream.flow.Generation() != generation {
		return nil, transfer.ErrIntegrity
	}
	actors := &limitedActors{
		stream: stream, generation: generation, continuous: stream.continuous,
		input: recordSource(stream.continuous, physical), output: physical,
		readerDone: make(chan struct{}), writerDone: make(chan struct{}),
	}
	go actors.readLoop(ctx)
	go actors.writeLoop(ctx)
	return actors, nil
}

func (a *limitedActors) WriterDone() <-chan struct{} { return a.writerDone }

// Join waits for both original actors and retains their independent errors.
func (a *limitedActors) Join() error {
	if a == nil {
		return transfer.ErrIntegrity
	}
	<-a.readerDone
	<-a.writerDone
	return errors.Join(a.readerResult, a.writerResult)
}

func (a *limitedActors) readLoop(ctx context.Context) {
	defer func() {
		a.input.Discard()
		close(a.readerDone)
	}()
	for {
		if ctx.Err() != nil {
			return
		}
		ticket, err := a.stream.BeginRecord(a.generation)
		if err != nil {
			a.readerResult = err
			return
		}
		decoded, _, readErr := a.input.ReadRecord()
		if readErr != nil {
			if errors.Is(readErr, wire.ErrInvalidRecord) {
				a.readerResult = a.stream.FailRecord(ticket, readErr)
			} else {
				a.readerResult = a.stream.EndRecord(ticket, transfer.LimitedRecord{}, readErr)
			}
			if ctx.Err() != nil {
				a.readerResult = nil
			}
			return
		}
		record, err := limitedRecordForWire(decoded)
		if err != nil {
			a.readerResult = a.stream.FailRecord(ticket, err)
			return
		}
		if err := a.stream.commitRecord(ticket, record); err != nil {
			a.readerResult = err
			return
		}
	}
}

func (a *limitedActors) writeLoop(ctx context.Context) {
	var envelope []byte
	defer func() {
		clear(envelope)
		close(a.writerDone)
	}()
	dataLimit := wire.MaximumDataBytes
	if a.continuous {
		dataLimit = wire.MaximumContinuousDataBytes
	}
	for {
		if ctx.Err() != nil {
			return
		}
		w, err := a.stream.Admit(ctx, a.generation)
		if err != nil {
			if ctx.Err() != nil && errors.Is(err, context.Canceled) {
				return
			}
			a.writerResult = err
			return
		}
		record, convErr := limitedWireRecord(w.Record)
		var writeErr error
		if convErr != nil {
			writeErr = convErr
		} else if record.Data != nil {
			writeErr = wire.WriteDataRecord(a.output, record, dataLimit, &envelope)
		} else if a.continuous {
			writeErr = wire.WriteContinuousRecord(a.output, record)
		} else {
			writeErr = wire.Write(a.output, record)
		}
		finishErr := a.stream.Finish(w, writeErr)
		if writeErr != nil || finishErr != nil {
			if ctx.Err() == nil {
				a.writerResult = errors.Join(writeErr, finishErr)
			}
			return
		}
	}
}
