package lineguard

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"time"
)

func phasePair(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	var ends [2]*net.UnixConn
	for i, fd := range pair {
		c, err := packetChannel(fd)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if err = c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		ends[i] = c
	}
	return ends[0], ends[1]
}

func TestTerminalExchange(t *testing.T) {
	for _, test := range []string{"once", "zero", "stale", "short", "oversize", "no owner", "no operator", "early ack", "lost ack", "wrong ack", "cancel"} {
		t.Run(test, func(t *testing.T) {
			op, policy := phasePair(t)
			transport, owner := phasePair(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- terminalExchange(ctx, io.Discard, op, transport) }()
			send := func(c *net.UnixConn, p []byte) {
				t.Helper()
				if n, err := c.Write(p); err != nil || n != len(p) {
					t.Fatal(n, err)
				}
			}
			expect := func(c *net.UnixConn, p []byte) {
				t.Helper()
				var b [6]byte
				if n, err := c.Read(b[:]); err != nil || string(b[:n]) != string(p) {
					t.Fatal(n, err)
				}
			}
			msg := []byte{1, 0, 0, 0, 7}
			if test == "zero" {
				msg[4] = 0
			}
			send(policy, msg)
			if test != "zero" {
				expect(owner, msg)
				msg[0] = 2
				switch test {
				case "stale":
					msg[4]--
					send(owner, msg)
				case "short":
					send(owner, msg[:4])
				case "oversize":
					send(owner, append(msg, 0))
				case "no operator":
					_ = policy.Close()
				case "early ack":
					send(policy, []byte{3, 0, 0, 0, 7})
				case "no owner":
					_ = owner.Close()
				case "cancel":
					cancel()
				default:
					send(owner, msg)
					expect(policy, msg)
					msg[0] = 3
					switch test {
					case "wrong ack":
						msg[4]++
						send(policy, msg)
					case "lost ack":
						_ = policy.Close()
					case "once":
						send(owner, []byte{2, 0, 0, 0, 7})
						send(policy, msg)
						expect(owner, msg)
					}
				}
			}
			select {
			case err := <-done:
				if (err == nil) != (test == "once") || test == "cancel" && !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("unjoined exchange")
			}
			_ = op.Close()
			_ = transport.Close()
			for _, c := range []*net.UnixConn{policy, owner} {
				var buf [6]byte
				if n, _, err := c.ReadFromUnix(buf[:]); n > 0 {
					t.Fatal("unexpected extra packet", n, err)
				}
			}
		})
	}
}
