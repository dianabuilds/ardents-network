//go:build connection_limits

package connection

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func limitedOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func limitedRefusal(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, transfer.ErrIntegrity) {
		t.Fatalf("expected integrity refusal, got %v", err)
	}
}

func openLimited(t *testing.T, owner *LimitedOwner, role wire.Role, bound uint64, continuous bool) *limitedStream {
	t.Helper()
	c, err := owner.Reserve()
	limitedOK(t, err)
	s, err := c.Install(role, bound, bound, continuous, time.Now().Add(time.Minute))
	limitedOK(t, err)
	if c.Cancel() {
		t.Fatal("reused claim")
	}
	_, err = c.Install(role, bound, bound, continuous, time.Now().Add(time.Minute))
	limitedRefusal(t, err)
	t.Cleanup(func() { s.Retire() })
	return s
}

func limitedPair(g, r, l uint64) transfer.LimitedRecord {
	return transfer.LimitedRecord{Report: &transfer.LimitReport{Generation: g, Retained: r, Limit: l}}
}
func limitedBytes(g, off uint64, p []byte) transfer.LimitedRecord {
	return transfer.LimitedRecord{Data: &wire.Data{AttachmentGeneration: g, Offset: off, Payload: p}}
}
func receiveLimited(t *testing.T, s *limitedStream, g uint64, r transfer.LimitedRecord) error {
	t.Helper()
	ticket, err := s.BeginRecord(g)
	limitedOK(t, err)
	return s.EndRecord(ticket, r, nil)
}

func nextLimited(t *testing.T, s *limitedStream, g uint64) *transfer.LimitedWrite {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	w, err := s.Admit(ctx, g)
	limitedOK(t, err)
	return w
}
func expectPair(t *testing.T, w *transfer.LimitedWrite, g, r, l uint64) {
	t.Helper()
	if w.Record.Report == nil || *w.Record.Report != *limitedPair(g, r, l).Report {
		t.Fatalf("expected (%d,%d,%d), got %+v", g, r, l, w.Record.Report)
	}
}
func startLimited(t *testing.T, o *LimitedOwner, role wire.Role) *limitedStream {
	t.Helper()
	s := openLimited(t, o, role, 1<<30, true)
	limitedRefusal(t, receiveLimited(t, s, 1, limitedBytes(1, 0, []byte{1})))
	w := nextLimited(t, s, 1)
	expectPair(t, w, 1, 0, 262144)
	limitedOK(t, s.Finish(w, nil))
	limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 0, 262144)))
	return s
}

func fillLimited(t *testing.T, s *limitedStream, p []byte) {
	t.Helper()
	for off := 0; off < len(p); off += 49152 {
		limitedOK(t, receiveLimited(t, s, 1, limitedBytes(1, uint64(off), p[off:min(len(p), off+49152)])))
	}
}
func readLimited(t *testing.T, s *limitedStream, p []byte) {
	t.Helper()
	for len(p) > 0 {
		dst := make([]byte, min(len(p), 49152))
		n, err := s.Read(t.Context(), dst)
		limitedOK(t, err)
		if n != len(dst) || !bytes.Equal(dst, p[:n]) {
			t.Fatal("wrong application prefix", n)
		}
		p = p[n:]
	}
}

func TestLimitedPublishedEnd(t *testing.T) {
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		s := startLimited(t, new(LimitedOwner), role)
		p := bytes.Repeat([]byte("abcd"), 65536)
		fillLimited(t, s, p[:245760])
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if n, err := s.Read(ctx, make([]byte, 10000)); n != 0 || !errors.Is(err, context.Canceled) {
			t.Fatal("cancelled read")
		}
		readLimited(t, s, p[:10000])
		limitedOK(t, receiveLimited(t, s, 1, limitedBytes(1, 245760, p[245760:])))
		extra := limitedBytes(1, 262144, []byte{9})
		limitedRefusal(t, receiveLimited(t, s, 1, extra))
		if w, err := s.Admit(ctx, 1); w != nil || !errors.Is(err, context.Canceled) {
			t.Fatal("published on cancellation")
		}
		limitedRefusal(t, receiveLimited(t, s, 1, extra))
		w := nextLimited(t, s, 1)
		expectPair(t, w, 1, 262144, 272144)
		limitedOK(t, receiveLimited(t, s, 1, extra))
		limitedRefusal(t, receiveLimited(t, s, 1, limitedBytes(1, 262143, []byte{'d', 8, 7})))
		limitedRefusal(t, receiveLimited(t, s, 1, limitedBytes(1, 262146, []byte{7})))
		limitedRefusal(t, receiveLimited(t, s, 1, limitedBytes(1, 0, p[:1])))
		limitedOK(t, receiveLimited(t, s, 1, limitedBytes(1, 262143, []byte{'d', 9, 7})))
		readLimited(t, s, p[10000:])
		readLimited(t, s, []byte{9, 7})
		expectPair(t, w, 1, 262144, 272144)
		limitedOK(t, s.Finish(w, nil))
		limitedRefusal(t, s.Finish(w, nil))
		w = nextLimited(t, s, 1)
		// Only the next admission exposes the expanded window after drain.
		expectPair(t, w, 1, 262146, 262146+(4<<20))
		limitedOK(t, s.Finish(w, nil))
	}
}

func TestLimitedOneWayProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
			peer := wire.RoleInitiator
			if role == peer {
				peer = wire.RolePublisher
			}
			a, b := startLimited(t, new(LimitedOwner), role), startLimited(t, new(LimitedOwner), peer)
			payload := bytes.Repeat([]byte{3}, 262144)
			for off := 0; off < len(payload); off += 49152 {
				chunk := payload[off:min(len(payload), off+49152)]
				limitedOK(t, a.Write(t.Context(), chunk))
				w := nextLimited(t, a, 1)
				limitedOK(t, receiveLimited(t, b, 1, w.Record))
				limitedOK(t, a.Finish(w, nil))
				if off == 196608 {
					readLimited(t, b, payload[:8191])
				}
			}
			w := nextLimited(t, b, 1)
			expectPair(t, w, 1, 262144, 270335)
			limitedOK(t, receiveLimited(t, a, 1, w.Record))
			limitedOK(t, b.Finish(w, nil))
			limitedOK(t, a.Write(t.Context(), payload[:49152]))
			w = nextLimited(t, a, 1)
			d := w.Record.Data
			if d == nil || d.Offset != 262144 || len(d.Payload) != 8191 {
				t.Fatal("first split")
			}
			limitedOK(t, receiveLimited(t, b, 1, w.Record))
			ack := nextLimited(t, b, 1)
			expectPair(t, ack, 1, 270335, 270335)
			limitedOK(t, receiveLimited(t, a, 1, ack.Record))
			limitedOK(t, b.Finish(ack, nil))
			if !bytes.Equal(d.Payload, payload[:8191]) {
				t.Fatal("snapshot released by ACK")
			}
			limitedOK(t, a.Finish(w, nil))
			if !bytes.Equal(d.Payload, make([]byte, 8191)) {
				t.Fatal("snapshot retained")
			}
			waiting := make(chan *transfer.LimitedWrite, 2)
			for _, side := range []*limitedStream{a, b} {
				go func() { v, _ := side.Admit(t.Context(), 1); waiting <- v }()
			}
			synctest.Wait()
			if len(waiting) != 0 {
				t.Fatal("ACK created permission or elicited reply")
			}
			readLimited(t, b, payload[:1])
			ack = <-waiting
			if ack == nil || ack.Record.Report == nil || ack.Record.Report.Limit != 4194304+8192 {
				t.Fatal("read from full ring did not publish acquired expansion")
			}
			limitedOK(t, receiveLimited(t, a, 1, ack.Record))
			limitedOK(t, b.Finish(ack, nil))
			w = <-waiting
			if w == nil || w.Record.Data == nil || len(w.Record.Data.Payload) != 40961 || w.Record.Data.Offset != 270335 {
				t.Fatal("wrong suffix")
			}
			limitedOK(t, a.Finish(w, nil))
			readLimited(t, b, payload[:262143])
		}
	})
}

func TestLimitedFixedTerminal(t *testing.T) {
	s := openLimited(t, new(LimitedOwner), wire.RolePublisher, 17000, false)
	w := nextLimited(t, s, 1)
	expectPair(t, w, 1, 0, 17000)
	limitedOK(t, s.Finish(w, nil))
	limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 0, 17000)))
	limitedRefusal(t, s.Write(t.Context(), make([]byte, 16385)))
	limitedRefusal(t, receiveLimited(t, s, 1, limitedBytes(1, 0, make([]byte, 16385))))
	limitedOK(t, receiveLimited(t, s, 1, limitedBytes(1, 0, []byte{7})))
	end := transfer.LimitedRecord{Terminal: &wire.Terminal{AttachmentGeneration: 1, Offset: 2}}
	limitedRefusal(t, receiveLimited(t, s, 1, end))
	end.Terminal.Offset = 1
	limitedOK(t, receiveLimited(t, s, 1, end))
	limitedRefusal(t, receiveLimited(t, s, 1, limitedBytes(1, 1, []byte{8})))
	readLimited(t, s, []byte{7})
	if _, err := s.Read(t.Context(), make([]byte, 1)); err != io.EOF {
		t.Fatal("missing EOF")
	}
	w = nextLimited(t, s, 1)
	expectPair(t, w, 1, 1, 17000)
	limitedOK(t, s.Finish(w, nil))
	w = nextLimited(t, s, 1)
	if w.Record.Receipt == nil || !w.Record.Receipt.Terminal || w.Record.Receipt.Offset != 1 {
		t.Fatal("terminal receipt")
	}
	limitedOK(t, s.Finish(w, nil))
	limitedOK(t, s.Write(t.Context(), []byte{5}))
	limitedOK(t, s.CloseInput())
	w = nextLimited(t, s, 1)
	if w.Record.Data == nil {
		t.Fatal("terminal overtook data")
	}
	limitedOK(t, s.Finish(w, nil))
	w = nextLimited(t, s, 1)
	if w.Record.Terminal == nil || w.Record.Terminal.Offset != 1 {
		t.Fatal("missing terminal")
	}
	limitedOK(t, s.Finish(w, nil))
}

func TestLimitedDuplexWithoutGrowth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := new(LimitedOwner)
		p := bytes.Repeat([]byte("duplex!!"), 32768)
		for range 4 {
			h := startLimited(t, o, wire.RoleInitiator)
			fillLimited(t, h, p)
			readLimited(t, h, p[:1])
		}
		a, b := startLimited(t, o, wire.RoleInitiator), startLimited(t, new(LimitedOwner), wire.RolePublisher)
		for _, s := range []*limitedStream{a, b} {
			fullLimitedSend(t, s)
			fillLimited(t, s, p)
			w := nextLimited(t, s, 1)
			expectPair(t, w, 1, 262144, 262144)
			limitedOK(t, s.Finish(w, nil))
			limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 262144, 262144)))
			limitedOK(t, s.Write(t.Context(), p[:49152]))
		}
		for _, s := range []*limitedStream{a, b} {
			readLimited(t, s, p[:8191])
			w := nextLimited(t, s, 1)
			expectPair(t, w, 1, 262144, 270335)
			limitedOK(t, s.Finish(w, nil))
		}
		for _, s := range []*limitedStream{a, b} {
			limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 262144, 270335)))
			// Both control and DATA ready. The preceding report yields to DATA.
			readLimited(t, s, p[8191:8192])
			w := nextLimited(t, s, 1)
			if d := w.Record.Data; d == nil || d.Offset != 262144 || !bytes.Equal(d.Payload, p[:8191]) {
				t.Fatal("wrong split or ordering")
			}
			limitedOK(t, s.Finish(w, nil))
			w = nextLimited(t, s, 1)
			expectPair(t, w, 1, 262144, 270336)
			limitedOK(t, s.Finish(w, nil))
			limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 270335, 270335)))
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { _, err := s.Admit(ctx, 1); done <- err }()
			synctest.Wait()
			cancel()
			if !errors.Is(<-done, context.Canceled) {
				t.Fatal("R expanded L")
			}
			limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 270335, 270336)))
			w = nextLimited(t, s, 1)
			if d := w.Record.Data; d == nil || d.Offset != 270335 || !bytes.Equal(d.Payload, p[8191:8192]) {
				t.Fatal("one-byte remainder")
			}
			limitedOK(t, s.Finish(w, nil))
		}
		checkLimitedMemory(t, 6, 0, 4)
	})
}

func TestLimitedBlockedTerminalReceipt(t *testing.T) {
	for _, mode := range []string{"open", "closed"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
				fullLimitedSend(t, s)
				limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 262144, 262144)))
				limitedOK(t, s.Write(t.Context(), []byte{81}))
				if mode == "closed" {
					limitedOK(t, s.CloseInput())
				}
				limitedOK(t, receiveLimited(t, s, 1, transfer.LimitedRecord{Terminal: &wire.Terminal{AttachmentGeneration: 1, Offset: 0}}))
				if n, err := s.Read(t.Context(), make([]byte, 1)); n != 0 || err != io.EOF {
					t.Fatal(n, err)
				}
				start := time.Now()
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				w, err := s.Admit(ctx, 1)
				if err != nil || time.Since(start) != 0 {
					t.Fatalf("receipt after %s: %v", time.Since(start), err)
				}
				if ack := w.Record.Receipt; ack == nil || *ack != (wire.Acknowledgement{AttachmentGeneration: 1, Terminal: true}) {
					t.Fatal("wrong receipt")
				}
				limitedOK(t, s.Finish(w, nil))
				if mode == "open" {
					limitedOK(t, s.CloseInput())
				}
				if w, err := s.Admit(ctx, 1); w != nil || !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal("extra control or premature DATA")
				}
				limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 262144, 262145)))
				w = nextLimited(t, s, 1)
				if d := w.Record.Data; d == nil || d.Offset != 262144 || !bytes.Equal(d.Payload, []byte{81}) {
					t.Fatal("wrong last DATA")
				}
				limitedOK(t, s.Finish(w, nil))
				w = nextLimited(t, s, 1)
				if end := w.Record.Terminal; end == nil || end.Offset != 262145 {
					t.Fatal("wrong final end")
				}
				limitedOK(t, s.Finish(w, nil))
			})
		})
	}
}

func TestLimitedSnapshotAndReportWakeups(t *testing.T) {
	for _, continuous := range []bool{false, true} {
		s := openLimited(t, new(LimitedOwner), wire.RoleInitiator, 1<<20, continuous)
		limit := wire.MaximumDataBytes
		if continuous {
			limit = wire.MaximumContinuousDataBytes
		}
		limitedOK(t, s.Finish(nextLimited(t, s, 1), nil))
		limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 0, 1)))
		body := bytes.Repeat([]byte{7}, limit)
		limitedOK(t, s.Write(t.Context(), body))
		first := nextLimited(t, s, 1)
		loan := first.Record.Data.Payload
		limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 1, 1)))
		if len(loan) != 1 || cap(loan) != 1 || loan[0] != 7 {
			t.Fatal("early ACK disturbed the one-byte loan")
		}
		limitedOK(t, s.Finish(first, nil))
		if loan[0] != 0 {
			t.Fatal("completed loan not cleared")
		}
		_, _, reader := s.readStep(t.Context(), make([]byte, 1))
		w, output, err := s.admitStep(t.Context(), 1)
		limitedOK(t, err)
		if w != nil || output.changed == nil || reader.changed == nil {
			t.Fatal("R alone granted exposure")
		}
		limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 1, uint64(limit))))
		select {
		case <-output.changed:
		default:
			t.Fatal("L did not wake the writer")
		}
		select {
		case <-reader.changed:
			t.Fatal("L woke an unrelated reader")
		default:
		}
		w, _, err = s.admitStep(t.Context(), 1)
		limitedOK(t, err)
		tail := w.Record.Data.Payload
		if &tail[0] != &loan[0] || !bytes.Equal(tail, body[1:]) {
			t.Fatal("changed allocation or replay suffix")
		}
		s.abandonWrite(w, context.Canceled)
		if !bytes.Equal(tail, make([]byte, len(tail))) {
			t.Fatal("abandoned loan not cleared")
		}
		limitedRefusal(t, s.Finish(w, nil))
	}
}

// A complete report may already be in the TLS reader when the writer
// loses the transport. Its late return cannot update or poison recovery.
func TestLimitedReadReturnsAfterWriterLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
		limitedOK(t, s.Write(t.Context(), []byte{1}))
		w := nextLimited(t, s, 1)
		local, peer := net.Pipe()
		defer local.Close()
		defer peer.Close()
		a := limitedActors{stream: s, generation: 1, input: recordSource(true, local), readerDone: make(chan struct{})}
		go a.readLoop(t.Context())
		synctest.Wait()
		if err := s.Finish(w, io.ErrClosedPipe); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal(err)
		}
		report, err := limitedWireRecord(limitedPair(1, 1, 262145))
		limitedOK(t, err)
		limitedOK(t, wire.WriteContinuousRecord(peer, report))
		<-a.readerDone
		limitedRefusal(t, a.readerResult)
		ticket, offsets, err := s.BeginReplacement(0)
		limitedOK(t, err)
		if offsets.SendBase != 0 || offsets.SendEnd != 1 {
			t.Fatal("late report changed replay")
		}
		if err := s.Reject(ticket, io.ErrClosedPipe); err != io.ErrClosedPipe {
			t.Fatal(err)
		}
	})
}
