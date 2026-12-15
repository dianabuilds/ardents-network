package transfer

import (
	"bytes"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestTerminalWaitsForOriginalDataWriter(t *testing.T) {
	s, err := NewContinuous(1, 100, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Retire()
	if err = s.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	_, data, err := s.BeginRecordWrite(1)
	if err != nil || data == nil {
		t.Fatal("missing data", err)
	}
	if err = s.CloseInput(); err != nil {
		t.Fatal(err)
	}
	if err = s.AcceptRecord(wire.Record{Acknowledgement: &wire.Acknowledgement{AttachmentGeneration: 1, Offset: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, ticket, err := s.BeginRecordWrite(1); err == nil || ticket != nil {
		t.Fatal("terminal overtook an acknowledged write still in flight")
	}
	if err = s.FinishRecordWrite(data, nil); err != nil {
		t.Fatal(err)
	}
	record, ticket, err := s.BeginRecordWrite(1)
	if err != nil || ticket == nil || record.Terminal == nil {
		t.Fatal("terminal blocked after joining data", err)
	}
	if err = s.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
}

func TestDataDrainDoesNotRequireFinalBatchedAcknowledgement(t *testing.T) {
	s, err := NewContinuous(1, 100, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Retire()
	if s.DataDrained() {
		t.Fatal("open input")
	}
	if err = s.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err = s.CloseInput(); err != nil {
		t.Fatal(err)
	}
	if s.DataDrained() {
		t.Fatal("unsent data")
	}
	_, ticket, err := s.BeginRecordWrite(1)
	if err != nil || ticket == nil || s.DataDrained() {
		t.Fatal("in flight", err)
	}
	if err = s.FinishRecordWrite(ticket, nil); err != nil {
		t.Fatal(err)
	}
	if !s.DataDrained() || s.ReplayOffsets().SendBase != 0 || s.DeliveryComplete() {
		t.Fatal("drain changed settlement")
	}
	record, terminal, err := s.BeginRecordWrite(1)
	if err != nil || terminal == nil || record.Terminal == nil {
		t.Fatal("terminal waits for final ACK", err)
	}
	if err = s.FinishRecordWrite(terminal, nil); err != nil {
		t.Fatal(err)
	}
	if s.DeliveryComplete() {
		t.Fatal("settled without peer")
	}
}

type terminalProbe struct{ calls int }

func (p *terminalProbe) PrepareTerminal() error { p.calls++; return ErrIntegrity }

func TestTerminalRefusalDoesNotWriteOrRetry(t *testing.T) {
	for _, change := range []bool{false, true} {
		s, err := NewContinuous(1, 100, 100)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Retire()
		if err = s.CloseInput(); err != nil {
			t.Fatal(err)
		}
		rec, ticket, err := s.BeginRecordWrite(1)
		if err != nil || rec.Terminal == nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		probe := new(terminalProbe)
		if change {
			rec.Terminal.Offset++
		}
		if ticket.WriteContinuous(&out, rec, probe) == nil || ticket.WriteContinuous(&out, rec, nil) == nil || out.Len() != 0 || (change && probe.calls != 0) || (!change && probe.calls != 1) {
			t.Fatal("unbound terminal", change, probe.calls)
		}
	}
}
