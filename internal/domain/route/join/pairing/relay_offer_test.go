package pairing

import (
	"bytes"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// The first two maximum frames each way let both sides offer a larger
// horizon. While the third frame is held on Y, X offers its matching end.
func TestJoinLimitOfferDuringRelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, budget, legs := limitedPeers(t, nil)
		for i, leg := range legs {
			readInitial(t, leg, i, true)
		}
		x, y := legs[0].conn, legs[1].conn
		defer func() { _ = x.Close() }()
		defer func() { _ = y.Close() }()
		frame, err := ardp.EncodeJoinFrame(ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: bytes.Repeat([]byte{0xab}, 65536)})
		if err != nil {
			t.Fatal(err)
		}
		send := func(c net.Conn, b []byte) {
			t.Helper()
			if n, err := c.Write(b); err != nil || n != len(b) {
				t.Fatal(n, err)
			}
		}
		receive := func(c net.Conn, want []byte) {
			t.Helper()
			got := make([]byte, len(want))
			if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, want) {
				t.Fatal("relay order or buffer contents", err)
			}
		}
		for range 2 {
			send(x, frame)
			receive(y, frame)
			send(y, frame)
			receive(x, frame)
		}
		const end = 262144 + 2*(65536+16)
		send(y, ardp.JoinFeedback(ardp.KindJoinOffer, end, end))
		send(x, frame)
		synctest.Wait() // No reader on Y, so its third output is held.
		if err := x.SetDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		send(x, ardp.JoinFeedback(ardp.KindJoinOffer, end, end))
		receive(x, ardp.JoinFeedback(ardp.KindJoinGrant, end))
		// A reverse GRANT is now due on Y, but cannot interrupt a frame.
		p.mu.Lock()
		pair := p.entries[[32]byte{4}]
		kind, limit := pair.sides[1].feedbackDue(pair.sides[0])
		active := pair.sides[1].activeKind
		p.mu.Unlock()
		if active != ardp.KindBytes || kind != ardp.KindJoinGrant || limit != end {
			t.Fatal("reverse feedback lost or interleaved")
		}
		receive(y, frame)
		receive(y, ardp.JoinFeedback(ardp.KindJoinGrant, end))
		synctest.Wait()
		_ = x.Close()
		for _, leg := range legs {
			<-leg.done
			if leg.err == nil {
				t.Fatal("raw disconnect accepted")
			}
			// Setup, five BYTES, one OFFER and one GRANT on each account.
			const want = 21129 + 5*65552 + 32 + 24
			if leg.receipt.Charged != want {
				t.Fatal("wrong debit", leg.receipt.Charged)
			}
			leg.cap.Release()
		}
		assertInitialBudget(t, budget, 262208)
	})
}

// Only a header fits behind the lent frame. Neither the next body nor a
// terminal effect may pass the outstanding write, even on a short read.
func TestJoinLimitRelayBarrier(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind byte
		body []byte
	}{
		{"data", ardp.KindBytes, []byte{7}},
		{"eof", ardp.KindEOF, nil},
		{"close", ardp.KindClose, []byte{0}},
		{"truncated", ardp.KindBytes, []byte{9}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, q, legs := limitedPeers(t, nil)
				for i, l := range legs {
					readInitial(t, l, i, true)
					l.cap.Release()
				}
				x, y := legs[0].conn, legs[1].conn
				first := []byte("ARDP\x00\x03\x06\x00\x00\x00\x00\x01\x00\x00\x00\x01x")
				if _, err := x.Write(first); err != nil {
					t.Fatal(err)
				}
				next := bytes.Clone(first[:16])
				next[6], next[15] = tc.kind, byte(len(tc.body))
				next = append(next, tc.body...)
				if tc.name == "truncated" {
					next = next[:8]
				}
				sent := make(chan error, 1)
				go func() { _, err := x.Write(next); sent <- err }()
				synctest.Wait()
				pair := p.entries[[32]byte{4}]
				if pair == nil || pair.sealed || pair.sides[0].eof || pair.sides[0].used != 21129+17 {
					t.Fatal("effect before output")
				}
				assertInitialBudget(t, q, 0)
				if tc.name == "truncated" {
					_ = x.Close()
					<-sent
				} else {
					if len(tc.body) > 0 && len(sent) != 0 {
						t.Fatal("premature read")
					}
					got := make([]byte, len(first))
					if _, err := io.ReadFull(y, got); err != nil || !bytes.Equal(first, got) {
						t.Fatal("changed held body", err)
					}
					if err := <-sent; err != nil {
						t.Fatal(err)
					}
					if tc.kind == ardp.KindClose {
						if _, err := io.ReadFull(x, got); err != nil || !bytes.Equal(next, got) {
							t.Fatal("close", err)
						}
					}
					got = got[:len(next)]
					if _, err := io.ReadFull(y, got); err != nil || !bytes.Equal(next, got) {
						t.Fatal("wrong order", err)
					}
					synctest.Wait()
					_ = x.Close()
				}
				for _, l := range legs {
					<-l.done
					if (l.err == nil) != (tc.kind == ardp.KindClose) {
						t.Fatal("terminal outcome", l.err)
					}
				}
				assertInitialBudget(t, q, 262208)
			})
		})
	}
}
