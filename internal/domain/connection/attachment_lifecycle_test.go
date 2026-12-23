package connection

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// Four occupied receive expansions, an interrupted stream and a live
// follower. A queued request and an assigned but unused grant are both
// revocable. An installed ring remains charged with its original bytes.
func TestAttachmentReceiveHandoff(t *testing.T) {
	for _, tc := range []struct {
		name            string
		assigned, final bool
	}{{"queued-loss", false, false}, {"granted-loss", true, false}, {"queued-stop", false, true}, {"granted-stop", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			owner := new(LimitedOwner)
			payload := bytes.Repeat([]byte{37}, 262144)
			demand := func() *limitedStream {
				s := startLimited(t, owner, wire.RoleInitiator)
				fillLimited(t, s, payload)
				readLimited(t, s, payload[:1])
				return s
			}
			held := []*limitedStream{demand(), demand(), demand(), demand()}
			old, live := demand(), demand()
			checkLimitedMemory(t, 6, 0, 4)
			if old.receive.request == nil || live.receive.request == nil || old.receive.used || live.receive.used {
				t.Fatal("expected two queued requests")
			}
			ticket, err := old.BeginRecord(1)
			limitedOK(t, err)
			t.Cleanup(func() { old.abandonRecord(ticket) })
			if tc.assigned {
				if !held[0].Retire() || !old.receive.request.granted {
					t.Fatal("missing first assignment")
				}
			}
			if tc.final {
				old.seal(context.Canceled)
			} else {
				limitedOK(t, old.Detach(1))
			}
			if !tc.assigned && !held[0].Retire() {
				t.Fatal("first holder not released")
			}
			if old.receive.request != nil || !live.receive.request.granted {
				t.Fatal("inactive generation kept expansion ahead of a live stream")
			}
			w, _, err := live.admitStep(t.Context(), 1)
			limitedOK(t, err)
			if w == nil {
				t.Fatal("missing expanded report")
			}
			expectPair(t, w, 1, 262144, 4194305)
			limitedOK(t, live.Finish(w, nil))
			if old.offsets().ReceiveNext != 262144 {
				t.Fatal("unread bytes changed")
			}
			checkLimitedMemory(t, 5, 0, 4)
			if tc.final {
				if old.Retire() {
					t.Fatal("returned base while read was outstanding")
				}
				old.abandonRecord(ticket)
			} else {
				limitedRefusal(t, old.EndRecord(ticket, limitedBytes(1, 262144, []byte{71}), nil))
				proposal, _, err := old.BeginReplacement(0)
				limitedOK(t, err)
				peer := wire.Continuity{Role: wire.RolePublisher, AttachmentGeneration: 2, SendEnd: 262144}
				limitedOK(t, old.installReplacementAck(proposal, peer, nil))
				report := nextLimited(t, old, 2)
				expectPair(t, report, 2, 262144, 262145)
				limitedOK(t, old.Finish(report, nil))
				limitedOK(t, receiveLimited(t, old, 2, limitedPair(2, 0, 262144)))
				if old.receive.request == nil || old.receive.request.granted {
					t.Fatal("confirmed reader did not rejoin behind the live holder")
				}
				readLimited(t, old, payload[1:])
			}
			for _, s := range append(held[1:], old, live) {
				if !s.Retire() {
					t.Fatal("joined stream did not retire")
				}
			}
			checkLimitedMemory(t, 0, 0, 0)
		})
	}
}

func TestAttachmentEpisodeLoss(t *testing.T) {
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		t.Run(roleName(role), func(t *testing.T) {
			s := startLimited(t, new(LimitedOwner), role)
			lose := func(g uint64, cause error) {
				ticket, err := s.BeginRecord(g)
				limitedOK(t, err)
				if !errors.Is(s.EndRecord(ticket, transfer.LimitedRecord{}, cause), cause) {
					t.Fatal("lost physical result")
				}
			}
			lose(1, io.ErrUnexpectedEOF)
			offered := uint64(0)
			peer := wire.Continuity{Role: wire.RolePublisher, AttachmentGeneration: 2}
			var ack *wire.Acknowledgement
			if role == wire.RolePublisher {
				offered = 2
				peer.Role = wire.RoleInitiator
				ack = &wire.Acknowledgement{AttachmentGeneration: 2, Limit: 262144}
			}
			p, _, err := s.BeginReplacement(offered)
			limitedOK(t, err)
			limitedOK(t, s.installReplacementAck(p, peer, ack))
			if role == wire.RoleInitiator {
				if s.lossCause() != io.ErrUnexpectedEOF {
					t.Fatal("lost cause before confirmation")
				}
				limitedOK(t, s.Finish(nextLimited(t, s, 2), nil))
				limitedOK(t, receiveLimited(t, s, 2, limitedPair(2, 0, 262144)))
			}
			lose(2, io.ErrShortWrite)
			if s.lossCause() != io.ErrShortWrite {
				t.Fatalf("second episode inherited %v", s.lossCause())
			}
			limitedOK(t, s.ensureRecovery(2, io.ErrClosedPipe))
			if s.lossCause() != io.ErrShortWrite {
				t.Fatal("second actor replaced first loss")
			}
			if !s.Retire() {
				t.Fatal("residual ownership")
			}
		})
	}
}
