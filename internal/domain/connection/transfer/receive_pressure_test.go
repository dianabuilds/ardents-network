package transfer

import (
	"bytes"
	"io"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func BenchmarkReceivePressure(b *testing.B) {
	const block = wire.MaximumContinuousDataBytes
	for _, profile := range []struct {
		name          string
		initial, step int
	}{
		{"Free", 0, block},
		{"Single", logicalQueueLimit, block},
		{"Partial", logicalQueueLimit + block, block / 4},
		{"Expanded", logicalQueueLimit + expandedReplayBytes, block},
	} {
		b.Run(profile.name, func(b *testing.B) {
			flow, err := NewContinuous(1, 1, ^uint64(0))
			if err != nil {
				b.Fatal(err)
			}
			defer flow.Retire()
			payload := make([]byte, block)
			dst := make([]byte, profile.step)
			var offset uint64
			accept := func(size int) {
				err := flow.receive.accept(wire.Data{AttachmentGeneration: 1, Offset: offset, Payload: payload[:size]})
				if err != nil && err != ErrBackpressure {
					b.Fatal(err)
				}
				offset += uint64(size)
			}
			for remaining := profile.initial; remaining > 0; remaining -= block {
				accept(min(block, remaining))
			}
			b.SetBytes(int64(profile.step))
			b.ReportAllocs()
			for b.Loop() {
				accept(profile.step)
				if n, err := flow.receive.read(dst); n != profile.step || err != nil {
					b.Fatal(n, err)
				}
			}
			if flow.ReceiveDeferred() != max(0, profile.initial-logicalQueueLimit) {
				b.Fatal("deferred range drifted")
			}
		})
	}
}

func TestReceiveReusesDeferredRecord(t *testing.T) {
	const block = wire.MaximumContinuousDataBytes
	s, err := NewContinuous(1, 1, ^uint64(0))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Retire()
	body := make([]byte, block)
	for offset := 0; offset < logicalQueueLimit; offset += block {
		if err := s.receive.accept(wire.Data{AttachmentGeneration: 1, Offset: uint64(offset), Payload: body[:min(block, logicalQueueLimit-offset)]}); err != nil {
			t.Fatal(err)
		}
	}
	if cap(s.receive.pending) != 0 {
		t.Fatal("allocated before deferral")
	}
	if allocs := testing.AllocsPerRun(100, func() {
		if err := s.receive.accept(wire.Data{AttachmentGeneration: 1, Offset: s.receive.next, Payload: body}); err != ErrBackpressure {
			t.Fatal(err)
		}
		if n, err := s.receive.read(body); n != block || err != nil {
			t.Fatal(n, err)
		}
	}); allocs != 0 {
		t.Fatal("allocations per repeated deferral", allocs)
	}
}

// Keep a full queue and one deferred record while both rings wrap at
// different offsets. Every replay must acknowledge only the admitted prefix.
func TestPartialAdmissionAndReplayAcrossDeferredWrap(t *testing.T) {
	const block = wire.MaximumDataBytes
	const step = 4093
	const rounds = 512
	body := make([]byte, logicalQueueLimit+block+rounds*step)
	for i := range body {
		body[i] = byte(i*31 + i/251)
	}
	s, err := New(1, 1, uint64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Retire()
	accept := func(start int, payload []byte, want error) {
		t.Helper()
		if err := s.AcceptRecord(wire.Record{Data: &wire.Data{AttachmentGeneration: 1, Offset: uint64(start), Payload: payload}}); err != want {
			t.Fatal(start, err, want)
		}
	}
	for i := 0; i < logicalQueueLimit; i += block {
		accept(i, body[i:i+block], nil)
	}
	accept(logicalQueueLimit, body[logicalQueueLimit:logicalQueueLimit+block], ErrBackpressure)
	dst := make([]byte, block)
	for i := 0; i < rounds; i++ {
		start := i * step
		if n, err := s.Read(dst[:step]); err != nil || n != step || !bytes.Equal(dst[:n], body[start:start+step]) {
			t.Fatal(i, n, err)
		}
		next := logicalQueueLimit + start + step
		end := next + block
		accept(end-step, body[end-step:end], ErrBackpressure)
		repeat := body[next:end]
		bad := bytes.Clone(repeat)
		bad[block-1] ^= 1
		accept(next, bad, ErrIntegrity)
		accept(next, repeat, nil)
		record, ticket, err := s.BeginRecordWrite(block)
		if err != nil || ticket == nil || record.Acknowledgement == nil || record.Acknowledgement.Offset != uint64(next) || s.ReceiveDeferred() != block {
			t.Fatal("wrong replay acknowledgement", i, err)
		}
		if err := s.FinishRecordWrite(ticket, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AcceptRecord(wire.Record{Terminal: &wire.Terminal{AttachmentGeneration: 1, Offset: uint64(len(body))}}); err != nil {
		t.Fatal(err)
	}
	for at := rounds * step; at < len(body); at += block {
		if n, err := s.Read(dst); err != nil || n != block || !bytes.Equal(dst, body[at:at+block]) {
			t.Fatal(at, n, err)
		}
	}
	if n, err := s.Read(dst); n != 0 || err != io.EOF {
		t.Fatal(n, err)
	}
}

func TestDeferredStorageClearedOnAdmissionGrowthAndRelease(t *testing.T) {
	const block = wire.MaximumContinuousDataBytes
	for _, retire := range []bool{false, true} {
		s, err := NewContinuous(1, 1, 8<<20)
		if err != nil {
			t.Fatal(err)
		}
		body := bytes.Repeat([]byte{7}, block)
		accept := func(size int, want error) {
			t.Helper()
			if err := s.receive.accept(wire.Data{AttachmentGeneration: 1, Offset: s.receive.next + uint64(s.ReceiveDeferred()), Payload: body[:size]}); err != want {
				t.Fatal(err)
			}
		}
		for remaining := logicalQueueLimit; remaining > 0; remaining -= block {
			accept(min(block, remaining), nil)
		}
		accept(block, ErrBackpressure)
		old := s.receive.pending
		if n, err := s.Read(make([]byte, 123)); err != nil || n != 123 || bytes.Count(old, []byte{0}) != 123 {
			t.Fatal("admitted bytes retained", n, err)
		}
		accept(block, ErrBackpressure)
		if !bytes.Equal(old, make([]byte, len(old))) {
			t.Fatal("growth left bytes behind")
		}
		for s.ReceiveDeferred() < ReceiveReadAhead(true, block) {
			accept(min(block, ReceiveReadAhead(true, block)-s.ReceiveDeferred()), ErrBackpressure)
			if len(s.receive.pending) > ReceiveReadAhead(s.ReceiveDeferred() > ReceiveReadAhead(false, block), block) {
				t.Fatal("capacity exceeds window")
			}
		}
		held := s.receive.pending
		if retire {
			s.Retire()
		} else {
			s.DropReceivePending()
		}
		if s.receive.pending != nil || s.ReceiveDeferred() != 0 || !bytes.Equal(held, make([]byte, len(held))) {
			t.Fatal("deferred storage survived release", retire)
		}
	}
}
