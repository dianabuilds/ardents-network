package channel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"

	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
)

// Actual sibling output holds serialization while a received byte queues its
// CREDIT. Canonical peer CLOSE then retires that lane before CREDIT starts.
// This framing control supplies no successful TLS or Admission authority.
func TestReadCreditRetirementPreservesConsumedBytesOnlyForCleanPeer(t *testing.T) {
	for _, status := range []byte{0, 1} {
		t.Run(fmt.Sprintf("status-%d", status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				local, peer := net.Pipe()
				end := time.Now().Add(10 * time.Second).UTC().Truncate(time.Second)
				s := New(ctx, local, end, 1<<20, nil, false, NewBudget(4<<20), nil)
				t.Cleanup(func() { _ = peer.Close(); _ = s.Close() })
				type opening struct {
					lane *Lane
					err  error
				}
				open := func() *Lane {
					finished := make(chan opening, 1)
					body := ardp.EncodeOpen(ardp.Open{RecipientNodeID: [32]byte{1}, RecipientDutyGeneration: 1, Purpose: 7, Deadline: end}, false)
					go func() { l, err := s.Open(ctx, ctx, body); finished <- opening{l, err} }()
					frame, err := ardp.ReadFrame(peer)
					if err != nil || frame.Kind != ardp.KindOpen {
						t.Fatal("actual OPEN not emitted", err, frame.Kind)
					}
					result := <-finished
					if result.err != nil {
						t.Fatal(result.err)
					}
					return result.lane
				}
				lane, sibling := open(), open()
				consumeBeforeCredit(t, peer, lane, int(Window/2)-1)
				if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindBytes, Lane: lane.id, Body: []byte{7}}); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				written := make(chan error, 1)
				go func() { _, err := sibling.Write([]byte{9}); written <- err }()
				header := make([]byte, ardp.HeaderSize)
				if _, err := io.ReadFull(peer, header); err != nil || header[6] != ardp.KindBytes {
					t.Fatal("sibling physical output not started", err)
				}
				s.mu.Lock()
				used := s.used
				s.mu.Unlock()
				type consumption struct {
					n   int
					err error
					b   byte
				}
				consumed := make(chan consumption, 1)
				go func() { var raw [1]byte; n, err := lane.Read(raw[:]); consumed <- consumption{n, err, raw[0]} }()
				synctest.Wait()
				select {
				case result := <-consumed:
					if result.n != 1 || result.b != 7 || result.err != nil {
						t.Fatal("accepted bytes changed while CREDIT was queued", result)
					}
				default:
					t.Fatal("read held accepted bytes while CREDIT was queued")
				}
				if err := ardp.WriteFrame(peer, ardp.Frame{Kind: ardp.KindClose, Lane: lane.id, Body: []byte{status}}); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				var next [1]byte
				if n, err := lane.Read(next[:]); n != 0 ||
					(status == 0 && err != io.EOF) ||
					(status == 1 && (err == nil || err.Error() != "route peer refused lane")) {
					t.Fatal("original peer outcome was lost", n, err)
				}
				var body [1]byte
				if _, err := io.ReadFull(peer, body[:]); err != nil || body[0] != 9 || <-written != nil {
					t.Fatal("retired child disturbed sibling physical output", err)
				}
				s.mu.Lock()
				// Peer CLOSE is genuine input and consumes its full frame cost.
				// The canceled, unstarted CREDIT consumes no output allowance.
				uncharged := s.used == used+uint64(ardp.HeaderSize+1) && s.controlQueued == 0 && lane.physicalAttempts == 1
				s.mu.Unlock()
				if !uncharged || !s.Live() {
					t.Fatal("unemitted CREDIT debited or retired the parent")
				}
			})
		})
	}
}

// Mechanical failure controls seed one already-received byte under its owner.
// They mint no Network authority, token, Grant, successful ACK or spend result.
func consumedCreditLane(t *testing.T, s *Session, id uint32) *Lane {
	t.Helper()
	l := lifecycleLane(t, s, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.queues.reserve(1) {
		t.Fatal("input capacity absent")
	}
	l.input.buffer, l.receive = []byte{42}, Window-1
	// Model the previous consumption retained below the batch threshold.
	l.pendingCredit = Window/2 - 1
	s.queued++
	return l
}

func TestCREDITQueuedRetirementNeverReachesPhysicalOutput(t *testing.T) {
	physical := newLifecycleConn(true)
	s := New(context.Background(), physical, time.Now().Add(5*time.Second), 32<<20, nil, false, &Budget{maximum: 64 << 20}, nil)
	defer s.Close()
	active := lifecycleLane(t, s, 1)
	credit := consumedCreditLane(t, s, 3)
	written := make(chan error, 1)
	go func() { _, err := active.Write([]byte("active")); written <- err }()
	<-physical.writes
	consumed := make(chan error, 1)
	go func() {
		var byteRead [1]byte
		n, err := credit.Read(byteRead[:])
		if n != 1 || byteRead[0] != 42 {
			err = errors.Join(err, errors.New("consumption differs"))
		}
		consumed <- err
	}()
	until := time.Now().Add(2 * time.Second)
	queued := false
	for time.Now().Before(until) {
		s.mu.Lock()
		for _, turn := range s.output {
			if turn.lane == credit {
				queued = true
			}
		}
		s.mu.Unlock()
		if queued {
			break
		}
		runtime.Gosched()
	}
	if !queued {
		t.Fatal("CREDIT did not queue behind actual writer")
	}
	if err := credit.Close(); err != nil {
		t.Fatal(err)
	}
	if err := lifecycleResult(t, consumed); err != nil {
		t.Fatal("consumed bytes depended on queued CREDIT", err)
	}
	select {
	case raw := <-physical.writes:
		t.Fatalf("queued CREDIT emitted: %x", raw)
	default:
	}
	s.mu.Lock()
	failed, charged := s.stopped, s.used
	s.mu.Unlock()
	if failed || charged != uint64(ardp.HeaderSize+len("active")) {
		t.Fatal("unemitted CREDIT poisoned or charged parent", failed, charged)
	}
	close(physical.writeGate)
	if err := lifecycleResult(t, written); err != nil {
		t.Fatal(err)
	}
	if s.PhysicalFailure() != nil {
		t.Fatal("queued refusal recorded as started physical failure")
	}
}

func TestCREDITStartedFailureHeldUntilJoined(t *testing.T) {
	late := errors.New("exact started CREDIT failure")
	physical := newLifecycleConn(true)
	physical.writeIgnoresClose, physical.partial = true, late
	queues := &Budget{maximum: 64 << 20}
	release, err := queues.HoldControl()
	if err != nil {
		t.Fatal(err)
	}
	s := New(context.Background(), physical, time.Now().Add(5*time.Second), 32<<20, nil, false, queues, nil)
	l := consumedCreditLane(t, s, 1)
	read := make(chan error, 1)
	go func() { var value [1]byte; _, err := l.Read(value[:]); read <- err }()
	raw := <-physical.writes
	frame, err := ardp.ReadFrame(bytes.NewReader(raw))
	if err != nil || frame.Kind != ardp.KindCredit || frame.Lane != 1 || !bytes.Equal(frame.Body, []byte{0, 0, 128, 0}) {
		t.Fatal("wrong started physical frame", frame, err)
	}
	joined := make(chan error, 1)
	go func() { err := s.Close(); release(); joined <- err }()
	<-physical.closed
	select {
	case err := <-joined:
		t.Fatal("started writer not joined", err)
	default:
	}
	queues.mu.Lock()
	held := queues.used
	queues.mu.Unlock()
	if held != 16<<10 {
		t.Fatal("original capacity released before writer joined", held)
	}
	close(physical.writeGate)
	if err := lifecycleResult(t, read); err != nil {
		t.Fatal("accepted bytes depended on started CREDIT", err)
	}
	first := lifecycleResult(t, joined)
	if !errors.Is(first, late) || s.Close() != first {
		t.Fatal("joined result lost/replaced", first)
	}
	physicalFailure := s.PhysicalFailure()
	if TerminalFailureStage(physicalFailure) != "physical-write" {
		t.Fatal("wrong failure phase", physicalFailure)
	}
	var started *physicalWriteFailure
	if !errors.As(physicalFailure, &started) || started.kind != ardp.KindCredit || started.cause != late {
		t.Fatal("physical provenance differs", physicalFailure)
	}
	s.mu.Lock()
	charged := s.used
	s.mu.Unlock()
	if charged != ardp.HeaderSize+4 {
		t.Fatal("failed started CREDIT refunded original byte charge", charged)
	}
	queues.mu.Lock()
	held = queues.used
	queues.mu.Unlock()
	if held != 0 {
		t.Fatal("joined capacity leaked", held)
	}
}

func TestTerminalFailureStageRejectsEveryUnrelatedLeaf(t *testing.T) {
	peer := &physicalWriteFailure{kind: ardp.KindCredit, cause: syscall.EPIPE}
	if TerminalFailureStage(fmt.Errorf("receiving framing: %w", peer)) != "peer-retired-write" {
		t.Fatal("exact physical cause not classified")
	}
	foreign := errors.New("unrelated durable release failure")
	for _, err := range []error{errors.Join(peer, foreign), fmt.Errorf("receiving: %w", errors.Join(foreign, peer)), errors.Join(peer, fmt.Errorf("wrapped unrelated: %w", foreign))} {
		if TerminalFailureStage(err) != "terminal" {
			t.Fatal("unrelated aggregate leaf hidden", err)
		}
		if !errors.Is(err, foreign) {
			t.Fatal("classification discarded cause")
		}
	}
	if TerminalFailureStage(&physicalWriteFailure{kind: ardp.KindCredit, cause: errors.Join(syscall.EPIPE, foreign)}) != "physical-write" {
		t.Fatal("joined native cause treated as known peer retirement")
	}
	if TerminalFailureStage(syscall.EPIPE) != "terminal" {
		t.Fatal("unproved phase minted from a native error")
	}
}

func TestTerminalFailureStageRetainsPeerWriteAndOwnedClose(t *testing.T) {
	physical := newLifecycleConn(false)
	physical.partial, physical.closeFailure = syscall.EPIPE, syscall.EPIPE
	s := New(t.Context(), physical, time.Now().Add(time.Minute), 32<<20, nil, false, &Budget{maximum: 64 << 20}, nil)
	l := lifecycleLane(t, s, 1)
	l.openEmitted = true
	if err := l.Close(); !errors.Is(err, syscall.EPIPE) {
		t.Fatal("actual peer write failure was lost", err)
	}
	first := s.Close()
	if !errors.Is(first, syscall.EPIPE) || TerminalFailureStage(s.PhysicalFailure()) != "peer-retired-write" {
		t.Fatal("owned peer close vetoed exact physical write provenance", first)
	}
	if s.Close() != first {
		t.Fatal("classification changed retained terminal result")
	}
}

func TestPeerPhysicalFailureRequiresExactSession(t *testing.T) {
	physical := newLifecycleConn(false)
	physical.partial = syscall.EPIPE
	s := New(t.Context(), physical, time.Now().Add(time.Minute), 32<<20, nil, false, &Budget{maximum: 64 << 20}, nil)
	l := lifecycleLane(t, s, 1)
	l.openEmitted = true
	if err := l.Close(); !errors.Is(err, syscall.EPIPE) {
		t.Fatal(err)
	}
	first := s.Close()
	physicalFailure := s.PhysicalFailure()
	other := New(t.Context(), newLifecycleConn(false), time.Now().Add(time.Minute), 32<<20, nil, false, &Budget{maximum: 64 << 20}, nil)
	defer other.Close()
	if !s.OwnsPeerPhysicalFailure(physicalFailure) || other.OwnsPeerPhysicalFailure(physicalFailure) {
		t.Fatal("physical CLOSE lost its exact owner", physicalFailure)
	}
	foreign := errors.New("independent close failure")
	if s.OwnsPeerPhysicalFailure(errors.Join(physicalFailure, foreign)) || s.OwnsPeerPhysicalFailure(syscall.EPIPE) {
		t.Fatal("unowned or mixed error accepted")
	}
	if s.Close() != first || !errors.Is(first, syscall.EPIPE) {
		t.Fatal("original result changed", first)
	}
}

func TestTerminalFailureStageCloseProvenanceCannotBorrowAnotherWrite(t *testing.T) {
	failed := func(closeCause error, write bool) *Session {
		physical := newLifecycleConn(false)
		physical.closeFailure = closeCause
		s := New(t.Context(), physical, time.Now().Add(time.Minute), 32<<20, nil, false, &Budget{maximum: 64 << 20}, nil)
		if write {
			physical.partial = syscall.EPIPE
			l := lifecycleLane(t, s, 1)
			l.openEmitted = true
			if err := l.Close(); !errors.Is(err, syscall.EPIPE) {
				t.Fatal(err)
			}
		}
		first := s.Close()
		if first == nil || s.Close() != first {
			t.Fatal("physical result was discarded or replaced", first)
		}
		return s
	}
	closeOnly := failed(syscall.EPIPE, false)
	if TerminalFailureStage(closeOnly.PhysicalFailure()) != "terminal" {
		t.Fatal("close-only failure invented actual write provenance")
	}
	foreign := errors.New("unrelated physical close failed")
	mixed := failed(foreign, true)
	if err := mixed.PhysicalFailure(); TerminalFailureStage(err) != "terminal" || !errors.Is(err, foreign) {
		t.Fatal("foreign close hidden behind peer write", err)
	}
	other := failed(nil, true)
	distinct := errors.Join(other.PhysicalFailure(), closeOnly.PhysicalFailure())
	writeOwner, closeOwner := other.physicalOwner(), closeOnly.physicalOwner()
	if TerminalFailureStage(distinct) != "terminal" {
		t.Fatal("another owner supplied close's write witness", distinct)
	}
	runtime.GC()
	runtime.GC()
	if writeOwner.Value() != nil || closeOwner.Value() != nil {
		t.Fatal("physical errors retained their sessions")
	}
	if TerminalFailureStage(distinct) != "terminal" {
		t.Fatal("collected owners became interchangeable", distinct)
	}
	valid := failed(syscall.EPIPE, true)
	nested := fmt.Errorf("receiving: %w", errors.Join(valid.PhysicalFailure(), fmt.Errorf("release: %w", foreign)))
	if TerminalFailureStage(nested) != "terminal" || !errors.Is(nested, foreign) {
		t.Fatal("nested foreign leaf was discarded", nested)
	}
}

func TestNestedCloseRetainsActualLowerWriteOwner(t *testing.T) {
	physical := newLifecycleConn(false)
	physical.partial = syscall.EPIPE
	parent := New(t.Context(), physical, time.Now().Add(time.Minute), 32<<20, nil, false, &Budget{maximum: 64 << 20}, nil)
	defer parent.Close()
	lower := lifecycleLane(t, parent, 1)
	lower.openEmitted = true
	child := New(t.Context(), transport.Retain(lower), lower.end, 32<<20, nil, false, &Budget{maximum: 64 << 20}, nil)
	first := child.Close()
	if !errors.Is(first, syscall.EPIPE) || child.Close() != first {
		t.Fatal("nested Close lost or replaced actual lower write failure", first)
	}
	var write *physicalWriteFailure
	if !errors.As(child.PhysicalFailure(), &write) || write.owner != parent.physicalOwner() {
		t.Fatal("nested Close did not retain actual lower write owner", child.PhysicalFailure())
	}
	parent.Close()
	var retained *physicalWriteFailure
	if !errors.As(parent.PhysicalFailure(), &retained) || retained != write {
		t.Fatal("nested Close replaced the lower owner's actual witness")
	}
	if upperClose, ok := errors.AsType[*physicalCloseFailure](child.PhysicalFailure()); ok {
		t.Fatal("borrower Close minted a physical socket-close witness", upperClose)
	}
	if TerminalFailureStage(child.PhysicalFailure()) != "peer-retired-write" {
		t.Fatal("nested borrower close invented another physical owner", child.PhysicalFailure())
	}
	if len(physical.output) != 3 {
		t.Fatal("control did not enter actual partial physical output", len(physical.output))
	}
}
