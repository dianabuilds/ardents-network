//go:build join_limits

package channel

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

func paidOutputFrame(t *testing.T, physical *lifecycleConn) ardp.Frame {
	t.Helper()
	select {
	case raw := <-physical.writes:
		frame, err := ardp.ReadFrame(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return frame
	default:
		t.Fatal("expected physical output")
		return ardp.Frame{}
	}
}

func paidLane(t *testing.T, physical *lifecycleConn, purpose ardp.Purpose) (*Session, *Lane) {
	t.Helper()
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	s := Prepare(t.Context(), physical, end, 32<<20, nil, false, NewBudget(4<<20), Handlers{})
	t.Cleanup(func() {
		_ = s.Close()
		_ = physical.Close()
	})
	l, err := s.Open(t.Context(), t.Context(), editionOpenBody(t, end, false, ardp.OrdinaryChild, purpose))
	if err != nil {
		t.Fatal(err)
	}
	open := paidOutputFrame(t, physical)
	if open.Kind != ardp.KindOpen || open.Lane != 1 || len(open.Body) != 49 {
		t.Fatalf("paid OPEN = %+v", open)
	}
	return s, l
}

// The paid Control purposes carry one bounded operation per direction.
// Registration, Forwarding and JOIN retain their own independent bounds.
func TestJoinLimitPaidOperationPurposes(t *testing.T) {
	for _, purpose := range []ardp.Purpose{
		ardp.PurposeIssuer, ardp.PurposeReachability,
		ardp.PurposeSubmission, ardp.PurposeAuthorization,
	} {
		t.Run(purposeName(purpose), func(t *testing.T) {
			_, l := paidLane(t, newLifecycleConn(false), purpose)
			if !l.paidOperation || l.editionLimit != paidOperationBody || l.RecordWriteLimit() != paidOperationBody {
				t.Fatalf("paid purpose lane bound = %d/%d", l.editionLimit, l.RecordWriteLimit())
			}
		})
	}
	for _, purpose := range []ardp.Purpose{ardp.PurposeIntroduction, ardp.PurposeForwarding, ardp.PurposeDataJoin} {
		t.Run(purposeName(purpose), func(t *testing.T) {
			_, l := paidLane(t, newLifecycleConn(false), purpose)
			if l.paidOperation {
				t.Fatalf("unpaid purpose %d acquired paid bound", purpose)
			}
		})
	}
	// Restricted Bootstrap retains its own lane bounds: neither a paid nor a
	// forwarding restricted child acquires the paid one-operation envelope.
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	physical := newLifecycleConn(false)
	s := PrepareNodeCarrier(t.Context(), physical, end, nil, false, NewBudget(4<<20), Handlers{})
	t.Cleanup(func() {
		_ = s.Close()
		_ = physical.Close()
	})
	for _, purpose := range []ardp.Purpose{ardp.PurposeIssuer, ardp.PurposeForwarding} {
		restricted, err := s.Open(t.Context(), t.Context(), editionOpenBody(t, end, true, ardp.IssuerBootstrapChild, purpose))
		if err != nil {
			t.Fatal(err)
		}
		_ = paidOutputFrame(t, physical)
		if restricted.paidOperation || restricted.editionLimit != 0 {
			t.Fatalf("restricted bootstrap purpose %d acquired paid bound", purpose)
		}
	}
	// A dedicated restricted Bootstrap role session also keeps its own bounds:
	// paid and Forwarding children on it acquire neither paid totals nor an
	// ordinary envelope price. An unmarked sibling session remains paid.
	bootPhysical := newLifecycleConn(false)
	boot := Prepare(t.Context(), bootPhysical, end, 32<<20, nil, false, NewBudget(4<<20), Handlers{})
	t.Cleanup(func() {
		_ = boot.Close()
		_ = bootPhysical.Close()
	})
	boot.RestrictBootstrap()
	for _, purpose := range []ardp.Purpose{ardp.PurposeIssuer, ardp.PurposeAuthorization, ardp.PurposeForwarding} {
		l, err := boot.Open(t.Context(), t.Context(), editionOpenBody(t, end, false, ardp.OrdinaryChild, purpose))
		if err != nil {
			t.Fatal(err)
		}
		_ = paidOutputFrame(t, bootPhysical)
		if l.paidOperation || l.editionLimit != 0 {
			t.Fatalf("restricted bootstrap session purpose %d acquired envelope bound", purpose)
		}
	}
}

func purposeName(purpose ardp.Purpose) string {
	switch purpose {
	case ardp.PurposeIssuer:
		return "issuer"
	case ardp.PurposeReachability:
		return "reachability"
	case ardp.PurposeIntroduction:
		return "introduction"
	case ardp.PurposeSubmission:
		return "submission"
	case ardp.PurposeAuthorization:
		return "authorization"
	case ardp.PurposeForwarding:
		return "forwarding"
	case ardp.PurposeDataJoin:
		return "data-join"
	}
	return "other"
}

// Output accepts exactly 32,768 bytes across four fragments (including the
// 211 + 1 tail) and refuses the next byte before emitting it. CREDIT or EOF
// never resets the lifetime total, and the opposite direction stays separate.
func TestJoinLimitPaidOperationWriterBoundaries(t *testing.T) {
	physical := newLifecycleConn(false)
	s, l := paidLane(t, physical, ardp.PurposeIssuer)
	write := func(size int) error {
		body := bytes.Repeat([]byte{byte(size)}, size)
		n, err := l.Write(body)
		if err == nil && n != size {
			t.Fatalf("short paid write = %d/%d", n, size)
		}
		return err
	}
	for _, size := range []int{16278, 16278, 211, 1} {
		if err := write(size); err != nil {
			t.Fatal(size, err)
		}
		frame := paidOutputFrame(t, physical)
		if frame.Kind != ardp.KindBytes || frame.Lane != 1 || len(frame.Body) != size {
			t.Fatalf("paid frame = %d/%d", frame.Kind, len(frame.Body))
		}
	}
	if err := write(1); err == nil || !strings.Contains(err.Error(), "route paid operation limit exceeded") {
		t.Fatalf("excess paid byte = %v", err)
	}
	if len(physical.writes) != 0 {
		t.Fatal("refused paid byte reached physical output")
	}
	s.mu.Lock()
	used, frames := l.operationBytes[0], l.operationFrames[0]
	s.mu.Unlock()
	if used != 32768 || frames != 4 {
		t.Fatalf("paid output total = %d/%d", used, frames)
	}
	// The input direction has its own independent 32,768-byte total.
	s.mu.Lock()
	if err := l.operationAdmitLocked(true, 16278); err != nil {
		t.Fatal(err)
	}
	if err := l.operationAdmitLocked(true, 16278); err != nil {
		t.Fatal(err)
	}
	if err := l.operationAdmitLocked(true, 211); err != nil {
		t.Fatal(err)
	}
	if err := l.operationAdmitLocked(true, 1); err != nil {
		t.Fatal(err)
	}
	if err := l.operationAdmitLocked(true, 1); err == nil {
		t.Fatal("input direction inherited output total")
	}
	s.mu.Unlock()
}

// A paid direction accepts at most 64 Interior BYTES fragments, even when
// each fragment is a single byte.
func TestJoinLimitPaidOperationFragmentBoundaries(t *testing.T) {
	physical := newLifecycleConn(false)
	_, l := paidLane(t, physical, ardp.PurposeAuthorization)
	for i := range 64 {
		if n, err := l.Write([]byte{byte(i)}); err != nil || n != 1 {
			t.Fatal(i, n, err)
		}
		frame := paidOutputFrame(t, physical)
		if frame.Kind != ardp.KindBytes || len(frame.Body) != 1 {
			t.Fatal("fragment", i, frame.Kind, len(frame.Body))
		}
	}
	if n, err := l.Write([]byte{1}); err == nil || n != 0 || !strings.Contains(err.Error(), "route paid operation limit exceeded") {
		t.Fatalf("65th fragment = %d %v", n, err)
	}
	if len(physical.writes) != 0 {
		t.Fatal("65th fragment reached physical output")
	}
}

func paidInputSession(t *testing.T, purpose ardp.Purpose, bodies ...int) (*Session, *lifecycleConn, <-chan struct{}, chan struct{}) {
	t.Helper()
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	var wire bytes.Buffer
	if err := ardp.WriteFrame(&wire, ardp.Frame{Kind: ardp.KindOpen, Lane: 1, Body: editionOpenBody(t, end, false, ardp.OrdinaryChild, purpose)}); err != nil {
		t.Fatal(err)
	}
	for i, size := range bodies {
		body := bytes.Repeat([]byte{byte(i + 1)}, size)
		if err := ardp.WriteFrame(&wire, ardp.Frame{Kind: ardp.KindBytes, Lane: 1, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	physical := newLifecycleConn(false)
	physical.input = bytes.NewReader(wire.Bytes())
	opened := make(chan struct{})
	release := make(chan struct{})
	s := Prepare(t.Context(), physical, end, 32<<20, nil, false, NewBudget(4<<20), Handlers{
		Open: func(ctx context.Context, _ *Lane, _ []byte) error {
			close(opened)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil
		},
	})
	t.Cleanup(func() {
		_ = s.Close()
		_ = physical.Close()
	})
	s.Start()
	return s, physical, opened, release
}

func waitPaidInput(t *testing.T, s *Session, want uint64) *Lane {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		var lane *Lane
		var used, fragments uint64
		for _, l := range s.lanes {
			if l.id == 1 {
				lane = l
				used, fragments = l.operationBytes[1], l.operationFrames[1]
			}
		}
		s.mu.Unlock()
		if lane != nil && used == want {
			return lane
		}
		if time.Now().After(deadline) {
			t.Fatalf("paid input did not reach %d bytes (%d/%d)", want, used, fragments)
		}
		time.Sleep(time.Millisecond)
	}
}

// The receiving lane accepts the exact 32,768-byte / 4-fragment total and
// retires the session on the first excess byte.
func TestJoinLimitPaidOperationInputBoundaries(t *testing.T) {
	s, _, opened, release := paidInputSession(t, ardp.PurposeIssuer, 16278, 16278, 211, 1)
	select {
	case <-opened:
	case <-s.Done():
		t.Fatal("paid input lane did not open")
	case <-time.After(2 * time.Second):
		t.Fatal("paid input lane open timed out")
	}
	lane := waitPaidInput(t, s, 32768)
	s.mu.Lock()
	frames := lane.operationFrames[1]
	s.mu.Unlock()
	if frames != 4 {
		t.Fatalf("paid input fragments = %d", frames)
	}
	close(release)
	if err := s.Close(); err != nil {
		t.Fatalf("within-limit paid input retired: %v", err)
	}

	for _, tc := range []struct {
		name   string
		bodies []int
	}{
		{"excess-byte", []int{16278, 16278, 211, 1, 1}},
		{"oversized-body", []int{16279}},
		{"65th-fragment", func() []int {
			bodies := make([]int, 65)
			for i := range bodies {
				bodies[i] = 1
			}
			return bodies
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, release := paidInputSession(t, ardp.PurposeAuthorization, tc.bodies...)
			select {
			case <-s.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("excess paid input did not retire the session")
			}
			close(release)
			err := s.Close()
			if err == nil || !strings.Contains(err.Error(), "route paid operation limit exceeded") {
				t.Fatalf("excess paid input result = %v", err)
			}
		})
	}
}
