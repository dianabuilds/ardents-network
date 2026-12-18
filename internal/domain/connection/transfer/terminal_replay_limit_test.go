package transfer

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

// Capture the actual windows as well as the ACK, cursor and control state.
// A refused record must not copy even the part before the final offset.
func unchangedTransfer(t *testing.T, s *State) func() {
	t.Helper()
	state, send, receive, terminal := *s, *s.send, *s.receive, *s.terminal
	send.data = bytes.Clone(send.data)
	receive.data = bytes.Clone(receive.data)
	receive.pending = bytes.Clone(receive.pending)
	return func() {
		t.Helper()
		if *s != state || *s.terminal != terminal || !reflect.DeepEqual(*s.send, send) || !reflect.DeepEqual(*s.receive, receive) {
			t.Errorf("refusal changed state: generation=%d offsets=%+v deferred=%d", s.Generation(), s.ReplayOffsets(), s.ReceiveDeferred())
		}
	}
}

func terminalLoss(t *testing.T, admitted int) (*State, *State, []byte) {
	t.Helper()
	sender, receiver, body := deferredTerminalPair(t)
	prefix := make([]byte, admitted)
	if n, err := receiver.Read(prefix); n != admitted || err != nil || !bytes.Equal(prefix, body[:admitted]) {
		t.Fatal("partial admission", n, err)
	}
	receiver.DropReceivePending()
	if receiver.ReplayOffsets().ReceiveNext != uint64(logicalQueueLimit+admitted) || receiver.ReceiveDeferred() != 0 {
		t.Fatal("wrong retained prefix")
	}
	return sender, receiver, body
}

func TestContinuityPreservesDeferredTerminalOffset(t *testing.T) {
	for _, admitted := range []int{0, 8191} {
		for _, end := range []uint64{finalOffset - 1, finalOffset + 1} {
			t.Run(fmt.Sprintf("admitted=%d/end=%d", admitted, end), func(t *testing.T) {
				sender, s, _ := terminalLoss(t, admitted)
				peer := replacementOffsets(sender, wire.RolePublisher)
				peer.SendEnd = end
				now := time.Now()
				episode, err := NewRecoveryEpisode(1, now, now.Add(time.Minute))
				if err != nil {
					t.Fatal(err)
				}
				ticket, err := episode.Begin(1, now)
				if err != nil {
					t.Fatal(err)
				}
				verify := unchangedTransfer(t, s)
				if err := s.CheckReplacement(2, peer); !errors.Is(err, ErrIntegrity) {
					t.Error("preflight accepted changed final offset", err)
				}
				if candidate, err := s.PrepareReplacement(2, peer); candidate != nil || !errors.Is(err, ErrIntegrity) {
					t.Error("prepared changed final offset", err)
				}
				if err := s.InstallReplacement(episode, ticket, peer, nil); !errors.Is(err, ErrIntegrity) || !episode.Owns(ticket) {
					t.Error("installation did not preserve original ticket", err)
				}
				verify()
			})
		}
	}
}

func TestReplayCannotDeliverPastDeferredTerminal(t *testing.T) {
	for _, admitted := range []int{0, 8191} {
		for _, full := range []bool{false, true} {
			t.Run(fmt.Sprintf("admitted=%d/full=%t", admitted, full), func(t *testing.T) {
				sender, s, body := terminalLoss(t, admitted)
				installAfterLoss(t, s, sender)
				at := logicalQueueLimit + admitted
				drain := func() {
					t.Helper()
					buf := make([]byte, logicalQueueLimit)
					if n, err := s.Read(buf); n != len(buf) || err != nil || !bytes.Equal(buf, body[admitted:at]) {
						t.Fatal("retained bytes changed", n, err)
					}
				}
				if !full {
					drain()
				}
				// Start inside retained history, repeat the exact missing
				// suffix, then cross the original Terminal by a single byte.
				bad := wire.Data{AttachmentGeneration: 2, Offset: uint64(at - 1), Payload: append(bytes.Clone(body[at-1:]), 0xff)}
				verify := unchangedTransfer(t, s)
				if err := s.AcceptRecord(wire.Record{Data: &bad}); !errors.Is(err, ErrIntegrity) {
					t.Error("accepted oversized replay", err)
				}
				verify()
				if full {
					drain()
				}
				buf := make([]byte, finalOffset-at+1)
				if n, err := s.Read(buf); n != 0 || err != nil {
					t.Fatalf("rejected replay exposed %d bytes (expected suffix %d), err=%v", n, len(buf)-1, err)
				}
				replay := nextTransferRecord(t, sender)
				deliverTransferRecord(t, s, replay)
				verify = unchangedTransfer(t, s)
				extra := wire.Data{AttachmentGeneration: 2, Offset: finalOffset, Payload: []byte{0xff}}
				if err := s.AcceptRecord(wire.Record{Data: &extra}); !errors.Is(err, ErrIntegrity) {
					t.Error("accepted fresh byte before renewed Terminal", err)
				}
				verify()
				if n, err := s.Read(buf); n != len(buf)-1 || err != nil || !bytes.Equal(buf[:n], body[at:]) {
					t.Fatal("incorrect replay", n, err)
				}
				if n, err := s.Read(buf); n != 0 || err != nil {
					t.Fatal("early EOF or extra bytes", n, err)
				}
				deliverTransferRecord(t, s, nextTransferRecord(t, sender))
				if n, err := s.Read(buf); n != 0 || err != io.EOF {
					t.Fatal("missing EOF", n, err)
				}
			})
		}
	}
}
