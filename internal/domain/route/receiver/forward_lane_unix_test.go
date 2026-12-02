//go:build linux || darwin

package receiver

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
)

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
