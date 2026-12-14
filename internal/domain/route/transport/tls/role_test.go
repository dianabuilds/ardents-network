package tls_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	stdtls "crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math/big"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

func roleCertificate(t *testing.T, start, end time.Time) (stdtls.Certificate, [32]byte) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(private) })
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: start, NotAfter: end,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	var key [32]byte
	copy(key[:], public)
	return stdtls.Certificate{Certificate: [][]byte{raw}, PrivateKey: private}, key
}

type roleAcceptance struct {
	connection *stdtls.Conn
	err        error
}

func TestDataJoinRolePinsItsALPN(t *testing.T) {
	for _, test := range []struct {
		name         string
		joinClient   bool
		joinServer   bool
		wantAccepted bool
	}{
		{name: "current-join", joinClient: true, joinServer: true, wantAccepted: true},
		{name: "old-holder", joinServer: true},
		{name: "old-rendezvous", joinClient: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Now()
			end := now.Add(time.Second)
			certificate, key := roleCertificate(t, now.Add(-time.Minute), now.Add(time.Minute))
			local, peer := net.Pipe()
			defer local.Close()
			defer peer.Close()
			open, accept := roletls.OpenRole, roletls.AcceptRole
			if test.joinClient {
				open = roletls.OpenJoinRole
			}
			if test.joinServer {
				accept = roletls.AcceptJoinRole
			}
			accepted := make(chan roleAcceptance, 1)
			go func() {
				conn, err := accept(t.Context(), peer, certificate, end)
				accepted <- roleAcceptance{conn, err}
			}()
			client, clientErr := open(t.Context(), local, key, end)
			server := <-accepted
			if !test.wantAccepted {
				if client != nil || server.connection != nil || clientErr == nil || server.err == nil {
					t.Fatal("mismatched JOIN protocol published a role stream", clientErr, server.err)
				}
				return
			}
			if err := errors.Join(clientErr, server.err); err != nil {
				t.Fatal(err)
			}
			var exported [2][]byte
			for i, conn := range []*stdtls.Conn{client, server.connection} {
				if conn.ConnectionState().NegotiatedProtocol != "ardents-route-v3-data-join-lease-2" {
					t.Fatal("wrong negotiated JOIN ALPN")
				}
				exporter, err := transport.ClosedRoleTLSExporter(transport.Retain(conn))
				if err != nil {
					t.Fatal(err)
				}
				exported[i], err = exporter("EXPORTER-route-join-edition-test", nil, 32)
				if err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(exported[0], exported[1]) {
				t.Fatal("JOIN peers derived different authenticated binding")
			}
		})
	}
}

func TestRetainedTLSReadPreservesOriginalPeerEOFProvenance(t *testing.T) {
	for _, localClose := range []bool{false, true} {
		t.Run(map[bool]string{false: "peer", true: "local"}[localClose], func(t *testing.T) {
			now := time.Now()
			certificate, key := roleCertificate(t, now.Add(-time.Minute), now.Add(time.Minute))
			raw, accepted, end := roleServer(t, certificate)
			client, err := roletls.OpenRole(t.Context(), raw, key, end)
			if err != nil {
				t.Fatal(err)
			}
			server := <-accepted
			if server.err != nil {
				t.Fatal(server.err)
			}
			if err := client.SetDeadline(end); err != nil {
				t.Fatal(err)
			}
			if err := server.connection.SetDeadline(end); err != nil {
				t.Fatal(err)
			}
			retained := transport.Retain(client)
			closed := make(chan error, 1)
			if localClose {
				closed <- retained.Close()
			} else {
				go func() { closed <- server.connection.CloseWrite() }()
			}
			var extra [1]byte
			n, readErr := retained.Read(extra[:])
			if err := <-closed; err != nil {
				t.Fatal("original close", err)
			}
			if n != 0 || readErr == nil {
				t.Fatal("original retirement result absent", n, readErr)
			}
			if !localClose && readErr != io.EOF {
				t.Fatal("Read changed actual TLS EOF", readErr)
			}
			observed := transport.RetainedPeerReadCause(retained, readErr)
			if transport.IsPeerRetirementCause(observed) == localClose || !errors.Is(observed, readErr) {
				t.Fatal("peer/local cause or original failure differs", observed)
			}
			if localClose && transport.IsPeerRetirementCause(transport.RetainedPeerReadCause(retained, io.EOF)) {
				t.Fatal("local Close manufactured peer EOF")
			}
			foreign := errors.New("EOF")
			for _, failure := range []error{foreign, errors.Join(io.EOF, foreign)} {
				if transport.RetainedPeerReadCause(retained, failure) != failure || transport.IsPeerRetirementCause(failure) {
					t.Fatal("foreign/mixed failure borrowed original read provenance", failure)
				}
			}
			if err := retained.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Real TLS runs over a pipe. These tests exercise transport authentication and
// bytes only; the certificate fixture supplies no Network or Admission right.
func roleServer(t *testing.T, certificate stdtls.Certificate) (net.Conn, <-chan roleAcceptance, time.Time) {
	t.Helper()
	local, remote := net.Pipe()
	end := time.Now().Add(3 * time.Second)
	result := make(chan roleAcceptance, 1)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		connection, err := roletls.AcceptRole(t.Context(), remote, certificate, end)
		result <- roleAcceptance{connection, err}
	}()
	t.Cleanup(func() { _ = local.Close(); _ = remote.Close(); <-joined })
	return local, result, end
}

func TestRoleTLSAuthenticatesExactPeerAndCarriesBytes(t *testing.T) {
	now := time.Now()
	certificate, key := roleCertificate(t, now.Add(-time.Minute), now.Add(time.Minute))
	raw, accepted, end := roleServer(t, certificate)
	client, err := roletls.OpenRole(t.Context(), raw, key, end)
	if err != nil {
		t.Fatal(err)
	}
	server := <-accepted
	if server.err != nil {
		t.Fatal(server.err)
	}
	clientState, serverState := client.ConnectionState(), server.connection.ConnectionState()
	if clientState.Version != stdtls.VersionTLS13 || serverState.Version != stdtls.VersionTLS13 ||
		clientState.NegotiatedProtocol != "ardents-route-v3-forward-lease-2" || serverState.NegotiatedProtocol != "ardents-route-v3-forward-lease-2" ||
		len(clientState.PeerCertificates) != 1 || len(serverState.PeerCertificates) != 0 {
		t.Fatal("role identity, version or exact profile differs")
	}
	clientExport, err := clientState.ExportKeyingMaterial("EXPORTER-route-adapter-test", nil, 32)
	if err != nil {
		t.Fatal(err)
	}
	serverExport, err := serverState.ExportKeyingMaterial("EXPORTER-route-adapter-test", nil, 32)
	if err != nil || !bytes.Equal(clientExport, serverExport) {
		t.Fatal("authenticated exporters differ", err)
	}
	for _, secured := range []*stdtls.Conn{client, server.connection} {
		retained := transport.Retain(secured)
		exporter, err := transport.ClosedRoleTLSExporter(retained)
		if err != nil {
			t.Fatal("retention lost authenticated TLS exporter", err)
		}
		got, err := exporter("EXPORTER-route-adapter-test", nil, 32)
		if err != nil || !bytes.Equal(got, clientExport) {
			t.Fatal("retention changed actual exporter bytes", err)
		}
		if _, ok := retained.(interface{ CloseWrite() error }); !ok {
			t.Fatal("retention lost actual TLS half-close")
		}
	}
	if err := client.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	if err := server.connection.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	payload := []byte("opaque transport bytes")
	read := make(chan error, 1)
	go func() {
		got := make([]byte, len(payload))
		_, err := io.ReadFull(server.connection, got)
		if err == nil && !bytes.Equal(got, payload) {
			err = io.ErrUnexpectedEOF
		}
		read <- err
	}()
	_, writeErr := client.Write(payload)
	readErr := <-read
	if writeErr != nil || readErr != nil {
		t.Fatal("actual ordered bytes failed", writeErr, readErr)
	}
}

func TestRoleTLSRefusesWrongKeyAndCertificateTimes(t *testing.T) {
	for _, refusal := range []string{"wrong-key", "expired", "future"} {
		t.Run(refusal, func(t *testing.T) {
			now := time.Now()
			start, end := now.Add(-time.Minute), now.Add(time.Minute)
			if refusal == "expired" {
				end = now.Add(-time.Minute)
			}
			if refusal == "future" {
				start = now.Add(time.Minute)
			}
			certificate, key := roleCertificate(t, start, end)
			if refusal == "wrong-key" {
				key[0] ^= 1
			}
			raw, accepted, bound := roleServer(t, certificate)
			connection, err := roletls.OpenRole(t.Context(), raw, key, bound)
			if connection != nil || err == nil {
				t.Fatal("invalid peer accepted")
			}
			_ = raw.Close()
			if result := <-accepted; result.err == nil {
				t.Fatal("rejected handshake completed at the peer")
			}
		})
	}
}

type observedRoleConnection struct {
	net.Conn
	writes  atomic.Int32
	maximum atomic.Int32
}

type observedRoleInput struct {
	net.Conn
	reads atomic.Int32
}

func (conn *observedRoleInput) Read(body []byte) (int, error) {
	conn.reads.Add(1)
	return conn.Conn.Read(body)
}

func TestRoleTLSReadsAvailableRecordWithoutHeaderCreditFragmentation(t *testing.T) {
	now := time.Now()
	certificate, key := roleCertificate(t, now.Add(-time.Minute), now.Add(time.Minute))
	raw, accepted, end := roleServer(t, certificate)
	observed := &observedRoleInput{Conn: raw}
	client, err := roletls.OpenRole(t.Context(), observed, key, end)
	if err != nil {
		t.Fatal(err)
	}
	server := <-accepted
	if server.err != nil {
		t.Fatal(server.err)
	}
	_ = client.SetDeadline(end)
	_ = server.connection.SetDeadline(end)
	// net.Pipe supplies exactly one already-available encrypted record. This
	// isolates TLS header fragmentation from packet timing and Route authority.
	payload := bytes.Repeat([]byte{0xa7}, 4096)
	observed.reads.Store(0)
	finished := make(chan error, 1)
	go func() { _, err := server.connection.Write(payload); finished <- err }()
	received := make([]byte, len(payload))
	_, readErr := io.ReadFull(client, received)
	if writeErr := <-finished; readErr != nil || writeErr != nil || !bytes.Equal(received, payload) {
		t.Fatal("original record changed", readErr, writeErr)
	}
	if count := observed.reads.Load(); count != 1 {
		t.Fatalf("one available TLS record consumed through %d raw reads, want 1", count)
	}
	original, ok := client.NetConn().(interface{ NetConn() net.Conn })
	if !ok || original.NetConn() != observed {
		t.Fatal("buffer lost original physical owner traversal")
	}
}

func (c *observedRoleConnection) Write(p []byte) (int, error) {
	c.writes.Add(1)
	for previous := c.maximum.Load(); int32(len(p)) > previous; previous = c.maximum.Load() {
		if c.maximum.CompareAndSwap(previous, int32(len(p))) {
			break
		}
	}
	return c.Conn.Write(p)
}

func TestRoleTLSWritesRecordsWithinRouteFrame(t *testing.T) {
	now := time.Now()
	certificate, key := roleCertificate(t, now.Add(-time.Minute), now.Add(time.Minute))
	raw, accepted, end := roleServer(t, certificate)
	observed := &observedRoleConnection{Conn: raw}
	client, err := roletls.OpenRole(t.Context(), observed, key, end)
	if err != nil {
		t.Fatal(err)
	}
	server := <-accepted
	if server.err != nil {
		t.Fatal(server.err)
	}
	_ = client.SetDeadline(end)
	_ = server.connection.SetDeadline(end)
	payload := bytes.Repeat([]byte{0x36}, (16<<10)+16)
	received := make([]byte, len(payload))
	finished := make(chan error, 1)
	go func() { _, err := io.ReadFull(server.connection, received); finished <- err }()
	observed.writes.Store(0)
	observed.maximum.Store(0)
	n, writeErr := transport.Retain(client).Write(payload)
	if readErr := <-finished; writeErr != nil || readErr != nil || n != len(payload) || !bytes.Equal(received, payload) {
		t.Fatal("record splitting changed bytes", n, writeErr, readErr)
	}
	if maximum, writes := observed.maximum.Load(), observed.writes.Load(); maximum > 16<<10 || writes != 2 {
		t.Fatalf("TLS records: maximum %d bytes, writes %d; want <=16384 bytes in two writes", maximum, writes)
	}
}

type heldRoleRecord struct {
	net.Conn
	hold             atomic.Bool
	entered, release chan struct{}
}

func (c *heldRoleRecord) Write(body []byte) (int, error) {
	if c.hold.CompareAndSwap(true, false) {
		close(c.entered)
		<-c.release
	}
	return c.Conn.Write(body)
}

func TestRoleTLSHalfCloseFollowsWholeSplitWrite(t *testing.T) {
	now := time.Now()
	certificate, key := roleCertificate(t, now.Add(-time.Minute), now.Add(time.Minute))
	raw, accepted, end := roleServer(t, certificate)
	held := &heldRoleRecord{Conn: raw, entered: make(chan struct{}), release: make(chan struct{})}
	client, err := roletls.OpenRole(t.Context(), held, key, end)
	if err != nil {
		t.Fatal(err)
	}
	server := <-accepted
	if server.err != nil {
		t.Fatal(server.err)
	}
	_ = client.SetDeadline(end)
	_ = server.connection.SetDeadline(end)
	retained := transport.Retain(client)
	payload := bytes.Repeat([]byte{0x5b}, 1<<20)
	readDone := make(chan error, 1)
	go func() {
		received, err := io.ReadAll(server.connection)
		if err == nil && !bytes.Equal(received, payload) {
			err = errors.New("half-close truncated original split write")
		}
		readDone <- err
	}()
	held.hold.Store(true)
	writeDone := make(chan error, 1)
	go func() {
		n, err := retained.Write(payload)
		if err == nil && n != len(payload) {
			err = io.ErrShortWrite
		}
		writeDone <- err
	}()
	<-held.entered // The original large Write already owns its first TLS record.
	closeStarted, closeDone := make(chan struct{}), make(chan error, 1)
	go func() {
		close(closeStarted)
		closeDone <- retained.(interface{ CloseWrite() error }).CloseWrite()
	}()
	<-closeStarted
	close(held.release)
	writeErr, closeErr, readErr := <-writeDone, <-closeDone, <-readDone
	if writeErr != nil || closeErr != nil || readErr != nil {
		t.Fatal("whole-write/half-close ordering", writeErr, closeErr, readErr)
	}
}

func TestRoleTLSInvalidBoundsRefuseBeforeOutput(t *testing.T) {
	for _, refusal := range []string{"nil-context", "zero-peer", "expired"} {
		t.Run(refusal, func(t *testing.T) {
			local, remote := net.Pipe()
			defer local.Close()
			defer remote.Close()
			raw := &observedRoleConnection{Conn: local}
			ctx := context.Background()
			key := [32]byte{1}
			end := time.Now().Add(time.Second)
			switch refusal {
			case "nil-context":
				ctx = nil
			case "zero-peer":
				key = [32]byte{}
			case "expired":
				end = time.Now().Add(-time.Second)
			}
			connection, err := roletls.OpenRole(ctx, raw, key, end)
			if connection != nil || err == nil || raw.writes.Load() != 0 {
				t.Fatal("invalid bounds reached output")
			}
		})
	}
	if connection, err := roletls.OpenRole(t.Context(), nil, [32]byte{1}, time.Now().Add(time.Second)); connection != nil || err == nil {
		t.Fatal("absent raw stream accepted")
	}
}

func TestRoleTLSSharedAuthenticationRejectsWrongProfileAndClientIdentity(t *testing.T) {
	for _, state := range []stdtls.ConnectionState{
		{Version: stdtls.VersionTLS12, NegotiatedProtocol: "ardents-route-v3-forward-lease-2"},
		{Version: stdtls.VersionTLS13, NegotiatedProtocol: "other"},
		{Version: stdtls.VersionTLS13, NegotiatedProtocol: "ardents-route-v3-forwarding-credit-1"},
		{Version: stdtls.VersionTLS13, NegotiatedProtocol: "ardents-route-v3-forward-lease-1"},
		{Version: stdtls.VersionTLS13, NegotiatedProtocol: "ardents-route-v3-forward-lease-2", PeerCertificates: []*x509.Certificate{{}}},
	} {
		if transport.ValidateRoleTLS(state, [32]byte{}, true, transport.ClosedRouteALPN) == nil {
			t.Fatal("invalid negotiated role state accepted")
		}
	}
}
