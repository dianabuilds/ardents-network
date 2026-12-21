//go:build join_limits && (linux || darwin)

package receiver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/bootstrap"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

type editionRoleConn struct{ *lifecycleConn }

func (*editionRoleConn) RoleTLSExporter() (transport.ClosedTLSExporter, error) {
	return func(_ string, digest []byte, _ int) ([]byte, error) { return bytes.Clone(digest), nil }, nil
}

type editionRoleFixture struct {
	receiver *Receiver
	conn     *editionRoleConn
	hello    ardp.Hello
	admits   *int
}

func editionPendingRole(t *testing.T, purpose ardp.Purpose, roleEnd time.Time, frames ...[]byte) *editionRoleFixture {
	t.Helper()
	now := time.Now()
	view := descriptorOuterView(t, now, "")
	id := byte(3)
	if purpose == ardp.PurposeIssuer {
		id = 2
	}
	duty, err := view.RetainDuty([32]byte{id}, now)
	if err != nil {
		t.Fatal(err)
	}
	a := role.Authority{Profile: view.Profile().ProfileBinding, Duty: duty, Current: func() (network.RuntimeView, error) { return view, nil }}
	h, err := a.FreshHello(roleEnd.UTC(), purpose, false)
	if err != nil {
		t.Fatal(err)
	}
	var input bytes.Buffer
	body, err := ardp.EncodeHello(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := ardp.WriteFrame(&input, ardp.Frame{Kind: ardp.KindHello, Body: body}); err != nil {
		t.Fatal(err)
	}
	for _, frame := range frames {
		input.Write(frame)
	}
	conn := &editionRoleConn{lifecycleConn: newLifecycleConn(false)}
	conn.input = bytes.NewReader(input.Bytes())
	admits := 0
	stop := errors.New("observed admission")
	r := &Receiver{config: ReceiverConfig{
		Authority: a,
		Admit: func(context.Context, Channel, []byte) (receiving.Grant, error) {
			admits++
			return receiving.Grant{}, stop
		},
		Issue: func(context.Context, []byte, bool) ([]byte, error) {
			return nil, errors.New("unexpected issuance")
		},
	}, queues: framing.NewBudget(4 << 20)}
	if purpose == ardp.PurposeIssuer {
		r.issuerWork = make(chan struct{}, 1)
		r.issuerWaiting = make(chan struct{}, 1)
	}
	return &editionRoleFixture{receiver: r, conn: conn, hello: h, admits: &admits}
}

func editionOutput(c *editionRoleConn) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.output...)
}

func editionFrameBytes(t *testing.T, kind uint8, lane uint32, body []byte) []byte {
	t.Helper()
	raw := []byte{'A', 'R', 'D', 'P', 0, 3, kind, 0}
	raw = binary.BigEndian.AppendUint32(raw, lane)
	raw = binary.BigEndian.AppendUint32(raw, uint32(len(body)))
	return append(raw, body...)
}

// The receiver reserves the paid receive window before its echo and only
// checks the exchange before spend. A failed reservation emits nothing and
// never reaches receiving Admission.
func TestJoinLimitForwardingWindowReserveBeforeEchoAndSpend(t *testing.T) {
	roleEnd := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	fx := editionPendingRole(t, ardp.PurposeForwarding, roleEnd, editionFrameBytes(t, ardp.KindParentWindow, 0, []byte{0, 0x18, 0, 0}))
	fx.receiver.queues = framing.NewBudget(uint64(ardp.ForwardingWindow) + (16 << 10) - 1)
	if err := fx.receiver.serveRole(t.Context(), fx.conn, nil, nil, nil); err == nil {
		t.Fatal("offer without receive capacity was accepted")
	}
	if len(editionOutput(fx.conn)) != 0 || *fx.admits != 0 {
		t.Fatalf("failed reserve wrote echo or spent: output=%x admits=%d", editionOutput(fx.conn), *fx.admits)
	}
}

func TestJoinLimitForwardingWindowRefusesBadOfferBeforeEffect(t *testing.T) {
	roleEnd := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	admit := make([]byte, 355)
	admit[0] = 2
	for _, tc := range []struct {
		name    string
		purpose ardp.Purpose
		frame   []byte
	}{
		{"lane-zero-kind-13", ardp.PurposeForwarding, editionFrameBytes(t, ardp.KindForwardingCredit, 0, []byte{0, 0x18, 0, 0})},
		{"wrong-window-value", ardp.PurposeForwarding, editionFrameBytes(t, ardp.KindParentWindow, 0, []byte{0, 0x18, 0, 1})},
		{"child-lane-kind-17", ardp.PurposeForwarding, editionFrameBytes(t, ardp.KindParentWindow, 1, []byte{0, 0x18, 0, 0})},
		{"parent-lane-kind-13", ardp.PurposeForwarding, editionFrameBytes(t, ardp.KindForwardingCredit, 1, []byte{0, 0x18, 0, 0})},
		{"admit-before-offer", ardp.PurposeForwarding, editionFrameBytes(t, ardp.KindAdmit, 0, admit)},
		{"wrong-role-kind-17", ardp.PurposeIssuer, editionFrameBytes(t, ardp.KindParentWindow, 0, []byte{0, 0x18, 0, 0})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := editionPendingRole(t, tc.purpose, roleEnd, tc.frame)
			if err := fx.receiver.serveRole(t.Context(), fx.conn, nil, nil, nil); err == nil {
				t.Fatal("invalid paid parent offer was accepted")
			}
			if len(editionOutput(fx.conn)) != 0 || *fx.admits != 0 {
				t.Fatalf("invalid offer caused echo or spend: output=%x admits=%d", editionOutput(fx.conn), *fx.admits)
			}
		})
	}
}

func TestJoinLimitForwardingWindowOrderAndRelease(t *testing.T) {
	roleEnd := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	offer := editionFrameBytes(t, ardp.KindParentWindow, 0, []byte{0, 0x18, 0, 0})
	for _, tc := range []struct {
		name   string
		frames [][]byte
		claim  *bootstrap.Claim
	}{
		{"second-window-instead-of-admit", [][]byte{offer, offer}, nil},
		{"bootstrap-after-paid-window", [][]byte{offer, editionFrameBytes(t, ardp.KindBootstrap, 0, []byte{2})}, nil},
		{"restricted-child-offer", [][]byte{offer}, &bootstrap.Claim{}},
		{"restricted-child-private-admit", [][]byte{editionFrameBytes(t, ardp.KindAdmit, 0, append([]byte{2}, make([]byte, 354)...))}, &bootstrap.Claim{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := editionPendingRole(t, ardp.PurposeForwarding, roleEnd, tc.frames...)
			fx.receiver.queues = framing.NewBudget(uint64(ardp.ForwardingWindow) + (16 << 10))
			err := fx.receiver.serveRole(t.Context(), fx.conn, nil, nil, tc.claim)
			if err == nil {
				t.Fatal("invalid ordering was accepted")
			}
			if *fx.admits != 0 {
				t.Fatal("invalid ordering reached receiving spend")
			}
			wantEcho := tc.claim == nil && tc.name != "restricted-child-offer"
			output := editionOutput(fx.conn)
			if wantEcho {
				echo, readErr := ardp.ReadFrame(bytes.NewReader(output))
				if readErr != nil || ardp.CheckParentWindow(echo) != nil || len(output) != ardp.HeaderSize+4 {
					t.Fatalf("valid offer echo differs: %x, %v", output, readErr)
				}
			} else if len(output) != 0 {
				t.Fatalf("restricted child emitted parent window: %x", output)
			}
			receive, err := fx.receiver.queues.ReserveForwardingReceive()
			if err != nil {
				t.Fatalf("failed paid exchange leaked its receive reservation: %v", err)
			}
			receive.Release()
		})
	}
}

type editionScriptedConn struct {
	mu       sync.Mutex
	in       *bytes.Reader
	out      bytes.Buffer
	deadline time.Time
	reads    int
	writes   int
	closed   bool
}

func newEditionScriptedConn(input []byte) *editionScriptedConn {
	return &editionScriptedConn{in: bytes.NewReader(input)}
}

func (c *editionScriptedConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	if c.in.Len() == 0 {
		return 0, io.EOF
	}
	return c.in.Read(p)
}

func (c *editionScriptedConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes++
	if c.closed {
		return 0, net.ErrClosed
	}
	return c.out.Write(p)
}

func (c *editionScriptedConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}

func (c *editionScriptedConn) LocalAddr() net.Addr  { return &net.TCPAddr{} }
func (c *editionScriptedConn) RemoteAddr() net.Addr { return &net.TCPAddr{} }
func (c *editionScriptedConn) SetDeadline(end time.Time) error {
	c.mu.Lock()
	c.deadline = end
	c.mu.Unlock()
	return nil
}
func (c *editionScriptedConn) SetReadDeadline(time.Time) error { return nil }
func (c *editionScriptedConn) SetWriteDeadline(time.Time) error {
	return nil
}
func (c *editionScriptedConn) outputBytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.out.Bytes()...)
}

func editionWindowWire(t *testing.T) []byte {
	t.Helper()
	return editionFrameBytes(t, ardp.KindParentWindow, 0, []byte{0, 0x18, 0, 0})
}

// The isolated Node Carrier exchange is exactly one lane-zero kind 17 each
// way, refuses missing, wrong, early OPEN and unexpected forms in both
// directions, rechecks authority around the frames and keeps the original
// absolute setup deadline without extending it.
func TestJoinLimitNodeCarrierEditionExchangeHelper(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(time.Minute)
	window := editionWindowWire(t)
	for _, dialer := range []bool{true, false} {
		name := "receiver"
		if dialer {
			name = "dialer"
		}
		t.Run(name+"/success", func(t *testing.T) {
			var conn *editionScriptedConn
			if dialer {
				conn = newEditionScriptedConn(window)
			} else {
				conn = newEditionScriptedConn(window)
			}
			if err := exchangeNodeCarrierEdition(t.Context(), conn, end, dialer, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			if conn.reads == 0 || conn.writes == 0 || !bytes.Equal(conn.outputBytes(), window) || !conn.deadline.Equal(end) {
				t.Fatalf("exchange I/O differs: reads=%d writes=%d out=%x deadline=%v", conn.reads, conn.writes, conn.outputBytes(), conn.deadline)
			}
		})
		t.Run(name+"/bad-forms", func(t *testing.T) {
			earlyOpen := editionFrameBytes(t, ardp.KindOpen, 1, editionOpenBodyForTest(t, now.Add(time.Minute)))
			for _, tc := range []struct {
				name  string
				input []byte
			}{
				{"missing", nil},
				{"lane-zero-kind-13", editionFrameBytes(t, ardp.KindForwardingCredit, 0, []byte{0, 0x18, 0, 0})},
				{"wrong-value", editionFrameBytes(t, ardp.KindParentWindow, 0, []byte{0, 0x18, 0, 1})},
				{"child-lane-kind-17", editionFrameBytes(t, ardp.KindParentWindow, 1, []byte{0, 0x18, 0, 0})},
				{"early-open", earlyOpen},
			} {
				t.Run(tc.name, func(t *testing.T) {
					conn := newEditionScriptedConn(tc.input)
					err := exchangeNodeCarrierEdition(t.Context(), conn, end, dialer, func() error { return nil })
					if err == nil {
						t.Fatal("invalid Node Carrier edition frame was accepted")
					}
					if dialer {
						if !bytes.Equal(conn.outputBytes(), window) {
							t.Fatal("dialer did not emit exactly its kind 17 offer before refusal")
						}
					} else if len(conn.outputBytes()) != 0 {
						t.Fatalf("receiver emitted echo after invalid offer: %x", conn.outputBytes())
					}
				})
			}
		})
		t.Run(name+"/authority-and-deadline", func(t *testing.T) {
			refusal := errors.New("original duty changed")
			conn := newEditionScriptedConn(window)
			if err := exchangeNodeCarrierEdition(t.Context(), conn, end, dialer, func() error { return refusal }); !errors.Is(err, refusal) || conn.writes != 0 || conn.reads != 0 {
				t.Fatalf("authority refusal crossed I/O: err=%v reads=%d writes=%d", err, conn.reads, conn.writes)
			}
			calls := 0
			conn = newEditionScriptedConn(window)
			err := exchangeNodeCarrierEdition(t.Context(), conn, end, dialer, func() error {
				calls++
				if dialer && calls == 2 || !dialer && calls == 2 {
					return refusal
				}
				return nil
			})
			if !errors.Is(err, refusal) {
				t.Fatal("post-frame authority refusal lost", err)
			}
			if !dialer && len(conn.outputBytes()) != 0 {
				t.Fatal("receiver echoed before its post-offer authority check")
			}
			past := time.Now().Add(-time.Second)
			conn = newEditionScriptedConn(window)
			if err := exchangeNodeCarrierEdition(t.Context(), conn, past, dialer, nil); err == nil || conn.reads != 0 || conn.writes != 0 {
				t.Fatal("expired setup bound still performed exchange I/O")
			}
			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			conn = newEditionScriptedConn(window)
			if err := exchangeNodeCarrierEdition(canceled, conn, end, dialer, nil); err == nil || conn.reads != 0 || conn.writes != 0 {
				t.Fatal("canceled exchange still performed I/O")
			}
		})
	}
}

func editionOpenBodyForTest(t *testing.T, end time.Time) []byte {
	t.Helper()
	body, err := ardp.EncodeNodeOpen(ardp.NodeOpen{Recipient: ardp.Open{
		RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: 7, Deadline: end,
	}, Restriction: ardp.OrdinaryChild})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// Outer Carrier deadline ordering remains the original ten-second setup bound
// while both waits happen inside it, and the session later receives the HELLO
// deadline. The echo exchange is one exact pair of 20-byte frames.
func TestJoinLimitReceiverOuterExchangeDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, accepted, hello, key := startOuterSetupReceiver(t)
		server, peer := net.Pipe()
		defer peer.Close()
		var mu sync.Mutex
		var deadlines []time.Time
		recording := &deadlineRecordingConn{Conn: server, record: func(end time.Time) {
			mu.Lock()
			deadlines = append(deadlines, end)
			mu.Unlock()
		}}
		accepted <- transport.ClosedSharedCarrier{Kind: transport.ClosedSharedNode, Connection: recording, NodeKey: key}
		if err := framing.SendHello(peer, hello); err != nil {
			t.Fatal(err)
		}
		if err := framing.Accepted(peer); err != nil {
			t.Fatal(err)
		}
		setupEnd := time.Now().Add(10 * time.Second)
		if err := ardp.WriteFrame(peer, ardp.ParentWindowFrame()); err != nil {
			t.Fatal(err)
		}
		echo, err := ardp.ReadFrame(peer)
		if err != nil || ardp.CheckParentWindow(echo) != nil {
			t.Fatalf("outer edition echo = %+v, %v", echo, err)
		}
		// Wait until the receiver has restored the HELLO deadline after exchange.
		synctest.Wait()
		mu.Lock()
		gotDeadlines := append([]time.Time(nil), deadlines...)
		mu.Unlock()
		if len(gotDeadlines) != 4 || !gotDeadlines[0].Equal(setupEnd) || !gotDeadlines[1].Equal(hello.Deadline) ||
			!gotDeadlines[2].Equal(setupEnd) || !gotDeadlines[3].Equal(hello.Deadline) {
			t.Fatalf("outer deadlines = %v, want %v/%v/%v/%v", gotDeadlines, setupEnd, hello.Deadline, setupEnd, hello.Deadline)
		}
		// Unexpected kind 17 after the exchange and session start retires only
		// this outer Carrier.
		if err := ardp.WriteFrame(peer, ardp.ParentWindowFrame()); err != nil {
			t.Fatal(err)
		}
		expectOuterPeerEOF(t, peer)
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	})
}

type deadlineRecordingConn struct {
	net.Conn
	record func(time.Time)
}

func (c *deadlineRecordingConn) SetDeadline(end time.Time) error {
	c.record(end)
	return c.Conn.SetDeadline(end)
}

func outerEditionPeer(t *testing.T, r *Receiver, accepted outerSetupListener, hello ardp.Hello, key [32]byte) net.Conn {
	t.Helper()
	server, peer := net.Pipe()
	accepted <- transport.ClosedSharedCarrier{Kind: transport.ClosedSharedNode, Connection: server, NodeKey: key}
	if err := framing.SendHello(peer, hello); err != nil {
		t.Fatal(err)
	}
	if err := framing.Accepted(peer); err != nil {
		t.Fatal(err)
	}
	return peer
}

func outerEditionExchange(t *testing.T, peer net.Conn) {
	t.Helper()
	if err := ardp.WriteFrame(peer, ardp.ParentWindowFrame()); err != nil {
		t.Fatal(err)
	}
	echo, err := ardp.ReadFrame(peer)
	if err != nil || ardp.CheckParentWindow(echo) != nil {
		t.Fatalf("outer edition echo = %+v, %v", echo, err)
	}
}

func outerNodeOpenBody(t *testing.T, hello ardp.Hello, node [32]byte, duty uint64, purpose uint8, restriction ardp.ChildRestriction, deadline time.Time) []byte {
	t.Helper()
	body, err := ardp.EncodeNodeOpen(ardp.NodeOpen{Recipient: ardp.Open{
		RecipientNodeID: node, RecipientDutyGeneration: duty, Purpose: purpose, Deadline: deadline,
	}, Restriction: restriction})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// Every fresh outer Node Carrier refuses an early OPEN and every invalid
// edition form before a session or child exists. Only after the echo does an
// exact 50-byte Node OPEN reach allocation, and an OPEN plus its initial
// handshake bytes may share one physical flight.
func TestJoinLimitReceiverOuterEditionAndOpenOrdering(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(t *testing.T, peer net.Conn, hello ardp.Hello) []byte
	}{
		{"early-open", func(t *testing.T, peer net.Conn, hello ardp.Hello) []byte {
			return editionFrameBytes(t, ardp.KindOpen, 1, outerNodeOpenBody(t, hello, hello.RecipientNodeID, hello.RecipientDutyGeneration, uint8(ardp.PurposeReachability), ardp.OrdinaryChild, hello.Deadline))
		}},
		{"lane-zero-kind-13", func(t *testing.T, _ net.Conn, _ ardp.Hello) []byte {
			return editionFrameBytes(t, ardp.KindForwardingCredit, 0, []byte{0, 0x18, 0, 0})
		}},
		{"wrong-window-value", func(t *testing.T, _ net.Conn, _ ardp.Hello) []byte {
			return editionFrameBytes(t, ardp.KindParentWindow, 0, []byte{0, 0x18, 0, 1})
		}},
		{"child-lane-kind-17", func(t *testing.T, _ net.Conn, _ ardp.Hello) []byte {
			return editionFrameBytes(t, ardp.KindParentWindow, 1, []byte{0, 0x18, 0, 0})
		}},
	} {
		t.Run("before-echo/"+tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, accepted, hello, key := startOuterSetupReceiver(t)
				peer := outerEditionPeer(t, r, accepted, hello, key)
				defer peer.Close()
				if _, err := peer.Write(tc.write(t, peer, hello)); err != nil && !errors.Is(err, io.ErrClosedPipe) {
					t.Fatal(err)
				}
				expectOuterPeerEOF(t, peer)
				if err := r.Close(); err != nil {
					t.Fatal(err)
				}
				if len(r.pool.entries) != 0 {
					t.Fatal("early OPEN or invalid edition allocated a pooled Carrier")
				}
			})
		})
	}
	t.Run("missing-after-accept", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r, accepted, hello, key := startOuterSetupReceiver(t)
			peer := outerEditionPeer(t, r, accepted, hello, key)
			synctest.Wait()
			_ = peer.Close()
			synctest.Wait()
			if len(r.pool.entries) != 0 {
				t.Fatal("missing edition exchange allocated a pooled Carrier")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
		})
	})
	for _, tc := range []struct {
		name string
		body func(t *testing.T, hello ardp.Hello) []byte
	}{
		{"node-open-49-rejected", func(t *testing.T, hello ardp.Hello) []byte {
			return ardp.EncodeOpen(ardp.Open{RecipientNodeID: hello.RecipientNodeID, RecipientDutyGeneration: hello.RecipientDutyGeneration, Purpose: uint8(ardp.PurposeReachability), Deadline: hello.Deadline}, false)
		}},
		{"node-open-unknown-restriction", func(t *testing.T, hello ardp.Hello) []byte {
			return append(ardp.EncodeOpen(ardp.Open{RecipientNodeID: hello.RecipientNodeID, RecipientDutyGeneration: hello.RecipientDutyGeneration, Purpose: uint8(ardp.PurposeReachability), Deadline: hello.Deadline}, false), 2)
		}},
	} {
		t.Run("after-echo/"+tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, accepted, hello, key := startOuterSetupReceiver(t)
				peer := outerEditionPeer(t, r, accepted, hello, key)
				defer peer.Close()
				outerEditionExchange(t, peer)
				if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindOpen, Lane: 1, Body: tc.body(t, hello)}); err != nil {
					t.Fatal(err)
				}
				expectOuterPeerEOF(t, peer)
				if err := r.Close(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
	t.Run("after-echo/wrong-recipient-close", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r, accepted, hello, key := startOuterSetupReceiver(t)
			peer := outerEditionPeer(t, r, accepted, hello, key)
			defer peer.Close()
			outerEditionExchange(t, peer)
			body := outerNodeOpenBody(t, hello, [32]byte{9}, hello.RecipientDutyGeneration, uint8(ardp.PurposeReachability), ardp.OrdinaryChild, hello.Deadline)
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindOpen, Lane: 1, Body: body}); err != nil {
				t.Fatal(err)
			}
			closed, err := ardp.ReadFrame(peer)
			if err != nil || closed.Kind != ardp.KindClose || closed.Lane != 1 || len(closed.Body) != 1 || closed.Body[0] != 1 {
				t.Fatalf("wrong recipient OPEN result = %+v, %v", closed, err)
			}
			if len(r.pool.entries) != 0 {
				t.Fatal("wrong recipient OPEN dialed or reused a Carrier")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("after-echo/open-plus-initial-flight", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r, accepted, hello, key := startOuterSetupReceiver(t)
			r.config.Certificate = outerTestCertificate(t)
			peer := outerEditionPeer(t, r, accepted, hello, key)
			defer peer.Close()
			outerEditionExchange(t, peer)
			open := editionFrameBytes(t, ardp.KindOpen, 1, outerNodeOpenBody(t, hello, hello.RecipientNodeID, hello.RecipientDutyGeneration, uint8(ardp.PurposeReachability), ardp.OrdinaryChild, hello.Deadline))
			initial := editionFrameBytes(t, ardp.KindBytes, 1, []byte{0x99, 0x03, 0x03, 0x00, 0x00})
			if _, err := peer.Write(append(open, initial...)); err != nil {
				t.Fatal(err)
			}
			closed, err := ardp.ReadFrame(peer)
			if err != nil || closed.Kind != ardp.KindClose || closed.Lane != 1 || len(closed.Body) != 1 || closed.Body[0] != 1 {
				t.Fatalf("pipelined OPEN flow = %+v, %v", closed, err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
		})
	})
}

func outerTestCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(private) })
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: private}
}

func editionForwardView(t *testing.T, now time.Time) network.RuntimeView {
	t.Helper()
	b := network.ProfileBinding{Network: [32]byte{101}, Generation: [32]byte{102}, EpochDigest: [32]byte{103}, Digest: [32]byte{104}, Epoch: 1, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	profile := network.ProfileFacts{ProfileBinding: b, IssuanceAuthorityKey: [32]byte{106}, IssuerNodeID: [32]byte{3}, IssuerDutyGeneration: 1,
		PermissionSignerKey: [32]byte{107}, ScheduleSignerKey: [32]byte{108}, AuthorizationNodeID: [32]byte{4},
		TokenKeys: []network.TokenKey{{WindowStart: now.Truncate(time.Hour), Class: 2, SPKI: [346]byte{1}}}}
	type nodeSpec struct {
		id      byte
		domain  uint8
		subrole uint8
		name    string
	}
	var records []network.NodeRecord
	var assignments []network.Assignment
	for _, spec := range []nodeSpec{
		{1, 1, 1, "initiator"},
		{2, 1, 2, "initiator"},
		{3, 2, 6, "rendezvous"},
		{4, 2, 7, "rendezvous"},
		{5, 1, 2, "initiator"},
		{6, 2, 4, "rendezvous"},
	} {
		record := network.NodeRecord{NodeID: [32]byte{spec.id}, RecordDigest: [32]byte{spec.id + 60}, PublicKey: [32]byte{spec.id + 20}, FamilyID: [32]byte{spec.id + 40}, Generation: 1,
			Assignment: spec.name, CarrierProfile: "ardents-carrier-tcp-tls-v2", Endpoint: "127.0.0.1:2000", Capacity: 1,
			ValidFrom: b.NotBefore, ValidUntil: b.NotAfter, AssignmentNotAfter: b.NotAfter}
		records = append(records, record)
		assignments = append(assignments, network.Assignment{NodeID: record.NodeID, RecordDigest: record.RecordDigest, Generation: record.Generation, RoleDomain: spec.domain, Subrole: spec.subrole})
	}
	membership, err := network.BindMembership(b, assignments, records)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := network.BindAcceptedState(network.EpochFacts{Network: b.Network, Number: b.Epoch, Digest: b.EpochDigest, ValidFrom: b.NotBefore, ValidUntil: b.NotAfter}, b.Generation, profile, membership)
	if err != nil {
		t.Fatal(err)
	}
	clock, err := network.ConfirmTime(network.ClockEvidence{Wall: now, Independent: now}, 0)
	if err != nil {
		t.Fatal(err)
	}
	view, err := accepted.Observe(clock)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

type editionForwardFixture struct {
	t        *testing.T
	now      time.Time
	view     network.RuntimeView
	receiver *Receiver
	parent   ardp.Hello
	source   *framing.Session
	lane     *framing.Lane
	conn     *lifecycleConn
}

func newEditionForwardFixture(t *testing.T, localID byte) *editionForwardFixture {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	view := editionForwardView(t, now)
	duty, err := view.RetainDuty([32]byte{localID}, now)
	if err != nil {
		t.Fatal(err)
	}
	authority := role.Authority{Profile: view.Profile().ProfileBinding, Duty: duty, Current: func() (network.RuntimeView, error) { return view, nil }}
	r := &Receiver{config: ReceiverConfig{Authority: authority}, queues: framing.NewBudget(4 << 20)}
	parent, err := authority.FreshHello(now.Add(time.Minute), ardp.PurposeForwarding, false)
	if err != nil {
		t.Fatal(err)
	}
	conn := newLifecycleConn(false)
	source, lane, err := framing.PrepareJoined(t.Context(), conn, now.Add(5*time.Minute), 1<<20, nil, framing.NewBudget(1<<20))
	if err != nil {
		t.Fatal(err)
	}
	source.Start()
	t.Cleanup(func() {
		_ = source.Close()
		_ = conn.Close()
	})
	return &editionForwardFixture{t: t, now: now, view: view, receiver: r, parent: parent, source: source, lane: lane, conn: conn}
}

func (f *editionForwardFixture) newSource(t *testing.T) *framing.Lane {
	t.Helper()
	conn := newLifecycleConn(false)
	source, lane, err := framing.PrepareJoined(t.Context(), conn, f.now.Add(5*time.Minute), 1<<20, nil, framing.NewBudget(1<<20))
	if err != nil {
		t.Fatal(err)
	}
	source.Start()
	t.Cleanup(func() {
		_ = source.Close()
		_ = conn.Close()
	})
	return lane
}

// An ordinary forwarding child of an authenticated Node Carrier is relay
// enabled with the same projected limit as the outgoing pooled Carrier lane.
func (f *editionForwardFixture) newRelaySource(t *testing.T) *framing.Lane {
	t.Helper()
	conn := newLifecycleConn(false)
	source := framing.PrepareNodeCarrier(t.Context(), conn, f.now.Add(5*time.Minute), nil, false, framing.NewBudget(1<<20), framing.Handlers{Relay: true})
	source.Start()
	t.Cleanup(func() {
		_ = source.Close()
		_ = conn.Close()
	})
	body, err := ardp.EncodeNodeOpen(ardp.NodeOpen{Recipient: ardp.Open{
		RecipientNodeID: [32]byte{2}, RecipientDutyGeneration: 1, Purpose: uint8(ardp.PurposeForwarding), Deadline: f.parent.Deadline,
	}, Restriction: ardp.OrdinaryChild})
	if err != nil {
		t.Fatal(err)
	}
	lane, err := source.Open(t.Context(), t.Context(), body)
	if err != nil {
		t.Fatal(err)
	}
	if err := lane.Admit(f.parent.Deadline); err != nil {
		t.Fatal(err)
	}
	return lane
}

func (f *editionForwardFixture) readyCarrier(targetID byte) (*pooledCarrier, *lifecycleConn) {
	f.t.Helper()
	duty, err := f.view.RetainDuty([32]byte{targetID}, f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	conn := newLifecycleConn(false)
	closed := make(chan struct{})
	close(closed)
	session := framing.PrepareNodeCarrier(context.Background(), conn, f.now.Add(5*time.Minute), nil, false, framing.NewBudget(1<<20), framing.Handlers{Relay: true})
	entry := &pooledCarrier{pool: &f.receiver.pool, peer: duty.NodeID, duty: duty, profile: f.view.ProfileBinding(), session: session, closeStarted: closed, changed: make(chan struct{}), releaseControl: func() {}}
	if f.receiver.pool.entries == nil {
		f.receiver.pool.entries = make(map[[32]byte]*pooledCarrier)
	}
	f.receiver.pool.entries[duty.NodeID] = entry
	f.t.Cleanup(func() {
		_ = session.Close()
		_ = conn.Close()
	})
	return entry, conn
}

func editionForwardBody(recipient byte, duty uint64, purpose ardp.Purpose, deadline time.Time) []byte {
	return ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{recipient}, RecipientDutyGeneration: duty, Purpose: uint8(purpose), Deadline: deadline}, false)
}

func editionFrameFromOutput(t *testing.T, conn *lifecycleConn) (ardp.Frame, error) {
	t.Helper()
	select {
	case raw := <-conn.writes:
		return ardp.ReadFrame(bytes.NewReader(raw))
	case <-time.After(2 * time.Second):
		t.Fatal("expected Node OPEN was not emitted")
		return ardp.Frame{}, errors.New("missing output")
	}
}

func (f *editionForwardFixture) forwardedOpen(t *testing.T, target *lifecycleConn, body []byte, restriction ardp.ChildRestriction, source *framing.Lane) ardp.Frame {
	t.Helper()
	if source == nil {
		source = f.lane
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- f.receiver.forward(ctx, source, f.parent, body, restriction) }()
	frame, err := editionFrameFromOutput(t, target)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("forward did not retire after cancellation")
	}
	return frame
}

func (f *editionForwardFixture) refusedForward(t *testing.T, body []byte, restriction ardp.ChildRestriction) {
	t.Helper()
	var err error
	if restriction == ardp.OrdinaryChild {
		err = f.receiver.forward(t.Context(), f.lane, f.parent, body, restriction)
	} else {
		err = f.receiver.forward(t.Context(), f.lane, f.parent, body, restriction)
	}
	if err == nil {
		t.Fatal("wrong OPEN reached the next hop")
	}
}

func TestJoinLimitForwardOpenAcceptedOnlyAfterExactFacts(t *testing.T) {
	parentID := func(f *editionForwardFixture) time.Time { return f.parent.Deadline }
	for _, tc := range []struct {
		name        string
		localID     byte
		poolTarget  byte
		body        func(f *editionForwardFixture) []byte
		restriction ardp.ChildRestriction
	}{
		{"endpoint-50-byte-open", 1, 2, func(f *editionForwardFixture) []byte {
			body, err := ardp.EncodeNodeOpen(ardp.NodeOpen{Recipient: ardp.Open{RecipientNodeID: [32]byte{2}, RecipientDutyGeneration: 1, Purpose: 7, Deadline: parentID(f)}, Restriction: ardp.OrdinaryChild})
			if err != nil {
				t.Fatal(err)
			}
			return body
		}, ardp.OrdinaryChild},
		{"wrong-recipient-node", 1, 2, func(f *editionForwardFixture) []byte {
			return editionForwardBody(99, 1, ardp.PurposeForwarding, parentID(f))
		}, ardp.OrdinaryChild},
		{"wrong-duty", 1, 2, func(f *editionForwardFixture) []byte {
			return editionForwardBody(2, 2, ardp.PurposeForwarding, parentID(f))
		}, ardp.OrdinaryChild},
		{"wrong-purpose", 1, 2, func(f *editionForwardFixture) []byte {
			return editionForwardBody(2, 1, ardp.PurposeReachability, parentID(f))
		}, ardp.OrdinaryChild},
		{"deadline-after-parent", 1, 2, func(f *editionForwardFixture) []byte {
			return editionForwardBody(2, 1, ardp.PurposeForwarding, parentID(f).Add(time.Second))
		}, ardp.OrdinaryChild},
		{"wrong-profile-digest", 1, 2, func(f *editionForwardFixture) []byte {
			f.parent.ProfileDigest[0]++
			return editionForwardBody(2, 1, ardp.PurposeForwarding, parentID(f))
		}, ardp.OrdinaryChild},
		{"restricted-wrong-purpose", 1, 2, func(f *editionForwardFixture) []byte {
			return editionForwardBody(2, 1, ardp.PurposeDataJoin, parentID(f))
		}, ardp.IssuerBootstrapChild},
		{"restricted-wrong-destination", 1, 3, func(f *editionForwardFixture) []byte {
			return editionForwardBody(3, 1, ardp.PurposeForwarding, parentID(f))
		}, ardp.IssuerBootstrapChild},
		{"issuer-wrong-node", 5, 4, func(f *editionForwardFixture) []byte {
			return editionForwardBody(4, 1, ardp.PurposeIssuer, parentID(f))
		}, ardp.OrdinaryChild},
		{"issuer-wrong-duty", 5, 3, func(f *editionForwardFixture) []byte {
			return editionForwardBody(3, 2, ardp.PurposeIssuer, parentID(f))
		}, ardp.OrdinaryChild},
		{"authorization-wrong-node", 5, 3, func(f *editionForwardFixture) []byte {
			return editionForwardBody(3, 1, ardp.PurposeAuthorization, parentID(f))
		}, ardp.OrdinaryChild},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditionForwardFixture(t, tc.localID)
			entry, target := f.readyCarrier(tc.poolTarget)
			f.refusedForward(t, tc.body(f), tc.restriction)
			if len(editionOutputFromLifecycle(target)) != 0 {
				t.Fatal("rejected OPEN emitted or forwarded bytes")
			}
			select {
			case raw := <-target.writes:
				t.Fatalf("rejected OPEN wrote Carrier bytes: %x", raw)
			default:
			}
			f.receiver.pool.mu.Lock()
			retained := f.receiver.pool.entries[entry.peer]
			refs := entry.refs
			f.receiver.pool.mu.Unlock()
			if retained != entry || refs != 0 {
				t.Fatal("rejected OPEN reused or released the ready Carrier")
			}
			if !entry.session.Live() {
				t.Fatal("rejected OPEN retired the healthy ready Carrier")
			}
		})
	}
}

func editionOutputFromLifecycle(c *lifecycleConn) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.output...)
}

func TestJoinLimitForwardDerivesRestrictionByteFromAdmission(t *testing.T) {
	for _, tc := range []struct {
		name        string
		localID     byte
		poolTarget  byte
		recipient   byte
		purpose     ardp.Purpose
		restriction ardp.ChildRestriction
	}{
		{"ordinary-forwarding", 1, 2, 2, ardp.PurposeForwarding, ardp.OrdinaryChild},
		{"restricted-forwarding", 1, 2, 2, ardp.PurposeForwarding, ardp.IssuerBootstrapChild},
		{"restricted-issuer", 5, 3, 3, ardp.PurposeIssuer, ardp.IssuerBootstrapChild},
		{"restricted-authorization", 5, 4, 4, ardp.PurposeAuthorization, ardp.IssuerBootstrapChild},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditionForwardFixture(t, tc.localID)
			_, target := f.readyCarrier(tc.poolTarget)
			body := editionForwardBody(tc.recipient, 1, tc.purpose, f.parent.Deadline)
			frame := f.forwardedOpen(t, target, body, tc.restriction, nil)
			if frame.Kind != ardp.KindOpen || frame.Lane != 1 || len(frame.Body) != 50 {
				t.Fatalf("forwarded Node OPEN = %+v", frame)
			}
			decoded, err := ardp.DecodeNodeOpen(frame.Body)
			if err != nil || decoded.Restriction != tc.restriction || decoded.Recipient.RecipientNodeID != [32]byte{tc.recipient} {
				t.Fatalf("forwarded restriction differs: %+v, %v", decoded, err)
			}
		})
	}
}

// Ordinary and restricted children share one checked pooled Carrier inside S
// as distinct lanes and never share a lane or its authority.
func TestJoinLimitOrdinaryAndRestrictedSharePooledCarrierLanes(t *testing.T) {
	f := newEditionForwardFixture(t, 1)
	_, target := f.readyCarrier(2)
	bodyOrdinary := editionForwardBody(2, 1, ardp.PurposeForwarding, f.parent.Deadline)
	bodyRestricted := editionForwardBody(2, 1, ardp.PurposeForwarding, f.parent.Deadline)
	sourceA, sourceB := f.newRelaySource(t), f.newSource(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- f.receiver.forward(ctx, sourceA, f.parent, bodyOrdinary, ardp.OrdinaryChild) }()
	go func() { done <- f.receiver.forward(ctx, sourceB, f.parent, bodyRestricted, ardp.IssuerBootstrapChild) }()
	first, err := editionFrameFromOutput(t, target)
	if err != nil {
		t.Fatal(err)
	}
	second, err := editionFrameFromOutput(t, target)
	if err != nil {
		t.Fatal(err)
	}
	if first.Lane == second.Lane || first.Kind != ardp.KindOpen || second.Kind != ardp.KindOpen {
		t.Fatalf("shared pool children collided: %+v / %+v", first, second)
	}
	restrictions := map[ardp.ChildRestriction]uint32{}
	for _, frame := range []ardp.Frame{first, second} {
		decoded, err := ardp.DecodeNodeOpen(frame.Body)
		if err != nil {
			t.Fatal(err)
		}
		restrictions[decoded.Restriction] = frame.Lane
	}
	if len(restrictions) != 2 || restrictions[ardp.OrdinaryChild] == 0 || restrictions[ardp.IssuerBootstrapChild] == 0 ||
		restrictions[ardp.OrdinaryChild] == restrictions[ardp.IssuerBootstrapChild] {
		t.Fatalf("mixed shared lanes carried restrictions %v", restrictions)
	}
	cancel()
	for range 2 {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("shared pool children did not join")
		}
	}
}

func startEditionOuterReceiver(t *testing.T, localID, peerID byte) (*Receiver, outerSetupListener, ardp.Hello, [32]byte, *int) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	view := editionForwardView(t, now)
	duty, err := view.RetainDuty([32]byte{localID}, now)
	if err != nil {
		t.Fatal(err)
	}
	local, err := view.Member(duty.NodeID, now)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := view.Member([32]byte{peerID}, now)
	if err != nil {
		t.Fatal(err)
	}
	profile := view.Profile()
	hello := ardp.Hello{NetworkID: profile.Network, StateGeneration: profile.Generation, StateDigest: profile.EpochDigest,
		ProfileDigest: profile.Digest, RecipientNodeID: local.NodeID, RecipientDutyGeneration: local.DutyGeneration,
		Purpose: ardp.PurposeForwarding, ChannelNonce: [32]byte{1}, Deadline: now.Add(time.Minute)}
	admits := 0
	r := &Receiver{config: ReceiverConfig{
		Authority:   role.Authority{Profile: view.Profile().ProfileBinding, Duty: duty, Current: func() (network.RuntimeView, error) { return view, nil }},
		Certificate: outerTestCertificate(t),
		Admit: func(context.Context, Channel, []byte) (receiving.Grant, error) {
			admits++
			return receiving.Grant{}, errors.New("invalid ALPN reached receiving spend")
		},
	}}
	r.ctx, r.cancel = context.WithCancel(t.Context())
	accepted := make(outerSetupListener)
	r.listener = accepted
	r.connections = make(map[net.Conn]struct{})
	r.done = make(chan struct{})
	r.queues = framing.NewBudget(64 << 20)
	r.bootstrap = bootstrap.NewBudget()
	go r.run()
	t.Cleanup(func() { _ = r.Close() })
	return r, accepted, hello, peer.PublicKey, &admits
}

type clientHelloCapture struct {
	mu          sync.Mutex
	buf         bytes.Buffer
	readBlocked chan struct{}
	closed      chan struct{}
	readOnce    sync.Once
	closeOnce   sync.Once
}

func newClientHelloCapture() *clientHelloCapture {
	return &clientHelloCapture{readBlocked: make(chan struct{}), closed: make(chan struct{})}
}

func (c *clientHelloCapture) Read([]byte) (int, error) {
	c.readOnce.Do(func() { close(c.readBlocked) })
	<-c.closed
	return 0, net.ErrClosed
}

func (c *clientHelloCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.closed:
		return 0, net.ErrClosed
	default:
	}
	return c.buf.Write(p)
}

func (c *clientHelloCapture) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return nil
}

func (c *clientHelloCapture) LocalAddr() net.Addr             { return &net.TCPAddr{} }
func (c *clientHelloCapture) RemoteAddr() net.Addr            { return &net.TCPAddr{} }
func (c *clientHelloCapture) SetDeadline(time.Time) error     { return nil }
func (c *clientHelloCapture) SetReadDeadline(time.Time) error { return nil }
func (c *clientHelloCapture) SetWriteDeadline(time.Time) error {
	return nil
}
func (c *clientHelloCapture) bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.buf.Bytes()...)
}

func capturedClientHello(t *testing.T, protocols []string) []byte {
	t.Helper()
	capture := newClientHelloCapture()
	config := transport.RoleClientTLS([32]byte{1})
	config.NextProtos = protocols
	done := make(chan error, 1)
	go func() {
		client := tls.Client(capture, config)
		done <- client.HandshakeContext(t.Context())
	}()
	select {
	case <-capture.readBlocked:
	case <-time.After(2 * time.Second):
		t.Fatal("TLS client did not write its ClientHello")
	}
	_ = capture.Close()
	<-done
	raw := capture.bytes()
	if len(raw) == 0 {
		t.Fatal("empty captured ClientHello")
	}
	return raw
}

// The data JOIN receiver pins ALPN -3 on the inner TLS handshake before any
// HELLO, presentation or spend. A legacy version-3 RESULT cannot arrive on a
// rejected handshake to protect that spend.
func TestJoinLimitDataJoinALPNPrecedesAdmissionSpend(t *testing.T) {
	r, accepted, hello, peerKey, admits := startEditionOuterReceiver(t, 6, 2)
	peer := outerEditionPeer(t, r, accepted, hello, peerKey)
	defer peer.Close()
	outerEditionExchange(t, peer)
	open := editionFrameBytes(t, ardp.KindOpen, 1, outerNodeOpenBody(t, hello, hello.RecipientNodeID, hello.RecipientDutyGeneration, uint8(ardp.PurposeDataJoin), ardp.OrdinaryChild, hello.Deadline))
	legacyHello := capturedClientHello(t, []string{transport.ClosedRouteProfile + "-data-join-2"})
	initial := editionFrameBytes(t, ardp.KindBytes, 1, legacyHello)
	if err := peer.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Write(append(open, initial...)); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	for range 8 {
		frame, err := ardp.ReadFrame(peer)
		if err != nil {
			t.Fatalf("legacy ALPN did not leave a local lane refusal: %v", err)
		}
		if frame.Kind == ardp.KindBytes && frame.Lane == 1 {
			continue
		}
		if frame.Kind != ardp.KindClose || frame.Lane != 1 || len(frame.Body) != 1 || frame.Body[0] != 1 {
			t.Fatalf("legacy ALPN produced unexpected frame %+v", frame)
		}
		break
	}
	if *admits != 0 {
		t.Fatal("legacy data JOIN ALPN reached receiving Admission spend")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

// A restricted Node OPEN is bound to its reserved adjacency claim before any
// TLS allocation and only for the exact forwarding path to Issuer or the
// pinned Authorization duty. Private admission remains refused.
func TestJoinLimitRestrictedNodeOpenBindsBeforeTLS(t *testing.T) {
	for _, tc := range []struct {
		name         string
		localID      byte
		peerID       byte
		purpose      ardp.Purpose
		valid        bool
		reservations int
	}{
		{"restricted-issuer", 3, 2, ardp.PurposeIssuer, true, 1},
		{"restricted-authorization", 4, 2, ardp.PurposeAuthorization, true, 1},
		{"restricted-interior-forwarding", 5, 1, ardp.PurposeForwarding, true, 1},
		{"restricted-wrong-destination", 3, 2, ardp.PurposeForwarding, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, accepted, hello, peerKey, admits := startEditionOuterReceiver(t, tc.localID, tc.peerID)
			reservations := 0
			stop := errors.New("reserved restricted bootstrap work")
			r.config.ReserveBootstrap = func(context.Context, time.Time) (func() error, error) {
				reservations++
				return nil, stop
			}
			peer := outerEditionPeer(t, r, accepted, hello, peerKey)
			defer peer.Close()
			outerEditionExchange(t, peer)
			body := outerNodeOpenBody(t, hello, hello.RecipientNodeID, hello.RecipientDutyGeneration, uint8(tc.purpose), ardp.IssuerBootstrapChild, hello.Deadline)
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindOpen, Lane: 1, Body: body}); err != nil {
				t.Fatal(err)
			}
			closed, err := ardp.ReadFrame(peer)
			if err != nil || closed.Kind != ardp.KindClose || closed.Lane != 1 || len(closed.Body) != 1 || closed.Body[0] != 1 {
				t.Fatalf("restricted OPEN refusal = %+v, %v", closed, err)
			}
			if reservations != tc.reservations {
				t.Fatalf("restricted reservations = %d, want %d", reservations, tc.reservations)
			}
			if *admits != 0 {
				t.Fatal("restricted child reached private Admission")
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
