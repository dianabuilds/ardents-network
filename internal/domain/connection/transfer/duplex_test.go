package transfer

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

type gateProbe struct{ calls int }

func (g *gateProbe) Context() context.Context                     { return context.Background() }
func (g *gateProbe) PrepareTerminalContext(context.Context) error { g.calls++; return nil }

func TestRequestEOFBeforeReply(t *testing.T) {
	var gate [2]gateProbe
	var s [2]*State
	for i := range s {
		x, err := NewManagedContinuous(1, 32768, 32768, &gate[i])
		if err != nil {
			t.Fatal(err)
		}
		s[i] = x
		defer x.Retire()
	}

	var early int
	move := func(i int) {
		t.Helper()
		a, b := s[i], s[1-i]
		rec, ticket, e := a.BeginRecordWrite(32768)
		if e != nil || ticket == nil {
			t.Fatal(i, e)
		}
		if rec.Terminal != nil && !b.InputClosed() {
			early++
		}
		var buf bytes.Buffer
		if e = ticket.WriteContinuous(t.Context(), &buf, rec); e != nil {
			t.Fatal(e)
		}
		if !b.InputClosed() && gate[i].calls != 0 {
			t.Fatal("early drain")
		}
		if e = a.FinishRecordWrite(ticket, nil); e != nil {
			t.Fatal(e)
		}
		in, e := wire.ReadContinuousStream(&buf)
		if e != nil {
			t.Fatal(e)
		}
		if e = b.AcceptRecord(wire.Record{Acknowledgement: in.Acknowledgement, Terminal: in.Terminal, Data: in.Data}); e != nil {
			t.Fatal(e)
		}
	}
	for i := range 2 {
		a, b := s[i], s[1-i]
		msg := bytes.Repeat([]byte{byte(1 + i)}, 32768)
		if a.Write(msg) != nil || a.CloseInput() != nil {
			t.Fatal("local input")
		}
		got := make([]byte, len(msg))
		for j := 0; j < 8 && !b.ReadReady(); j++ {
			move(i)
		}
		if n, e := b.Read(got); n != len(msg) || e != nil || !bytes.Equal(msg, got) {
			t.Fatal("payload", i, n, e)
		}
		for j := 0; j < 8 && !b.ReadReady(); j++ {
			move(i)
		}
		if n, e := b.Read(got); n != 0 || e != io.EOF {
			t.Fatal("missing EOF", i, n, e)
		}
	}
	for range 8 {
		for i, p := range s {
			if p.RecordWritePending() {
				move(i)
			}
		}
	}
	if early != 1 || gate[0].calls != 1 || gate[1].calls != 1 || !s[0].DeliveryComplete() || !s[1].DeliveryComplete() {
		t.Fatal(early, gate)
	}
}

// Each side prepares its EOF before receiving the other one. The writer
// must use the immutable decision even if input advances during the write.
func TestCrossedEOFUsesReceiptToArmLine(t *testing.T) {
	var states [2]*State
	var gates [2]gateProbe
	var records [2]wire.Record
	var tickets [2]*RecordWrite
	for i := range states {
		s, err := NewManagedContinuous(1, 64, 64, &gates[i])
		if err != nil {
			t.Fatal(err)
		}
		defer s.Retire()
		states[i] = s
		if s.CanReplace() || s.CheckReplacement(2, wire.Continuity{}) == nil {
			t.Fatal("reused physical permission")
		}
		if err = s.CloseInput(); err != nil {
			t.Fatal(err)
		}
		records[i], tickets[i], err = s.BeginRecordWrite(64)
		if err != nil || records[i].Terminal == nil {
			t.Fatal(err)
		}
	}
	for i, s := range states {
		var buf bytes.Buffer
		if err := tickets[i].WriteContinuous(t.Context(), &buf, records[i]); err != nil {
			t.Fatal(err)
		}
		if err := s.FinishRecordWrite(tickets[i], nil); err != nil {
			t.Fatal(err)
		}
		if err := states[1-i].AcceptRecord(records[i]); err != nil {
			t.Fatal(err)
		}
		if gates[i].calls != 0 {
			t.Fatal("premature phase change")
		}
	}
	for i, s := range states {
		rec, ticket, err := s.BeginRecordWrite(64)
		if err != nil || rec.Acknowledgement == nil || !rec.Acknowledgement.Terminal {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if i == 0 {
			rec.Acknowledgement.Offset++
			if ticket.WriteContinuous(t.Context(), &buf, rec) == nil || gates[i].calls != 0 || buf.Len() != 0 || s.FinishRecordWrite(ticket, nil) == nil {
				t.Fatal("changed acknowledgement authorized transition")
			}
			continue
		}
		if err = ticket.WriteContinuous(t.Context(), &buf, rec); err != nil || gates[i].calls != 1 || buf.Len() == 0 {
			t.Fatal("missed receipt", err)
		}
		if err = s.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestManagedLineRefusesMissingOrSuccessorBinding(t *testing.T) {
	if _, err := NewManagedContinuous(1, 64, 64, nil); err == nil {
		t.Fatal("nil barrier")
	}
	if _, err := NewManagedContinuous(2, 64, 64, new(gateProbe)); err == nil {
		t.Fatal("successor")
	}
}
