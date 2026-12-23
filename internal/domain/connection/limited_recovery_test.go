package connection

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/connection/transfer"
	"github.com/dianabuilds/ardents-network/internal/domain/connection/wire"
)

func TestLimitedReplacement(t *testing.T) {
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		s := startLimited(t, new(LimitedOwner), role)
		p := bytes.Repeat([]byte("abcd"), 65536)
		limitedOK(t, s.Write(t.Context(), []byte("abcdef")))
		w := nextLimited(t, s, 1)
		limitedOK(t, s.Finish(w, nil))
		limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 1, 262145)))
		for _, bad := range []transfer.LimitedRecord{
			limitedPair(2, 2, 262146), limitedPair(1, 7, 262146), limitedPair(1, 2, 262144),
			limitedPair(1, 0, 262146), limitedPair(1, 3, 2), limitedPair(1, 3, 4194308),
			{Report: limitedPair(1, 3, 262146).Report, Data: limitedBytes(1, 0, p[:1]).Data},
		} {
			limitedRefusal(t, receiveLimited(t, s, 1, bad))
		}
		limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, 0, 262144)))
		fillLimited(t, s, p)
		readLimited(t, s, p[:1])
		w = nextLimited(t, s, 1)
		expectPair(t, w, 1, 262144, 4194305)
		r, err := s.BeginRecord(1)
		limitedOK(t, err)
		limitedOK(t, s.Detach(1))
		offered := uint64(0)
		peer := wire.Continuity{AttachmentGeneration: 2, Role: wire.RolePublisher, SendBase: 1, SendEnd: 5000000, ReceiveNext: 3}
		var reader *transfer.LimitReport
		if role == wire.RolePublisher {
			offered = 2
			peer.Role = wire.RoleInitiator
			reader = limitedPair(2, 3, 262146).Report
		}
		_, _, err = s.BeginReplacement(offered)
		limitedRefusal(t, err)
		if !errors.Is(s.Finish(w, io.ErrUnexpectedEOF), io.ErrUnexpectedEOF) {
			t.Fatal("ambiguous write")
		}
		_, _, err = s.BeginReplacement(offered)
		limitedRefusal(t, err)
		limitedRefusal(t, s.EndRecord(r, limitedBytes(1, 262144, []byte{0}), nil))
		ticket, offsets, err := s.BeginReplacement(offered)
		limitedOK(t, err)
		if offsets != (transfer.ReplayOffsets{SendBase: 1, SendEnd: 6, ReceiveNext: 262144}) {
			t.Fatal(offsets)
		}
		limitedOK(t, s.CheckReplacement(ticket, peer))
		wrong := peer
		wrong.SendBase = 262145
		limitedRefusal(t, s.InstallReplacement(ticket, wrong, reader))
		wrong = peer
		wrong.Role = role
		limitedRefusal(t, s.CheckReplacement(ticket, wrong))
		if reader != nil {
			limitedRefusal(t, s.InstallReplacement(ticket, peer, limitedPair(2, 3, 262144).Report))
			limitedRefusal(t, s.InstallReplacement(ticket, peer, limitedPair(2, 2, 262146).Report))
			limitedRefusal(t, s.installReplacementAck(ticket, peer, &wire.Acknowledgement{AttachmentGeneration: 2, Offset: 3, Limit: 262146, Terminal: true}))
		}
		if offsets != s.flow.Offsets() {
			t.Fatal("failed proposal advanced replay")
		}
		if role == wire.RolePublisher {
			limitedOK(t, s.installReplacementAck(ticket, peer, &wire.Acknowledgement{AttachmentGeneration: 2, Offset: 3, Limit: 262146}))
		} else {
			limitedOK(t, s.installReplacementAck(ticket, peer, nil))
		}
		limitedRefusal(t, s.InstallReplacement(ticket, peer, reader))
		_, err = s.BeginRecord(1)
		limitedRefusal(t, err)
		limitedRefusal(t, s.Detach(1))
		limitedRefusal(t, receiveLimited(t, s, 2, limitedPair(1, 3, 262146)))
		if role == wire.RoleInitiator {
			limitedRefusal(t, receiveLimited(t, s, 2, limitedPair(2, 3, 262146)))
		}
		w = nextLimited(t, s, 2)
		expectPair(t, w, 2, 262144, 4194305)
		if role == wire.RoleInitiator {
			limitedRefusal(t, receiveLimited(t, s, 2, limitedBytes(2, 262144, []byte{5})))
			limitedRefusal(t, receiveLimited(t, s, 2, limitedPair(2, 3, 262144)))
			limitedOK(t, receiveLimited(t, s, 2, limitedPair(2, 3, 262146)))
		}
		limitedOK(t, s.Finish(w, nil))
		checkLimitedMemory(t, 1, 0, 1)
		w = nextLimited(t, s, 2)
		if d := w.Record.Data; d == nil || d.AttachmentGeneration != 2 || d.Offset != 3 || string(d.Payload) != "def" {
			t.Fatal("replacement suffix")
		}
		limitedOK(t, s.Finish(w, nil))
		limitedRefusal(t, receiveLimited(t, s, 2, limitedBytes(2, 0, []byte{'?'})))
		limitedOK(t, receiveLimited(t, s, 2, limitedBytes(2, 0, []byte{'a'})))
		limitedOK(t, receiveLimited(t, s, 2, limitedBytes(2, 262144, []byte{5})))
		readLimited(t, s, p[1:])
		readLimited(t, s, []byte{5})
		if !s.Retire() || s.Retire() {
			t.Fatal("replacement charge returned twice")
		}
		checkLimitedMemory(t, 0, 0, 0)
	}
}

func TestLimitedShortRecordAndDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
		r, err := s.BeginRecord(1)
		limitedOK(t, err)
		if s.EndRecord(r, limitedBytes(1, 0, []byte{1}), io.ErrUnexpectedEOF) != io.ErrUnexpectedEOF {
			t.Fatal("short read")
		}
		ticket, off, err := s.BeginReplacement(0)
		limitedOK(t, err)
		if off.ReceiveNext != 0 {
			t.Fatal("partial read retained")
		}
		time.Sleep(15 * time.Second)
		if err := s.InstallReplacement(ticket, wire.Continuity{AttachmentGeneration: 2, Role: wire.RolePublisher}, nil); !errors.Is(err, transfer.ErrRecoveryExhausted) {
			t.Fatal("expired installation", err)
		}
		if s.Retire() {
			t.Fatal("physical proposal retained")
		}
		if s.Reject(ticket, io.EOF) != io.EOF || !s.Retire() {
			t.Fatal("joined rejection")
		}
	})
}

func TestLimitedWaitingApplication(t *testing.T) {
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		name := "reader"
		if role == wire.RolePublisher {
			name = "publisher"
		}
		for _, outcome := range []string{"resume", "cancel", "deadline", "stop", "proposals"} {
			t.Run(name+"/"+outcome, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					checkWaitingApplication(t, role, outcome)
				})
			})
		}
	}
}

func checkWaitingApplication(t *testing.T, role wire.Role, outcome string) {
	s := startLimited(t, new(LimitedOwner), role)
	prefix := bytes.Repeat([]byte("prefix!!"), 32768)
	for off := 0; off < len(prefix); off += 49152 {
		limitedOK(t, s.Write(t.Context(), prefix[off:min(off+49152, len(prefix))]))
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	read, write := make(chan error, 1), make(chan error, 1)
	dst := []byte{0}
	var n int
	go func() {
		var err error
		n, err = s.Read(ctx, dst)
		read <- err
	}()
	go func() { write <- s.Write(ctx, []byte{91}) }()
	synctest.Wait()
	if len(read)+len(write) != 0 {
		t.Fatal("not initially blocked")
	}
	limitedOK(t, s.Detach(1))
	synctest.Wait()
	if len(read)+len(write) != 0 {
		cancel()
		t.Fatalf("detach completed application calls: read=%v write=%v", <-read, <-write)
	}
	peer := wire.Continuity{Role: wire.RolePublisher, AttachmentGeneration: 2, SendEnd: 1}
	var offered uint64
	var report *transfer.LimitReport
	if role == wire.RolePublisher {
		offered = 2
		peer.Role = wire.RoleInitiator
		report = limitedPair(2, 0, 262144).Report
	}
	ticket, offsets, err := s.BeginReplacement(offered)
	limitedOK(t, err)
	if offsets != (transfer.ReplayOffsets{SendEnd: 262144}) {
		t.Fatal(offsets)
	}
	var want error
	switch outcome {
	case "cancel":
		cancel()
		want = context.Canceled
	case "deadline":
		time.Sleep(14990 * time.Millisecond)
		want = transfer.ErrRecoveryExhausted
	case "stop":
		if s.Retire() {
			t.Fatal("released active proposal")
		}
		want = io.ErrClosedPipe
	case "proposals":
		for gen := uint64(2); gen <= 4; gen++ {
			if gen > 2 {
				if role == wire.RolePublisher {
					offered = gen
				}
				ticket, _, err = s.BeginReplacement(offered)
				limitedOK(t, err)
			}
			if s.Reject(ticket, io.EOF) != io.EOF {
				t.Fatal("lost physical failure")
			}
		}
		want = transfer.ErrRecoveryExhausted
	}
	synctest.Wait()
	if want != nil {
		if len(read) != 1 || len(write) != 1 {
			t.Fatalf("no final wake for %v", want)
		}
		if re, we := <-read, <-write; !errors.Is(re, want) || !errors.Is(we, want) || n != 0 || dst[0] != 0 || s.flow.Offsets() != offsets {
			t.Fatalf("outcome %v read %v write %v n %d", want, re, we, n)
		}
		if outcome == "proposals" {
			_, _, err = s.BeginReplacement(offered)
			if !errors.Is(err, want) {
				t.Fatal(err)
			}
			return
		}
		if outcome != "cancel" {
			if s.Reject(ticket, io.EOF) != io.EOF || !s.Retire() {
				t.Fatal("retirement")
			}
			return
		}
	}
	limitedOK(t, s.InstallReplacement(ticket, peer, report))
	w := nextLimited(t, s, 2)
	expectPair(t, w, 2, 0, 262144)
	limitedOK(t, s.Finish(w, nil))
	if role == wire.RoleInitiator {
		limitedOK(t, receiveLimited(t, s, 2, limitedPair(2, 0, 262144)))
	}
	limitedOK(t, receiveLimited(t, s, 2, limitedBytes(2, 0, []byte{37})))
	limitedOK(t, receiveLimited(t, s, 2, limitedBytes(2, 0, []byte{37})))
	synctest.Wait()
	wantLimit := uint64(262145)
	if outcome == "cancel" {
		wantLimit = 262144
	}
	var sent []byte
	for len(sent) < 262144 {
		w = nextLimited(t, s, 2)
		if d := w.Record.Data; d != nil {
			if d.Offset != uint64(len(sent)) {
				t.Fatal("duplicate or gap")
			}
			sent = append(sent, d.Payload...)
		} else {
			expectPair(t, w, 2, 1, wantLimit)
		}
		limitedOK(t, s.Finish(w, nil))
		if len(sent) > 0 {
			limitedOK(t, receiveLimited(t, s, 2, limitedPair(2, uint64(len(sent)), 262144)))
		}
	}
	if !bytes.Equal(sent, prefix) {
		t.Fatal("lost queued bytes")
	}
	if outcome == "cancel" {
		readLimited(t, s, []byte{37})
		if s.flow.Offsets().SendEnd != 262144 {
			t.Fatal("cancelled write committed")
		}
		return
	}
	synctest.Wait()
	if len(read) != 1 || len(write) != 1 {
		t.Fatal("not resumed")
	}
	limitedOK(t, <-read)
	limitedOK(t, <-write)
	if n != 1 || dst[0] != 37 || s.flow.Offsets().SendEnd != 262145 {
		t.Fatal("wrong resumed bytes")
	}
	limitedOK(t, receiveLimited(t, s, 2, limitedPair(2, 262144, 262145)))
	w = nextLimited(t, s, 2)
	if d := w.Record.Data; d == nil || d.Offset != 262144 || !bytes.Equal(d.Payload, []byte{91}) {
		t.Fatal("wrong resumed suffix")
	}
	limitedOK(t, s.Finish(w, nil))
	limitedOK(t, receiveLimited(t, s, 2, transfer.LimitedRecord{Terminal: &wire.Terminal{AttachmentGeneration: 2, Offset: 1}}))
	if n, err := s.Read(ctx, dst); n != 0 || err != io.EOF {
		t.Fatal("second delivery")
	}
}

func TestLimitedRecoveryAnchor(t *testing.T) {
	for _, mode := range []string{"limit", "retained", "duplicate", "dominated", "installation"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
				fullLimitedSend(t, s)
				r := uint64(262144)
				if mode == "retained" {
					r--
				}
				limitedOK(t, receiveLimited(t, s, 1, limitedPair(1, r, 262144)))
				generation := uint64(1)
				if mode == "installation" {
					limitedOK(t, s.Detach(1))
					ticket, _, err := s.BeginReplacement(0)
					limitedOK(t, err)
					limitedOK(t, s.InstallReplacement(ticket, wire.Continuity{Role: wire.RolePublisher, AttachmentGeneration: 2, ReceiveNext: 262144}, nil))
					w := nextLimited(t, s, 2)
					limitedOK(t, s.Finish(w, nil))
					generation = 2
				}
				time.Sleep(14 * time.Second)
				pair := limitedPair(generation, 262144, 262145)
				if mode == "duplicate" {
					pair = limitedPair(1, 262144, 262144)
				}
				if mode == "dominated" {
					pair = limitedPair(1, 262143, 262143)
				}
				limitedOK(t, receiveLimited(t, s, generation, pair))
				if s.flow.Offsets() != (transfer.ReplayOffsets{SendBase: 262144, SendEnd: 262144}) {
					t.Fatal("unexpected offsets")
				}
				time.Sleep(2 * time.Second)
				detachErr := s.Detach(generation)
				ticket, _, err := s.BeginReplacement(0)
				if mode == "limit" || mode == "retained" {
					if detachErr != nil || err != nil {
						t.Fatalf("detach %v begin %v", detachErr, err)
					}
					if left := time.Until(ticket.Deadline()); left != 12990*time.Millisecond {
						t.Fatal(left)
					}
					if s.Reject(ticket, io.EOF) != io.EOF {
						t.Fatal("reject")
					}
					time.Sleep(time.Second)
					retry, _, err := s.BeginReplacement(0)
					limitedOK(t, err)
					if retry.Deadline() != ticket.Deadline() {
						t.Fatal("episode extended")
					}
					if s.Reject(retry, io.EOF) != io.EOF {
						t.Fatal("reject retry")
					}
				} else if !errors.Is(detachErr, transfer.ErrRecoveryExhausted) || !errors.Is(err, transfer.ErrRecoveryExhausted) {
					t.Fatalf("detach %v begin %v", detachErr, err)
				}
			})
		})
	}
}

func TestLimitedRecoveryExhaustion(t *testing.T) {
	t.Run("late_confirmation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
			limitedOK(t, s.Detach(1))
			ticket, _, err := s.BeginReplacement(0)
			limitedOK(t, err)
			time.Sleep(14 * time.Second)
			limitedOK(t, s.InstallReplacement(ticket, wire.Continuity{Role: wire.RolePublisher, AttachmentGeneration: 2}, nil))
			w := nextLimited(t, s, 2)
			limitedOK(t, s.Finish(w, nil))
			r, err := s.BeginRecord(2)
			limitedOK(t, err)
			done := make(chan error, 1)
			go func() { done <- s.Write(t.Context(), []byte{1}) }()
			synctest.Wait()
			if len(done) != 0 {
				t.Fatal("application resumed before confirmation")
			}
			time.Sleep(990 * time.Millisecond)
			if err := s.EndRecord(r, limitedPair(2, 0, 262145), nil); !errors.Is(err, transfer.ErrRecoveryExhausted) {
				t.Fatal("late confirmation", err)
			}
			if err := <-done; !errors.Is(err, transfer.ErrRecoveryExhausted) || s.flow.Offsets().SendEnd != 0 {
				t.Fatal("expired application", err)
			}
		})
	})
	t.Run("physical_failure", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := startLimited(t, new(LimitedOwner), wire.RolePublisher)
			r, err := s.BeginRecord(1)
			limitedOK(t, err)
			time.Sleep(15 * time.Second)
			err = s.EndRecord(r, transfer.LimitedRecord{}, io.ErrUnexpectedEOF)
			if !errors.Is(err, io.ErrUnexpectedEOF) || !errors.Is(err, transfer.ErrRecoveryExhausted) {
				t.Fatal("lost cause", err)
			}
			if _, _, err := s.BeginReplacement(2); !errors.Is(err, transfer.ErrRecoveryExhausted) {
				t.Fatal("lost exhaustion", err)
			}
		})
	})
}

// Recovery reserves 10 ms of the 15 s episode for physical join. These
// instants are independent of the implementation's computed deadline.
const limitedCutoff = 14990 * time.Millisecond

func TestLimitedRetiredWriterDeadline(t *testing.T) {
	for _, side := range []struct {
		name string
		role wire.Role
	}{{"reader", wire.RoleInitiator}, {"publisher", wire.RolePublisher}} {
		for _, kind := range []string{"data", "terminal", "receipt", "confirmation"} {
			for _, when := range []time.Duration{limitedCutoff - time.Nanosecond, limitedCutoff, limitedCutoff + time.Nanosecond} {
				for _, mode := range []string{"detached", "retired"} {
					t.Run(side.name+"/"+kind+"/"+when.String()+"/"+mode, func(t *testing.T) {
						synctest.Test(t, func(t *testing.T) {
							checkWriterDeadline(t, side.role, kind, when, mode == "retired")
						})
					})
				}
			}
		}
	}
}

func pendingLimitedWrite(t *testing.T, s *limitedStream, kind string) *transfer.LimitedWrite {
	t.Helper()
	switch kind {
	case "data":
		limitedOK(t, s.Write(t.Context(), []byte{1, 2, 3}))
	case "terminal":
		limitedOK(t, s.CloseInput())
	case "receipt":
		limitedOK(t, receiveLimited(t, s, 1, transfer.LimitedRecord{Terminal: &wire.Terminal{AttachmentGeneration: 1}}))
	case "confirmation":
		limitedOK(t, s.CloseInput())
		limitedOK(t, s.Finish(nextLimited(t, s, 1), nil))
		ack := &wire.Acknowledgement{AttachmentGeneration: 1, Terminal: true}
		limitedOK(t, receiveLimited(t, s, 1, transfer.LimitedRecord{Receipt: ack}))
	}
	w := nextLimited(t, s, 1)
	r := w.Record
	switch {
	case kind == "data" && r.Data != nil && bytes.Equal(r.Data.Payload, []byte{1, 2, 3}):
	case kind == "terminal" && r.Terminal != nil && r.Terminal.Offset == 0:
	case (kind == "receipt" || kind == "confirmation") && r.Receipt != nil &&
		r.Receipt.Terminal && r.Receipt.TerminalConfirmation == (kind == "confirmation"):
	default:
		t.Fatalf("expected %s", kind)
	}
	return w
}

func checkWriterDeadline(t *testing.T, role wire.Role, kind string, when time.Duration, retire bool) {
	s := startLimited(t, new(LimitedOwner), role)
	w := pendingLimitedWrite(t, s, kind)
	limitedOK(t, s.Detach(1))
	const early = limitedCutoff - time.Nanosecond
	time.Sleep(early)
	if retire && s.Retire() {
		t.Fatal("released outstanding writer")
	}
	checkLimitedMemory(t, 1, 0, 0)
	time.Sleep(when - early)
	before := s.flow.Progress()
	if w.Record.Data != nil && !bytes.Equal(w.Record.Data.Payload, []byte{1, 2, 3}) {
		t.Fatal("snapshot cleared before return")
	}
	err := s.Finish(w, nil)
	after := s.flow.Progress()
	var cause error
	if retire {
		cause = io.ErrClosedPipe
	} else if when >= limitedCutoff {
		cause = transfer.ErrRecoveryExhausted
	}
	if when < limitedCutoff {
		if err != nil || before == after {
			t.Errorf("timely finish = %v, missing progress", err)
		}
	} else if err != cause || before != after {
		t.Errorf("late finish = %v, want %v and unchanged progress: %+v -> %+v", err, cause, before, after)
	}
	if w.Record.Data != nil && !bytes.Equal(w.Record.Data.Payload, []byte{0, 0, 0}) {
		t.Error("retained snapshot")
	}
	limitedRefusal(t, s.Finish(w, nil))
	if s.flow.Progress() != after || s.stopErr != cause {
		t.Fatal("duplicate progress or wrong retained cause", s.stopErr)
	}
	if cause != nil {
		if got := s.Write(t.Context(), []byte{4}); got != cause {
			t.Errorf("write = %v, want %v", got, cause)
		}
	}
	checkLimitedMemory(t, 1, 0, 0)
	if !s.Retire() || s.Retire() {
		t.Fatal("retirement not single-use")
	}
	checkLimitedMemory(t, 0, 0, 0)
}

func TestLimitedDetachedCompletions(t *testing.T) {
	for _, side := range []struct {
		name  string
		role  wire.Role
		offer uint64
	}{
		{"reader", wire.RoleInitiator, 0}, {"publisher", wire.RolePublisher, 2},
	} {
		for _, when := range []time.Duration{limitedCutoff - time.Nanosecond, limitedCutoff, limitedCutoff + time.Nanosecond} {
			for _, first := range []string{"read", "write", "retire", "detach"} {
				t.Run(side.name+"/"+when.String()+"/"+first, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						checkDetachedCompletions(t, side.role, side.offer, when, first)
					})
				})
			}
		}
	}
}

func checkDetachedCompletions(t *testing.T, role wire.Role, offer uint64, when time.Duration, first string) {
	s := startLimited(t, new(LimitedOwner), role)
	limitedOK(t, s.Write(t.Context(), []byte{31}))
	w := nextLimited(t, s, 1)
	r, err := s.BeginRecord(1)
	limitedOK(t, err)
	limitedOK(t, s.Detach(1))
	time.Sleep(when)

	var want error
	if when >= limitedCutoff {
		want = transfer.ErrRecoveryExhausted
	}
	switch first {
	case "retire":
		if s.Retire() {
			t.Fatal("released both loans")
		}
		if want == nil {
			want = io.ErrClosedPipe
		}
	case "detach":
		err = s.Detach(1)
		if want == nil {
			limitedRefusal(t, err)
		} else if !errors.Is(err, want) {
			t.Fatal(err)
		}
	}
	var readErr, writeErr error
	finishRead := func() { readErr = s.EndRecord(r, limitedBytes(1, 0, []byte{9}), io.ErrUnexpectedEOF) }
	finishWrite := func() { writeErr = s.Finish(w, io.ErrShortWrite) }
	if first == "write" {
		finishWrite()
		finishRead()
	} else {
		finishRead()
		if first == "retire" && s.Retire() {
			t.Fatal("released writer loan")
		}
		if w.Record.Data.Payload[0] != 31 {
			t.Fatal("snapshot cleared too soon")
		}
		finishWrite()
	}
	checkCompletionCause(t, readErr, io.ErrUnexpectedEOF, want)
	checkCompletionCause(t, writeErr, io.ErrShortWrite, want)
	if w.Record.Data.Payload[0] != 0 || s.flow.Offsets() != (transfer.ReplayOffsets{SendEnd: 1}) {
		t.Fatal("snapshot or offsets")
	}
	checkLimitedMemory(t, 1, 0, 0)
	ticket, off, err := s.BeginReplacement(offer)
	if want == nil {
		limitedOK(t, err)
		if off != (transfer.ReplayOffsets{SendEnd: 1}) || s.Reject(ticket, io.EOF) != io.EOF {
			t.Fatal("unexpected replacement")
		}
	} else {
		if ticket != nil || !errors.Is(err, want) {
			t.Errorf("replacement got %v, want %v", err, want)
		}
		if err = s.Write(t.Context(), []byte{5}); !errors.Is(err, want) {
			t.Errorf("write got %v, want %v", err, want)
		}
	}
	if !s.Retire() || s.Retire() {
		t.Fatal("retirement not single-use")
	}
	checkLimitedMemory(t, 0, 0, 0)
}

func checkCompletionCause(t *testing.T, got, physical, final error) {
	t.Helper()
	if !errors.Is(got, physical) ||
		errors.Is(got, transfer.ErrRecoveryExhausted) != (final == transfer.ErrRecoveryExhausted) ||
		errors.Is(got, io.ErrClosedPipe) != (final == io.ErrClosedPipe) {
		t.Errorf("got %v, want physical %v and final %v", got, physical, final)
	}
}

func TestLimitedRetirementBeforeDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := startLimited(t, new(LimitedOwner), wire.RolePublisher)
		r, err := s.BeginRecord(1)
		limitedOK(t, err)
		limitedOK(t, s.Detach(1))
		time.Sleep(limitedCutoff - time.Nanosecond)
		if s.Retire() {
			t.Fatal("lost outstanding read")
		}
		time.Sleep(2 * time.Nanosecond)
		checkCompletionCause(t, s.EndRecord(r, transfer.LimitedRecord{}, io.ErrUnexpectedEOF), io.ErrUnexpectedEOF, io.ErrClosedPipe)
		if _, _, err = s.BeginReplacement(2); err != io.ErrClosedPipe {
			t.Fatal("earlier cause overwritten", err)
		}
		if !s.Retire() {
			t.Fatal("joined release")
		}
	})
}

// CloseInput exercises the ledger deadline directly, including an installed
// but unconfirmed generation. Application calls must go through closeStep.
func (s *limitedState) CloseInput() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.recoveryError(); err != nil {
		return err
	}
	if s.detached || s.writing {
		return transfer.ErrIntegrity
	}
	if err := s.flow.CloseInput(); err != nil {
		return err
	}
	s.outputReady.notify()
	return nil
}

func TestLimitedCloseInputDeadline(t *testing.T) {
	for _, when := range []time.Duration{limitedCutoff - time.Nanosecond, limitedCutoff, limitedCutoff + time.Nanosecond} {
		for _, first := range []string{"close", "record"} {
			t.Run(when.String()+"/"+first, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
					// A full, previously sent replay window makes CanGrowSend a
					// non-mutating probe. Closing input disables this eligibility.
					fullLimitedSend(t, s)
					limitedOK(t, s.Detach(1))
					p, off, err := s.BeginReplacement(0)
					limitedOK(t, err)
					limitedOK(t, s.InstallReplacement(p, wire.Continuity{Role: wire.RolePublisher, AttachmentGeneration: 2}, nil))
					w := nextLimited(t, s, 2)
					expectPair(t, w, 2, 0, 262144)
					limitedOK(t, s.Finish(w, nil))
					if !s.flow.CanGrowSend(1) {
						t.Fatal("missing initial send eligibility")
					}
					time.Sleep(when)
					var r *recordRead
					var closeErr, recordErr error
					if first == "record" {
						r, recordErr = s.BeginRecord(2)
					}
					closeErr = s.CloseInput()
					if first == "close" {
						r, recordErr = s.BeginRecord(2)
					}
					if when < limitedCutoff {
						limitedOK(t, closeErr)
						limitedOK(t, recordErr)
						if s.flow.CanGrowSend(1) {
							t.Fatal("local end missing")
						}
						limitedOK(t, s.EndRecord(r, limitedPair(2, 0, 262144), nil))
					} else {
						if !errors.Is(closeErr, transfer.ErrRecoveryExhausted) || !errors.Is(recordErr, transfer.ErrRecoveryExhausted) || r != nil {
							t.Errorf("close=%v record=%v", closeErr, recordErr)
						}
						if !s.flow.CanGrowSend(1) {
							t.Error("expired close fixed local end")
						}
						if ticket, err := s.Admit(t.Context(), 2); ticket != nil || !errors.Is(err, transfer.ErrRecoveryExhausted) {
							t.Fatal("late admission", err)
						}
					}
					if s.flow.Offsets() != off || !s.Retire() {
						t.Fatal("offsets or outstanding loan")
					}
					checkLimitedMemory(t, 0, 0, 0)
				})
			})
		}
	}
}

func TestLimitedLateRecordSuccess(t *testing.T) {
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		name := "reader"
		if role == wire.RolePublisher {
			name = "publisher"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := startLimited(t, new(LimitedOwner), role)
				limitedOK(t, s.Write(t.Context(), []byte{8}))
				w := nextLimited(t, s, 1)
				r, err := s.BeginRecord(1)
				limitedOK(t, err)
				limitedOK(t, s.Detach(1))
				before := s.flow.Progress()
				time.Sleep(limitedCutoff)
				writeErr := s.Finish(w, nil)
				readErr := s.EndRecord(r, limitedBytes(1, 0, []byte{1}), nil)
				if !errors.Is(writeErr, transfer.ErrRecoveryExhausted) || !errors.Is(readErr, transfer.ErrRecoveryExhausted) {
					t.Errorf("late success write=%v read=%v", writeErr, readErr)
				}
				if w.Record.Data.Payload[0] != 0 || s.flow.Progress() != before {
					t.Error("late progress or uncleared snapshot")
				}
				if !s.Retire() {
					t.Fatal("retained loan")
				}
			})
		})
	}
}

// The Publisher reserves the offered generation before the old Attachment is
// interrupted. Its active proposal permits the third allowed generation even
// when no further proposal could be admitted afterwards.
func TestLimitedPublisherProposalReservesBeforeLoss(t *testing.T) {
	s := openLimited(t, new(LimitedOwner), wire.RolePublisher, 1<<20, true)
	ticket, err := s.reservePublisherProposal(4, time.Now())
	limitedOK(t, err)
	if ticket.Generation() != 4 || s.proposalDeadline(ticket, time.Now()).IsZero() {
		t.Fatal("publisher proposal not retained")
	}
	limitedOK(t, s.ensureRecovery(1, nil))
	if !s.detached || s.episode.Deadline().IsZero() {
		t.Fatal("loss did not start the original episode")
	}
	if err := s.Reject(ticket, io.EOF); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if !s.proposalDeadline(ticket, time.Now()).IsZero() {
		t.Fatal("rejected proposal remained active")
	}
	if s.canRetry(time.Now()) {
		t.Fatal("exhausted proposal budget allowed another attempt")
	}
	if !s.Retire() {
		t.Fatal("retirement")
	}
}

func TestLimitedApplicationUntilConfirmation(t *testing.T) {
	for _, op := range []string{"read", "write", "close"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
				peer := wire.Continuity{Role: wire.RolePublisher, AttachmentGeneration: 2}
				if op == "read" {
					limitedOK(t, receiveLimited(t, s, 1, limitedBytes(1, 0, []byte{42})))
					peer.SendEnd = 1
				}
				limitedOK(t, s.Detach(1))
				ticket, _, err := s.BeginReplacement(0)
				limitedOK(t, err)
				step := func() (bool, limitedPark) {
					switch op {
					case "read":
						var data [1]byte
						n, w, err := s.readStep(t.Context(), data[:])
						limitedOK(t, err)
						if n != 0 && data[0] != 42 {
							t.Fatal("payload changed")
						}
						return n != 0, w
					case "write":
						n, w, err := s.writeStep(t.Context(), []byte{7})
						limitedOK(t, err)
						return n != 0, w
					default:
						ok, w, err := s.closeStep(t.Context())
						limitedOK(t, err)
						return ok, w
					}
				}
				if ok, w := step(); ok || w.changed == nil {
					t.Fatal("did not park on loss")
				}
				limitedOK(t, s.installReplacementAck(ticket, peer, nil))
				first := nextLimited(t, s, 2)
				limitedOK(t, s.Finish(first, nil))
				if s.episodeDeadline().IsZero() {
					t.Fatal("no active recovery deadline")
				}
				ok, w := step()
				if ok || w.changed == nil {
					t.Fatalf("Application %s completed before Publisher confirmation: sendEnd=%d inputClosed=%t", op, s.offsets().SendEnd, s.inputClosed())
				}
				limitedOK(t, receiveLimited(t, s, 2, limitedPair(2, 0, 262144)))
				select {
				case <-w.changed:
				default:
					t.Fatal("missing wakeup after confirmation")
				}
				if ok, _ := step(); !ok {
					t.Fatal("not resumed after confirmation")
				}
			})
		})
	}
}

func TestLimitedPublisherStillLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := startLimited(t, new(LimitedOwner), wire.RolePublisher)
		ticket, err := s.reservePublisherProposal(2, time.Now())
		limitedOK(t, err)
		defer s.Reject(ticket, io.EOF)
		if n, _, err := s.writeStep(t.Context(), []byte{3}); n != 1 || err != nil {
			t.Fatalf("proposal blocked original Publisher before detachment: n=%d err=%v", n, err)
		}
	})
}

func TestLimitedExpiryDuringConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := startLimited(t, new(LimitedOwner), wire.RoleInitiator)
		limitedOK(t, receiveLimited(t, s, 1, limitedBytes(1, 0, []byte{42})))
		limitedOK(t, s.Detach(1))
		ticket, _, err := s.BeginReplacement(0)
		limitedOK(t, err)
		limitedOK(t, s.installReplacementAck(ticket, wire.Continuity{Role: wire.RolePublisher, AttachmentGeneration: 2, SendEnd: 1}, nil))
		initial := nextLimited(t, s, 2)
		limitedOK(t, s.Finish(initial, nil))
		before := s.offsets()
		var data [1]byte
		n, w, err := s.readStep(t.Context(), data[:])
		if n != 0 || err != nil || w.changed == nil {
			t.Fatal("read did not wait", n, err)
		}
		parkLimited(t.Context(), w)
		n, _, err = s.readStep(t.Context(), data[:])
		if n != 0 || data[0] != 0 || !errors.Is(err, transfer.ErrRecoveryExhausted) {
			t.Fatal("read after expiry", n, data, err)
		}
		if n, _, err := s.writeStep(t.Context(), []byte{7}); n != 0 || !errors.Is(err, transfer.ErrRecoveryExhausted) {
			t.Fatal("write after expiry", n, err)
		}
		if ok, _, err := s.closeStep(t.Context()); ok || !errors.Is(err, transfer.ErrRecoveryExhausted) {
			t.Fatal("close after expiry", ok, err)
		}
		if s.inputClosed() || s.offsets() != before {
			t.Fatal("unexpected local effect at expiry")
		}
	})
}

func TestLimitedProposalExpiryBeforePhysicalJoin(t *testing.T) {
	for _, role := range []wire.Role{wire.RoleInitiator, wire.RolePublisher} {
		s := openLimited(t, new(LimitedOwner), role, 1<<20, true)
		limitedOK(t, s.Detach(1))
		var offered uint64
		if role == wire.RolePublisher {
			offered = 2
		}
		ticket, _, err := s.BeginReplacement(offered)
		limitedOK(t, err)
		before := time.Now()
		if s.proposalDeadline(ticket, before).IsZero() {
			t.Fatal("live proposal refused")
		}
		if !s.proposalDeadline(ticket, ticket.Deadline()).IsZero() || s.Retire() {
			t.Fatal("expired proposal usable or released before join")
		}
		if err := s.Reject(ticket, io.ErrUnexpectedEOF); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal("lost join failure", err)
		}
		if s.canRetry(before) {
			t.Fatal("calendar rollback renewed recovery")
		}
		if next, _, err := s.BeginReplacement(offered); next != nil || !errors.Is(err, transfer.ErrRecoveryExhausted) {
			t.Fatal("reopened after join", err)
		}
		if !s.Retire() {
			t.Fatal("physical claim retained after join")
		}
	}
}
