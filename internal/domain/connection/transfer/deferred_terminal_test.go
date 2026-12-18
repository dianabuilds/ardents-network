package transfer

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

const deferredTail = 16 << 10
const finalOffset = logicalQueueLimit + deferredTail

func nextTransferRecord(t *testing.T, s *State) wire.Record {
	t.Helper()
	record, ticket, err := s.BeginRecordWrite(wire.MaximumContinuousDataBytes)
	if err != nil || ticket == nil {
		t.Fatal("expected writer turn", err)
	}
	if err := s.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	return record
}

func deliverTransferRecord(t *testing.T, s *State, record wire.Record) {
	t.Helper()
	if err := s.AcceptRecord(record); err != nil {
		t.Fatal(err)
	}
}

// Fill the unread ring through ordinary writes and cumulative ACKs. Only the
// final 16 KiB and the Terminal behind them are outside the retained prefix.
func deferredTerminalPair(t *testing.T) (sender, receiver *State, body []byte) {
	t.Helper()
	newPeer := func() *State {
		t.Helper()
		s, err := NewContinuous(1, 1<<20, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Retire)
		return s
	}
	sender, receiver = newPeer(), newPeer()
	body = make([]byte, finalOffset)
	for i := range body {
		body[i] = byte(i*31 + i/251)
	}
	for offset := 0; offset < finalOffset; offset += deferredTail {
		if err := sender.Write(body[offset : offset+deferredTail]); err != nil {
			t.Fatal(err)
		}
		record := nextTransferRecord(t, sender)
		if offset == logicalQueueLimit {
			if err := receiver.AcceptRecord(record); err != ErrBackpressure || receiver.ReceiveDeferred() != deferredTail {
				t.Fatal("tail was not deferred", err)
			}
			break
		}
		deliverTransferRecord(t, receiver, record)
		if receiver.RecordWritePending() {
			deliverTransferRecord(t, sender, nextTransferRecord(t, receiver))
		}
	}
	if err := sender.CloseInput(); err != nil {
		t.Fatal(err)
	}
	deliverTransferRecord(t, receiver, nextTransferRecord(t, sender))
	if !receiver.terminal.remoteTerminalCurrent || sender.ReplayOffsets().SendBase != logicalQueueLimit {
		t.Fatal("missing current Terminal or acknowledged ring")
	}
	return sender, receiver, body
}

func replacementOffsets(s *State, role wire.Role) wire.Continuity {
	o := s.ReplayOffsets()
	return wire.Continuity{Role: role, AttachmentGeneration: 2, SendBase: o.SendBase, SendEnd: o.SendEnd, ReceiveNext: o.ReceiveNext}
}

func installAfterLoss(t *testing.T, reader, publisher *State) {
	t.Helper()
	request := replacementOffsets(reader, wire.RoleInitiator)
	response := replacementOffsets(publisher, wire.RolePublisher)
	rErr, pErr := reader.CheckReplacement(2, response), publisher.CheckReplacement(2, request)
	if rErr != nil || pErr != nil {
		t.Fatalf("Continuity: reader %+v: %v, publisher %+v: %v", reader.ReplayOffsets(), rErr, publisher.ReplayOffsets(), pErr)
	}
	now := time.Now()
	episode := func() *RecoveryEpisode {
		t.Helper()
		e, err := NewRecoveryEpisode(1, now, now.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	r, p := episode(), episode()
	rt, err := r.Begin(1, now)
	if err != nil {
		t.Fatal(err)
	}
	pt, err := p.BeginOffered(1, 2, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.InstallReplacement(r, rt, response, nil); err != nil {
		t.Fatal(err)
	}
	ack := nextTransferRecord(t, reader).Acknowledgement
	if err := publisher.InstallReplacement(p, pt, request, ack); err != nil {
		t.Fatal(err)
	}
	deliverTransferRecord(t, reader, nextTransferRecord(t, publisher))
}

func TestDeferredTerminalRecovery(t *testing.T) {
	for _, role := range []string{"reader", "publisher"} {
		for _, admitted := range []int{0, 8191, deferredTail} {
			t.Run(fmt.Sprintf("%s/%d", role, admitted), func(t *testing.T) {
				sender, receiver, body := deferredTerminalPair(t)
				got := make([]byte, len(body))
				if n, err := receiver.Read(got[:admitted]); n != admitted || err != nil {
					t.Fatal(n, err)
				}
				// Deliver every available ACK before loss, including any
				// premature receipt. Check both sides of Continuity below.
				for i := 0; i < 2 && receiver.RecordWritePending(); i++ {
					deliverTransferRecord(t, sender, nextTransferRecord(t, receiver))
				}
				receiver.DropReceivePending()
				if role == "reader" {
					installAfterLoss(t, sender, receiver)
				} else {
					installAfterLoss(t, receiver, sender)
				}
				at := logicalQueueLimit + admitted
				if sender.ReplayOffsets().SendBase != uint64(at) || receiver.ReplayOffsets().ReceiveNext != uint64(at) {
					t.Fatal("replacement changed the retained prefix")
				}
				if n, err := receiver.Read(got[admitted:at]); n != logicalQueueLimit || err != nil {
					t.Fatal("retained queue", n, err)
				}
				if at < len(body) {
					if n, err := receiver.Read(got[at:]); n != 0 || err != nil {
						t.Fatal("premature EOF", n, err)
					}
					replay := nextTransferRecord(t, sender)
					if d := replay.Data; d == nil || d.AttachmentGeneration != 2 || d.Offset != uint64(at) || !bytes.Equal(d.Payload, body[at:]) {
						t.Fatal("wrong replay suffix", at)
					}
					deliverTransferRecord(t, receiver, replay)
					if n, err := receiver.Read(got[at:]); n != len(body)-at || err != nil {
						t.Fatal("replay", n, err)
					}
				}
				end := nextTransferRecord(t, sender)
				if end.Terminal == nil || *end.Terminal != (wire.Terminal{AttachmentGeneration: 2, Offset: finalOffset}) {
					t.Fatal("wrong renewed Terminal")
				}
				deliverTransferRecord(t, receiver, end)
				if n, err := receiver.Read(got[:1]); n != 0 || err != io.EOF || !bytes.Equal(got, body) {
					t.Fatal("ordered bytes and EOF", n, err)
				}
				if err := receiver.CloseInput(); err != nil {
					t.Fatal(err)
				}
				for range 6 {
					for _, pair := range [][2]*State{{receiver, sender}, {sender, receiver}} {
						if pair[0].RecordWritePending() {
							deliverTransferRecord(t, pair[1], nextTransferRecord(t, pair[0]))
						}
					}
				}
				if !sender.DeliveryComplete() || !receiver.DeliveryComplete() {
					t.Fatal("current controls incomplete")
				}
				t.Logf("replayed %d bytes, Terminal %d", len(body)-at, end.Terminal.Offset)
			})
		}
	}
}

func TestShortenedTerminalKeepsState(t *testing.T) {
	sender, receiver, _ := deferredTerminalPair(t)
	receiver.DropReceivePending()
	installAfterLoss(t, sender, receiver)
	if n, err := receiver.Read(make([]byte, logicalQueueLimit)); n != logicalQueueLimit || err != nil {
		t.Fatal(n, err)
	}
	for _, generation := range []uint64{1, 2} {
		before := *receiver.terminal
		err := receiver.AcceptRecord(wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: generation, Offset: logicalQueueLimit}})
		if !errors.Is(err, ErrIntegrity) || *receiver.terminal != before || receiver.receive.peerClosed || receiver.receive.peerOffset != 0 || receiver.ReadReady() {
			t.Errorf("generation %d: rejected Terminal changed state: %v", generation, err)
		}
		if n, err := receiver.Read(make([]byte, 1)); n != 0 || err != nil {
			t.Errorf("early EOF: %d %v", n, err)
		}
	}
}

func requireIdleReceipt(t *testing.T, s *State) {
	t.Helper()
	before, terminal := *s, *s.terminal
	pending := s.RecordWritePending()
	record, ticket, err := s.BeginRecordWrite(wire.MaximumContinuousDataBytes)
	if pending || ticket != nil || err != nil || record != (wire.Record{}) || before != *s || terminal != *s.terminal {
		t.Fatalf("ineligible receipt: pending=%t ticket=%t err=%v", pending, ticket != nil, err)
	}
}

func TestReceiptGuardsWriterWakeupAndSelection(t *testing.T) {
	sender, s, _ := deferredTerminalPair(t)
	requireIdleReceipt(t, s)
	confirmation := wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1, Offset: finalOffset, Terminal: true, TerminalConfirmation: true}}
	before := *s.terminal
	if err := s.AcceptRecord(confirmation); err != ErrIntegrity || *s.terminal != before {
		t.Fatal("confirmation without receipt", err)
	}

	// A receipt waiting for the last byte cannot suppress reverse Data,
	// directional close, or the confirmation of our own Terminal.
	if err := s.Write([]byte("reply")); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseInput(); err != nil {
		t.Fatal(err)
	}
	deliverTransferRecord(t, sender, nextTransferRecord(t, s))
	deliverTransferRecord(t, sender, nextTransferRecord(t, s))
	for range 2 {
		deliverTransferRecord(t, s, nextTransferRecord(t, sender))
	}
	reverse := nextTransferRecord(t, s)
	if a := reverse.Acknowledgement; a == nil || !a.TerminalConfirmation || a.Offset != 5 {
		t.Fatal("missing reverse confirmation")
	}
	deliverTransferRecord(t, sender, reverse)
	requireIdleReceipt(t, s)
	if n, err := s.Read(make([]byte, deferredTail-1)); n != deferredTail-1 || err != nil {
		t.Fatal(n, err)
	}
	requireIdleReceipt(t, s)
	if n, err := s.Read(make([]byte, 1)); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	for _, terminal := range []bool{false, true} {
		if !s.RecordWritePending() {
			t.Fatal("last admission lost a writer turn", terminal)
		}
		record, ticket, err := s.BeginRecordWrite(wire.MaximumContinuousDataBytes)
		want := wire.Acknowledgement{AttachmentGeneration: 1, Offset: finalOffset, Terminal: terminal}
		if err != nil || ticket == nil || record.Acknowledgement == nil || *record.Acknowledgement != want {
			t.Fatal("wrong final ACK", terminal, err)
		}
		snapshot := *s.terminal
		copied := *ticket
		if s.FinishRecordWrite(&copied, nil) != ErrIntegrity || sender.FinishRecordWrite(ticket, nil) != ErrIntegrity || snapshot != *s.terminal {
			t.Fatal("copied or foreign write took effect")
		}
		if err := s.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
		snapshot = *s.terminal
		if s.FinishRecordWrite(ticket, nil) != ErrIntegrity || snapshot != *s.terminal {
			t.Fatal("reused write took effect")
		}
		deliverTransferRecord(t, sender, record)
	}
	requireIdleReceipt(t, s)
}

func TestReplacementCursorNeverCrossesRetainedReceiveNext(t *testing.T) {
	sender, s, _ := deferredTerminalPair(t)
	s.DropReceivePending()
	requireIdleReceipt(t, s)
	peer := replacementOffsets(sender, wire.RoleInitiator)
	peer.SendBase = s.ReplayOffsets().ReceiveNext + 1
	before, terminal, offsets := *s, *s.terminal, s.ReplayOffsets()
	if !errors.Is(s.CheckReplacement(2, peer), ErrIntegrity) {
		t.Fatal("preflight accepted a gap")
	}
	if next, err := s.PrepareReplacement(2, peer); next != nil || !errors.Is(err, ErrIntegrity) {
		t.Fatal("prepared a gap", err)
	}
	if *s != before || *s.terminal != terminal || offsets != s.ReplayOffsets() || s.Generation() != 1 {
		t.Fatal("refusal changed state")
	}
}

// Check each guard independently. A drop can clear the deferred range
// without advancing the cursor. A nonempty range must veto even a matching
// cursor presented by the caller.
func TestReceiptRequiresTheWholeRetainedPrefix(t *testing.T) {
	x := preparedTerminals(t)
	ticket, err := x.beginWrite(7, 9, 0)
	if err != nil {
		t.Fatal(err)
	}
	finishControl(t, x, ticket)
	before := *x
	for _, c := range []struct {
		next    uint64
		pending int
	}{{8, 0}, {9, 1}} {
		if ticket, err := x.beginWrite(7, c.next, c.pending); err != nil || ticket != nil || *x != before {
			t.Fatal("receipt changed control state", c, err)
		}
	}
}
