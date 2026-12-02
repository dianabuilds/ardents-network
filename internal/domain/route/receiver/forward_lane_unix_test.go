//go:build linux || darwin

package receiver

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

func TestRelayLanesPropagatesPeerRefusal(t *testing.T) {
	for _, tc := range []struct {
		name            string
		upstreamRefuses bool
		afterEOF        bool
	}{
		{name: "downstream"},
		{name: "downstream after forward EOF", afterEOF: true},
		{name: "upstream cancels open handler", upstreamRefuses: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				end := time.Now().Add(time.Minute)
				sourceConn, upstream := net.Pipe()
				targetConn, downstream := net.Pipe()
				targetParent := framing.PrepareNodeCarrier(t.Context(), targetConn, end, nil, false, framing.NewBudget(1<<20), framing.Handlers{})
				targetParent.Start()
				result := make(chan error, 2)
				open := func(ctx context.Context, source *framing.Lane, body []byte) error {
					target, err := targetParent.Open(ctx, ctx, append(body, byte(ardp.OrdinaryChild)))
					if err == nil {
						defer target.FinishDiscardInput()
						err = relayLanes(ctx, source, target)
					}
					result <- err
					return err
				}
				sourceParent := framing.Prepare(t.Context(), sourceConn, end, 1<<20, nil, false, framing.NewBudget(1<<20), framing.Handlers{Open: open})
				sourceParent.Start()
				defer func() {
					_ = upstream.Close()
					_ = downstream.Close()
					_ = sourceParent.Close()
					_ = targetParent.Close()
				}()

				body := ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: uint8(ardp.PurposeDataJoin), Deadline: end}, false)
				for _, id := range []uint32{1, 3} {
					sendRelayFrame(t, upstream, id, ardp.KindOpen, body)
					wantRelayFrame(t, downstream, id, ardp.KindOpen, append(body, byte(ardp.OrdinaryChild)))
				}
				synctest.Wait() // Both sibling relays are copying before either peer retires.
				if tc.afterEOF {
					sendRelayFrame(t, upstream, 1, ardp.KindEOF, nil)
					wantRelayFrame(t, downstream, 1, ardp.KindEOF, nil)
					synctest.Wait() // One copier has returned successfully.
				}
				refusing, live := downstream, upstream
				if tc.upstreamRefuses {
					refusing, live = upstream, downstream
				}
				sendRelayFrame(t, refusing, 1, ardp.KindClose, []byte{1})
				wantRelayFrame(t, live, 1, ardp.KindClose, []byte{1})
				if err := <-result; err == nil || !strings.Contains(err.Error(), "route peer refused lane") {
					t.Fatalf("relay lost the peer refusal: %v", err)
				}

				// The already open sibling can still half-close, carry reverse
				// data, and finish with a clean terminal on both shared parents.
				sendRelayFrame(t, upstream, 3, ardp.KindEOF, nil)
				wantRelayFrame(t, downstream, 3, ardp.KindEOF, nil)
				sendRelayFrame(t, downstream, 3, ardp.KindBytes, []byte("reply"))
				wantRelayFrame(t, upstream, 3, ardp.KindBytes, []byte("reply"))
				sendRelayFrame(t, downstream, 3, ardp.KindEOF, nil)
				wantRelayFrame(t, upstream, 3, ardp.KindEOF, nil)
				wantRelayFrame(t, downstream, 3, ardp.KindClose, []byte{0})
				wantRelayFrame(t, upstream, 3, ardp.KindClose, []byte{0})
				if err := <-result; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func sendRelayFrame(t *testing.T, peer net.Conn, id uint32, kind uint8, body []byte) {
	t.Helper()
	if err := ardp.WriteFrame(peer, ardp.Frame{Kind: kind, Lane: id, Body: body}); err != nil {
		t.Fatal(err)
	}
}

func wantRelayFrame(t *testing.T, peer net.Conn, id uint32, kind uint8, body []byte) {
	t.Helper()
	f, err := ardp.ReadFrame(peer)
	if err != nil || f.Kind != kind || f.Lane != id || !bytes.Equal(f.Body, body) {
		t.Fatalf("got %+v (%v), want kind %d lane %d body %x", f, err, kind, id, body)
	}
}

func TestForwardLaneFitsDestinationFrames(t *testing.T) {
	local, peer := net.Pipe()
	end := time.Now().Add(5 * time.Second)
	if err := peer.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	session, lane, err := framing.PrepareJoined(t.Context(), local, end, 1<<20, nil, framing.NewBudget(1<<20))
	if err != nil {
		t.Fatal(err)
	}
	session.Start()
	t.Cleanup(func() { _ = peer.Close(); _ = session.Close() })

	width := ardp.MaximumBodySize - ardp.HeaderSize
	body := make([]byte, 5*width)
	for i := range body {
		body[i] = byte(i % 251)
	}
	done := make(chan error, 1)
	go func() { done <- forwardLane(lane, io.LimitReader(bytes.NewReader(body), int64(len(body)))) }()
	firstPart := int(framing.Window) - 4*width
	offset := 0
	for i, size := range []int{width, width, width, width, firstPart, width - firstPart} {
		frame, err := ardp.ReadFrame(peer)
		if err != nil || frame.Kind != ardp.KindBytes || !bytes.Equal(frame.Body, body[offset:offset+size]) {
			t.Fatalf("frame %d has kind %d and %d bytes, want %d exact bytes: %v", i, frame.Kind, len(frame.Body), size, err)
		}
		offset += size
		if offset == int(framing.Window) {
			credit := binary.BigEndian.AppendUint32(nil, uint32(width-firstPart))
			if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindCredit, Lane: frame.Lane, Body: credit}); err != nil {
				t.Fatal(err)
			}
		}
	}
	frame, err := ardp.ReadFrame(peer)
	if err != nil || frame.Kind != ardp.KindEOF {
		t.Fatalf("expected directional EOF, got kind %d: %v", frame.Kind, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
