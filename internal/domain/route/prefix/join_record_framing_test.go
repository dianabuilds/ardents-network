package prefix_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
)

// This component test uses real Carriers, role TLS and lane writers. The
// payload stands in for Service TLS ciphertext after an authenticated write.
func TestJoinDataFitsOneCarrierFrame(t *testing.T) {
	for _, test := range []struct {
		profile                 transport.CarrierProfile
		data, oldTail, fullBody int
	}{
		{transport.ClosedCarrierTCP, 16195, 98, 16346},
		{transport.ClosedCarrierQUIC, 16217, 76, 16368},
	} {
		t.Run(string(test.profile), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			end, _ := ctx.Deadline()
			cert, key := transportCertificate(t, time.Now().Add(-time.Minute), end)
			endpoint := transportEndpointFor(t, test.profile)
			listener, err := listenTestSharedCarrier(test.profile, endpoint, cert, func([32]byte) bool { return false }, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			accepted := make(chan transport.ClosedSharedCarrier, 1)
			acceptErr := make(chan error, 1)
			go func() {
				peer, err := listener.Accept(ctx, 3*time.Second)
				accepted <- peer
				acceptErr <- err
			}()
			raw, err := openTestRoleCarrier(ctx, transport.ClosedRoleCarrierRequest{
				CarrierProfile: test.profile, Endpoint: endpoint, ExpectedServer: key, Deadline: end,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			if err := raw.SetDeadline(end); err != nil {
				t.Fatal(err)
			}
			// QUIC dispatches only once the original stream has carried bytes.
			if _, err := raw.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
			peer := <-accepted
			if err := <-acceptErr; err != nil {
				t.Fatal(err)
			}
			defer peer.Connection.Close()
			if err := peer.Connection.SetDeadline(end); err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadFull(peer.Connection, make([]byte, 1)); err != nil {
				t.Fatal(err)
			}

			recorder := &joinCarrierFrames{Conn: raw}
			sender, lower := openFramingPairSide(t, ctx, end, recorder)
			defer sender.Close()
			receiver, remote := openFramingPairSide(t, ctx, end, peer.Connection)
			defer receiver.Close()
			config := transport.RoleServerTLS(cert)
			config.NextProtos[0] = transport.ClosedJoinRoleALPN
			rolePeer := tls.Server(remote, config)
			handshake := make(chan error, 1)
			go func() { handshake <- rolePeer.HandshakeContext(ctx) }()
			role, err := roletls.OpenJoinRole(ctx, lower, key, end)
			if err != nil {
				t.Fatal(err)
			}
			if err := <-handshake; err != nil {
				t.Fatal(err)
			}

			reservation, err := sender.ReserveJoinReceive()
			if err != nil {
				t.Fatal(err)
			}
			defer reservation.Release()
			joined, lane, err := sender.PrepareNegotiatedJoined(ctx, transport.Retain(role), end, 1<<20, nil, reservation, reservation.Credit())
			if err != nil {
				t.Fatal(err)
			}
			defer joined.Close()
			if lane.RecordWriteLimit() != ardp.MaximumJoinBytes {
				t.Fatal("JOIN batch capacity changed", lane.RecordWriteLimit())
			}

			const serviceDataOverhead = 91 + transport.TLS13RecordOverhead
			write := func(data int, want []int) {
				t.Helper()
				body := bytes.Repeat([]byte{0x27}, data+serviceDataOverhead)
				_ = recorder.takeBodies()
				n, err := lane.Write(body)
				if err != nil || n != len(body) {
					t.Fatalf("JOIN write = %d, %v", n, err)
				}
				frame, err := ardp.ReadFrame(rolePeer)
				if err != nil || frame.Kind != ardp.KindBytes || !bytes.Equal(frame.Body, body) {
					t.Fatalf("received JOIN frame: kind = %d, body = %d bytes, error = %v", frame.Kind, len(frame.Body), err)
				}
				got := recorder.takeBodies()
				t.Logf("DATA %d B, Service ciphertext %d B, JOIN frame %d B, Carrier BYTES bodies %v",
					data, len(body), len(body)+ardp.HeaderSize, got)
				if !slices.Equal(got, want) {
					t.Fatalf("Carrier BYTES bodies %v, want %v", got, want)
				}
			}
			oldData := min(lane.RecordWriteLimit(), ardp.MaximumBodySize) - serviceDataOverhead
			write(oldData, []int{test.fullBody, test.oldTail})
			data := lane.SingleFrameWriteLimit() - serviceDataOverhead
			if data != test.data {
				t.Fatalf("DATA capacity = %d, want %d", data, test.data)
			}
			write(data, []int{test.fullBody})
		})
	}
}

func openFramingPairSide(t *testing.T, ctx context.Context, end time.Time, conn net.Conn) (*framing.Session, *framing.Lane) {
	t.Helper()
	session, lane, err := framing.PrepareJoined(ctx, conn, end, 1<<20, nil, framing.NewBudget(4<<20))
	if err != nil {
		t.Fatal(err)
	}
	session.Start()
	return session, lane
}

type joinCarrierFrames struct {
	net.Conn
	mu     sync.Mutex
	bodies []int
}

func (c *joinCarrierFrames) NetConn() net.Conn { return c.Conn }

func (c *joinCarrierFrames) Write(raw []byte) (int, error) {
	n, err := c.Conn.Write(raw)
	if n == len(raw) && err == nil {
		if frame, err := ardp.ReadFrame(bytes.NewReader(raw)); err == nil && frame.Kind == ardp.KindBytes {
			c.mu.Lock()
			c.bodies = append(c.bodies, len(frame.Body))
			c.mu.Unlock()
		}
	}
	return n, err
}

func (c *joinCarrierFrames) takeBodies() []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	bodies := c.bodies
	c.bodies = nil
	return bodies
}
