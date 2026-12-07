//go:build linux || darwin

package receiver

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/bootstrap"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
)

type outerSetupListener chan transport.ClosedSharedCarrier

func (l outerSetupListener) Accept(ctx context.Context, _ time.Duration) (transport.ClosedSharedCarrier, error) {
	select {
	case accepted := <-l:
		return accepted, nil
	case <-ctx.Done():
		return transport.ClosedSharedCarrier{}, ctx.Err()
	}
}

func (outerSetupListener) Close() error { return nil }

// Replace only the handoff of a classified connection and the source of State
// facts. The real Receiver owns dispatch, framing, interruption and join.
func startOuterSetupReceiver(t *testing.T) (*Receiver, outerSetupListener, ardp.Hello, [32]byte) {
	t.Helper()
	f := newDescriptorOuterPeerFixture(t, time.Now().UTC().Truncate(time.Second), "")
	r := f.receiver
	r.config.Authority.Current = func() (network.RuntimeView, error) { return f.view, nil }
	r.ctx, r.cancel = context.WithCancel(t.Context())
	accepted := make(outerSetupListener)
	r.listener = accepted
	r.connections = make(map[net.Conn]struct{})
	r.done = make(chan struct{})
	r.queues = framing.NewBudget(64 << 20)
	r.bootstrap = bootstrap.NewBudget()
	go r.run()
	t.Cleanup(func() { _ = r.Close() })
	f.hello.ChannelNonce = [32]byte{1}
	return r, accepted, f.hello, f.peer.PublicKey
}

type outerSetupFault struct {
	net.Conn
	deadlineCall          int32
	calls                 atomic.Int32
	entered               chan time.Time
	proceed               chan struct{}
	deadlineErr, closeErr error
}

func (c *outerSetupFault) SetDeadline(end time.Time) error {
	if c.calls.Add(1) == c.deadlineCall {
		c.entered <- end
		<-c.proceed
		if c.deadlineErr != nil {
			return c.deadlineErr
		}
	}
	return c.Conn.SetDeadline(end)
}

func (c *outerSetupFault) Close() error { return errors.Join(c.Conn.Close(), c.closeErr) }

func TestReceiverRetainsOuterSetupDeadlineFailure(t *testing.T) {
	deadlineFailure := errors.New("original Carrier SetDeadline failure")
	closeFailure := errors.New("same Carrier Close failure")
	for _, test := range []struct {
		name                  string
		deadlineCall          int32
		deadlineErr, closeErr error
		interrupt             bool
	}{
		{"before HELLO", 1, deadlineFailure, nil, false},
		{"before HELLO with close failure", 1, deadlineFailure, closeFailure, true},
		{"HELLO deadline", 2, deadlineFailure, nil, false},
		{"clean interruption", 1, nil, nil, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r, accepted, hello, key := startOuterSetupReceiver(t)
				server, peer := net.Pipe()
				defer peer.Close()
				conn := &outerSetupFault{
					Conn: server, deadlineCall: test.deadlineCall, deadlineErr: test.deadlineErr, closeErr: test.closeErr,
					entered: make(chan time.Time, 1), proceed: make(chan struct{}),
				}
				proceed := sync.OnceFunc(func() { close(conn.proceed) })
				defer proceed()
				accepted <- transport.ClosedSharedCarrier{Kind: transport.ClosedSharedNode, Connection: conn, NodeKey: key}
				wantDeadline := time.Now().Add(10 * time.Second)
				if test.deadlineCall == 2 {
					if err := framing.SendHello(peer, hello); err != nil {
						t.Fatal(err)
					}
					if err := framing.Accepted(peer); err != nil {
						t.Fatal(err)
					}
					wantDeadline = hello.Deadline
				}
				if end := <-conn.entered; !end.Equal(wantDeadline) {
					t.Fatalf("setup deadline = %v, want %v", end, wantDeadline)
				}

				joined := make(chan error, 1)
				if test.interrupt {
					go func() { joined <- r.Close() }()
					expectOuterPeerEOF(t, peer)
					synctest.Wait()
					select {
					case err := <-joined:
						t.Fatal("Receiver.Close returned before setup joined", err)
					default:
					}
					proceed()
				} else {
					proceed()
					expectOuterPeerEOF(t, peer)
					synctest.Wait()
					r.mu.Lock()
					connections := len(r.connections)
					r.mu.Unlock()
					if connections != 0 || r.ctx.Err() != nil {
						t.Fatal("failed handler did not retire independently of Receiver", connections, r.ctx.Err())
					}
					go func() { joined <- r.Close() }()
				}
				result := <-joined
				<-r.Done()
				t.Logf("peer saw EOF and Receiver joined; Close returned %v", result)
				if test.deadlineErr == nil && result != nil || test.deadlineErr != nil && !errors.Is(result, test.deadlineErr) {
					t.Errorf("Receiver.Close = %v, want deadline result %v", result, test.deadlineErr)
				}
				if test.closeErr != nil && !errors.Is(result, test.closeErr) {
					t.Errorf("Receiver.Close = %v, missing close cause %v", result, test.closeErr)
				}
				if again := r.Close(); again != result {
					t.Errorf("repeated Close returned %v, want retained %v", again, result)
				}
			})
		})
	}
}

func TestReceiverOuterSetupRefusalLeavesNeighborUsable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, accepted, hello, key := startOuterSetupReceiver(t)
		server, peer := net.Pipe()
		defer peer.Close()
		accepted <- transport.ClosedSharedCarrier{Kind: transport.ClosedSharedNode, Connection: server, NodeKey: key}
		if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindKeepalive}); err != nil {
			t.Fatal(err)
		}
		expectOuterPeerEOF(t, peer)

		neighbor, holder := net.Pipe()
		defer holder.Close()
		accepted <- transport.ClosedSharedCarrier{Kind: transport.ClosedSharedNode, Connection: neighbor, NodeKey: key}
		if err := framing.SendHello(holder, hello); err != nil {
			t.Fatal(err)
		}
		if err := framing.Accepted(holder); err != nil {
			t.Fatal("neighbor did not complete the outer handshake", err)
		}
		if err := r.Close(); err != nil {
			t.Fatal("ordinary refusal or clean interruption poisoned Receiver.Close", err)
		}
		expectOuterPeerEOF(t, holder)
		if err := r.Close(); err != nil {
			t.Fatal("repeated clean Close returned a failure", err)
		}
	})
}

func expectOuterPeerEOF(t *testing.T, peer net.Conn) {
	t.Helper()
	var byteRead [1]byte
	if n, err := peer.Read(byteRead[:]); n != 0 || err != io.EOF {
		t.Fatalf("peer read = %d, %v, want EOF without output", n, err)
	}
}
