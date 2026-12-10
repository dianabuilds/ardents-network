package pairing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

// Pairing receives already-admitted work. The refill callback models the
// receiving owner's outcome; the Stock rollover test checks real rights.
func TestOriginalJoinRelaysAcrossClockBoundary(t *testing.T) {
	for _, test := range []struct {
		name   string
		refill bool
		chunks int
	}{
		{name: "existing-reserve", chunks: 2},
		{name: "refill", refill: true, chunks: 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				boundary := time.Now().UTC().Truncate(time.Hour).Add(time.Hour)
				time.Sleep(time.Until(boundary.Add(-2 * time.Second)))
				fixture := newJoinBoundsFixture()
				defer fixture.close(t)
				request, err := ardp.EncodeJoinRequest(joinBoundsRequest(1, 1))
				if err != nil {
					t.Fatal(err)
				}
				type refillObservation struct {
					at        time.Time
					remaining uint64
				}
				replenished := make(chan refillObservation, 2)
				const initial = 40 << 10
				holder := fixture.startWithJoinBody(t, request, nil, [32]byte{3}, initial,
					func(_ context.Context, remaining uint64, _ []byte) (uint64, error) {
						replenished <- refillObservation{time.Now(), remaining}
						return 32 << 20, nil
					})
				peer := fixture.start(t, joinBoundsRequest(2, 2), nil)
				readJoinBoundsResult(t, holder, 1)
				readJoinBoundsResult(t, peer, 2)

				chunk := bytes.Repeat([]byte{0, 17, 128, 255}, 2<<10)
				digest := sha256.New()
				var delivered int
				for i := range test.chunks {
					if i == 1 {
						time.Sleep(time.Until(boundary))
						if test.refill {
							token := make([]byte, 355)
							token[0] = 2
							if err := ardp.WriteFrame(holder.conn, ardp.Frame{Kind: ardp.KindAdmit, Body: token}); err != nil {
								t.Fatal(err)
							}
							ack := readRolloverFrame(t, holder, ardp.KindAccept, 0)
							status, credit, err := ardp.DecodeAcceptFrame(ack)
							if err != nil || status != 0 || credit != framing.Window {
								t.Fatal("refill did not acknowledge on the original side", status, credit, err)
							}
							refill := <-replenished
							if !refill.at.Equal(boundary) || refill.remaining == 0 || refill.remaining >= initial {
								t.Fatal("refill did not retain the original accounting position", refill)
							}
						}
					}
					if err := ardp.WriteFrame(holder.conn, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: chunk}); err != nil {
						t.Fatal(err)
					}
					data := readRolloverFrame(t, peer, ardp.KindBytes, 1).Body
					delivered += len(data)
					_, _ = digest.Write(data)
				}
				want := sha256.Sum256(bytes.Repeat(chunk, test.chunks))
				if delivered != len(chunk)*test.chunks || !bytes.Equal(digest.Sum(nil), want[:]) {
					t.Fatalf("JOIN changed the payload: %d bytes, SHA-256 %x", delivered, digest.Sum(nil))
				}
				for _, direction := range [][2]*joinBoundsPeer{{holder, peer}, {peer, holder}} {
					if err := ardp.WriteFrame(direction[0].conn, ardp.Frame{Kind: ardp.KindEOF, Lane: 1}); err != nil {
						t.Fatal(err)
					}
					readRolloverFrame(t, direction[1], ardp.KindEOF, 1)
				}
				if err := ardp.WriteFrame(holder.conn, ardp.Frame{Kind: ardp.KindClose, Lane: 1, Body: []byte{0}}); err != nil {
					t.Fatal(err)
				}
				for _, original := range []*joinBoundsPeer{holder, peer} {
					if terminal := readRolloverFrame(t, original, ardp.KindClose, 1); !bytes.Equal(terminal.Body, []byte{0}) {
						t.Fatal("JOIN lost the clean terminal result", terminal.Body)
					}
				}
				for _, original := range []*joinBoundsPeer{holder, peer} {
					if err := original.wait(); err != nil {
						t.Fatal("original JOIN did not retire cleanly", err)
					}
				}
				if len(replenished) != 0 {
					t.Fatal("unexpected additional refill")
				}
				t.Logf("%d bytes, SHA-256 %x, crossed %s with refill=%t and clean original CLOSE", delivered, want, boundary, test.refill)
			})
		})
	}
}

func readRolloverFrame(t *testing.T, peer *joinBoundsPeer, kind uint8, lane uint32) ardp.Frame {
	t.Helper()
	frame, err := ardp.ReadFrame(peer.conn)
	if err != nil || frame.Kind != kind || frame.Lane != lane {
		t.Fatal("unexpected frame on original JOIN", frame.Kind, frame.Lane, err)
	}
	return frame
}
