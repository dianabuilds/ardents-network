package join

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	framing "github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
)

// limitedStream is the isolated holder's admitted JOIN stream. Its methods
// are supplied only by the join_limits profile; serving Joined values leave
// it nil and use the framing Session/Lane directly.
type limitedStream interface {
	net.Conn
	ObserveParentFunding(framing.ReadFunding)
	CloseWrite() error
	Finish() error
	CloseGraceful(time.Time) error
	Wait() (uint64, error)
	Seal()
	InterruptIO() error
	RecordWriteLimit() int
	RetainTLSBatch() ([]byte, func(), error)
	DecodedPeerClose() (framing.PeerClose, error)
	CleanupResult() error
}

// Joined is one protected physical stream, not an authenticated Service
// Connection. The original acquisition remains held until Close joins all
// framing and lower-channel borrowers.
type Joined struct {
	fund          func(context.Context) error
	trafficReady  func() bool
	funding       *trafficFunding // Guarded by acquisition.mu.
	fundingSealed bool            // Guarded by acquisition.mu.
	acquisition   *Acquisition
	session       *framing.Session
	lane          *framing.Lane
	limited       limitedStream
	parent        interface {
		CloseParent() error
		ParentCleanupResult() (error, bool)
	}
	once                  sync.Once
	result                error
	retiring, watcherDone chan struct{}
	stopOnce              sync.Once
	terminal              error
	cleanup               error
	end                   time.Time // Immutable actual admitted child lifetime.
	setupEnd              time.Time
	side                  uint8
	retirementDisposition atomic.Uint32
	secretDigest, intent  [32]byte // Local commitments, never a shared tracing identity.
}

const (
	retirementUnselected uint32 = iota
	retirementFailed
	retirementSelected
)

func (j *Joined) CheckResponderScope(scope *prefix.ResponderScope) error {
	if err := j.checkPublished(); err != nil {
		return err
	}
	if err := j.acquisition.checkLocal(); err != nil {
		return err
	}
	borrow, ok := j.acquisition.borrows.(*prefix.ResponderJoinBorrow)
	if !ok {
		return errors.New("JOIN has no original scoped Responder")
	}
	// CheckScope observes the exact borrowed physical pair. Keep the
	// acquisition and caller fences around that single complete observation.
	return errors.Join(borrow.CheckScope(scope), j.acquisition.checkLocal())
}

// CheckSourceCaller matches this exact acquisition, original Source, caller,
// profile and bounds. A full observation covers the same retained leg on
// both sides. Only the TLS borrower uses the local match alone, paired with
// Read/Write, which observe that acquisition before and after physical I/O.
func (j *Joined) CheckSourceCaller(scope *prefix.SourceScope, caller context.Context, network, profile [32]byte, end time.Time, observe bool) error {
	if j == nil || j.acquisition == nil || !j.profilePresent() {
		return errors.New("route JOIN original stream unavailable")
	}
	borrow, ok := j.acquisition.borrows.(*prefix.SourceJoinBorrow)
	if !ok {
		return errors.New("JOIN has no original scoped Source")
	}
	match := func() error {
		j.acquisition.mu.Lock()
		original := j.acquisition.stream == j
		j.acquisition.mu.Unlock()
		if !original {
			return errors.New("route JOIN original stream unavailable")
		}
		return borrow.MatchSourceCaller(scope, caller, network, profile, end)
	}
	if err := match(); err != nil || !observe {
		return err
	}
	return errors.Join(j.CheckOriginal(), match())
}

// CheckOriginal reobserves this exact acquisition; it does not authorize a
// Service or grant a new physical attempt. A copied/zero stream is unavailable.
func (j *Joined) CheckOriginal() error {
	if err := j.checkPublished(); err != nil {
		return err
	}
	return j.acquisition.current()
}

func (j *Joined) profilePresent() bool {
	return j.session != nil || j.lane != nil || j.limited != nil
}

func (j *Joined) checkPublished() error {
	if j == nil || j.acquisition == nil || !j.profilePresent() {
		return errors.New("route JOIN original stream unavailable")
	}
	j.acquisition.mu.Lock()
	original := j.acquisition.stream == j
	j.acquisition.mu.Unlock()
	if !original {
		return errors.New("route JOIN original stream unavailable")
	}
	return nil
}

// CommitOriginal reobserves the genuine parents before locking, then serializes
// a bounded local handoff with their Source/Responder seals and this exact
// acquisition. The consumer must do no observation, I/O or join in handoff.
func (j *Joined) CommitOriginal(ctx context.Context, handoff func(func() error) error) error {
	if ctx == nil || handoff == nil {
		return errors.New("route JOIN handoff unavailable")
	}
	if err := j.CheckOriginal(); err != nil {
		return err
	}
	a := j.acquisition
	return a.borrows.Publish(ctx, a.caller, a.ctx, func(checkParents func() error) error {
		a.mu.Lock()
		defer a.mu.Unlock()
		check := func() error {
			if a.self != a || a.closed || a.stream != j || !time.Now().Before(j.end) {
				return errors.New("route JOIN original handoff retired")
			}
			return errors.Join(ctx.Err(), a.caller.Err(), a.ctx.Err(), checkParents())
		}
		if err := check(); err != nil {
			return err
		}
		return handoff(check)
	})
}

// CheckSourceBinding requires the exact initial intent admitted through the
// original Source. Copied capsule facts are comparison inputs, not authority.
func (j *Joined) CheckSourceBinding(secretDigest, intent [32]byte, end, setupEnd time.Time) error {
	return j.checkBinding(1, secretDigest, intent, end, setupEnd)
}

// CheckResponderBinding requires the exact original Source-bound Responder
// intent. Neither a live opposite-side JOIN nor an extended child suffices.
func (j *Joined) CheckResponderBinding(secretDigest, intent [32]byte, end, setupEnd time.Time) error {
	return j.checkBinding(2, secretDigest, intent, end, setupEnd)
}

func (j *Joined) checkBinding(side uint8, secretDigest, intent [32]byte, end, setupEnd time.Time) error {
	if j == nil {
		return errors.New("route JOIN original stream unavailable")
	}
	if j.side != side || secretDigest == [32]byte{} || intent == [32]byte{} || j.secretDigest != secretDigest || j.intent != intent || !j.end.Equal(end) || !j.setupEnd.Equal(setupEnd) {
		return errors.New("route JOIN original intent mismatch")
	}
	// These immutable commitments have no effects. Observe the original
	// acquisition once, after all comparisons and immediately before return.
	return j.CheckOriginal()
}

// CheckLifetime refuses a Service bound beyond this exact admitted child.
// It checks a bound; it neither extends transport nor authorizes a Service.
func (j *Joined) CheckLifetime(end time.Time) error {
	if err := j.CheckOriginal(); err != nil {
		return err
	}
	if end.IsZero() || j.end.IsZero() || end.After(j.end) {
		return errors.New("service lifetime exceeds original JOIN")
	}
	return nil
}

func (j *Joined) Read(body []byte) (int, error) {
	if j == nil || j.acquisition == nil || !j.profilePresent() {
		return 0, errors.New("route JOIN original stream unavailable")
	}
	if err := j.acquisition.current(); err != nil {
		return 0, err
	}
	var n int
	var err error
	if j.limited != nil {
		if ferr := j.startLimitedFunding(); ferr != nil {
			return 0, errors.Join(ferr, j.acquisition.current())
		}
		n, err = j.limited.Read(body)
	} else if j.fund == nil {
		n, err = j.lane.Read(body)
	} else {
		n, err = j.lane.ReadFunded(body, j.creditFundingReady, j.prepareTraffic)
	}
	if current := j.acquisition.current(); current != nil {
		return 0, errors.Join(err, current)
	}
	return n, err
}

func (j *Joined) Write(body []byte) (int, error) {
	if j == nil || j.acquisition == nil || !j.profilePresent() {
		return 0, errors.New("route JOIN original stream unavailable")
	}
	if err := j.acquisition.current(); err != nil {
		return 0, err
	}
	var n int
	var err error
	if j.limited != nil {
		if ferr := j.startLimitedFunding(); ferr != nil {
			return 0, errors.Join(ferr, j.acquisition.current())
		}
		n, err = j.limited.Write(body)
	} else if j.fund == nil {
		n, err = j.lane.Write(body)
	} else {
		n, err = j.lane.WriteFunded(body, j.prepareTraffic)
	}
	return n, errors.Join(err, j.acquisition.current())
}

// RecordWriteLimit reports the largest write that fits one BYTES frame at
// the original lane's framing depth. It grants no credit or authority.
func (j *Joined) RecordWriteLimit() int {
	if j == nil {
		return 0
	}
	if j.limited != nil {
		return j.limited.RecordWriteLimit()
	}
	return j.lane.RecordWriteLimit()
}

// RetainTLSBatch borrows the buffer already reserved by this exact JOIN.
func (j *Joined) RetainTLSBatch() ([]byte, func(), error) {
	if j == nil {
		return nil, nil, net.ErrClosed
	}
	if j.limited != nil {
		return j.limited.RetainTLSBatch()
	}
	return j.lane.RetainJoinBatch()
}

func (j *Joined) CloseWrite() error {
	if j == nil || j.acquisition == nil || !j.profilePresent() {
		return errors.New("route JOIN original stream unavailable")
	}
	if err := j.acquisition.current(); err != nil {
		return err
	}
	if j.limited != nil {
		return errors.Join(j.limited.CloseWrite(), j.acquisition.current())
	}
	return errors.Join(j.lane.CloseWrite(), j.acquisition.current())
}

func (j *Joined) Close() error { return j.acquisition.Close() }

// CloseAfterTerminal seals traffic funding after the initiator's completed
// Service exchange. A selected ADMIT can receive its original ACK before
// voluntary cancellation retires that parent. No subsequent ADMIT may start.
func (j *Joined) CloseAfterTerminal() error {
	a := j.acquisition
	a.mu.Lock()
	if a.stream != j {
		a.mu.Unlock()
		return errors.New("route JOIN original stream unavailable")
	}
	j.fundingSealed = true
	attempt := j.funding
	a.mu.Unlock()
	if attempt != nil {
		attempt.request.Seal(time.Now().Add(time.Second))
	}
	return a.Close()
}

// MarkFailedRetirement denies a clean terminal for this exact original child.
// It performs no I/O and grants no accepting state; Close still joins all of
// its original resources under the admitted bounds. A copied Joined cannot
// change the terminal disposition of the original acquisition.
func (j *Joined) MarkFailedRetirement() error {
	if j == nil || j.acquisition == nil || j.acquisition.self != j.acquisition {
		return errors.New("route JOIN original acquisition absent")
	}
	a := j.acquisition
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stream != j || a.closed {
		return errors.New("route JOIN failed retirement belongs to another child")
	}
	if j.retirementDisposition.CompareAndSwap(retirementUnselected, retirementFailed) || j.retirementDisposition.Load() == retirementFailed {
		return nil
	}
	return errors.New("route JOIN terminal disposition already selected")
}
func (j *Joined) LocalAddr() net.Addr {
	if j.limited != nil {
		return j.limited.LocalAddr()
	}
	return j.lane.LocalAddr()
}
func (j *Joined) RemoteAddr() net.Addr {
	if j.limited != nil {
		return j.limited.RemoteAddr()
	}
	return j.lane.RemoteAddr()
}
func (j *Joined) SetDeadline(t time.Time) error {
	if j.limited != nil {
		return j.limited.SetDeadline(t)
	}
	return j.lane.SetDeadline(t)
}
func (j *Joined) SetReadDeadline(t time.Time) error {
	if j.limited != nil {
		return j.limited.SetReadDeadline(t)
	}
	return j.lane.SetReadDeadline(t)
}
func (j *Joined) SetWriteDeadline(t time.Time) error {
	if j.limited != nil {
		return j.limited.SetWriteDeadline(t)
	}
	return j.lane.SetWriteDeadline(t)
}

// InterruptIO interrupts only this original child. Already stopped framing
// requires no new physical deadline operation; its retained failures still
// belong to the subsequent joined cleanup result.
func (j *Joined) InterruptIO() error {
	if j == nil || j.acquisition == nil || !j.profilePresent() {
		return errors.New("route JOIN original stream unavailable")
	}
	if j.limited != nil {
		return j.limited.InterruptIO()
	}
	return j.lane.InterruptIO()
}

// CleanupResult observes this exact acquisition after all physical work and
// returns have joined. EOF/refusal are retained by Close as work outcomes;
// actual owned write/close failures remain in this separate cleanup result.
// Neither this receipt nor a nil cleanup result grants a new JOIN or Service.
func (j *Joined) CleanupResult() (error, bool) {
	if j == nil || j.acquisition == nil || j.acquisition.self != j.acquisition || j.acquisition.done == nil {
		return nil, false
	}
	select {
	case <-j.acquisition.done:
		if j.acquisition.stream != j {
			return nil, false
		}
		return j.acquisition.cleanup, true
	default:
		return nil, false
	}
}

// Synchronous effect seal contains no I/O or waits. The watcher then interrupts
// and joins the already selected writer; scheduling it is not revocation.
func (j *Joined) seal() {
	if j.limited != nil {
		j.limited.Seal()
		return
	}
	j.lane.Seal()
}

func (j *Joined) closePhysical() error {
	j.once.Do(func() {
		j.stopOnce.Do(func() { close(j.retiring) })
		<-j.watcherDone
		funding := j.joinFunding()
		if j.limited != nil {
			terminal := j.terminal
			if terminal == nil || onlyEOF(terminal) {
				terminal = nil
			}
			parent := j.parent.CloseParent()
			parentCleanup, complete := j.parent.ParentCleanupResult()
			if !complete {
				parentCleanup = errors.Join(parentCleanup, errors.New("original JOIN parent cleanup did not join"))
			}
			j.cleanup = errors.Join(j.limited.CleanupResult(), parentCleanup)
			if terminal != nil {
				terminal = fmt.Errorf("JOIN terminal retirement: %w", terminal)
			}
			if parent != nil {
				parent = fmt.Errorf("JOIN parent retirement: %w", parent)
			}
			j.result = errors.Join(terminal, parent, funding)
			return
		}
		if j.terminal == nil {
			// Sending local CLOSE does not prove the pair's opposite writer
			// joined. Read its authenticated terminal before retiring the lower
			// lane; otherwise that retirement races the peer's pending CLOSE.
			j.terminal = j.session.WaitTerminal(time.Now().Add(time.Second))
		}
		terminal, session, parent := j.terminal, j.session.Close(), j.parent.CloseParent()
		parentCleanup, complete := j.parent.ParentCleanupResult()
		if !complete {
			parentCleanup = errors.Join(parentCleanup, errors.New("original JOIN parent cleanup did not join"))
		}
		j.cleanup = errors.Join(j.session.PhysicalFailure(), parentCleanup)
		if terminal != nil {
			terminal = fmt.Errorf("JOIN terminal retirement: %w", terminal)
		}
		if session != nil {
			session = fmt.Errorf("JOIN record-owner retirement: %w", session)
		}
		if parent != nil {
			parent = fmt.Errorf("JOIN parent retirement: %w", parent)
		}
		j.result = errors.Join(terminal, session, parent, funding)
	})
	return j.result
}

func onlyEOF(err error) bool {
	if err == nil {
		return false
	}
	switch e := err.(type) {
	case interface{ Unwrap() []error }:
		children := e.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !onlyEOF(child) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return onlyEOF(e.Unwrap())
	default:
		return err == io.EOF
	}
}

func (j *Joined) watch(caller context.Context) {
	defer close(j.watcherDone)
	select {
	case <-j.retiring:
	case <-j.acquisition.ctx.Done():
	case <-caller.Done():
	}
	// Seal writes and interrupt/join any selected writer before terminal output.
	// Selection and a failed-retirement marker have one atomic ordering.
	// A later marker cannot claim to change a terminal already being written.
	if j.limited != nil {
		if j.retirementDisposition.Swap(retirementSelected) == retirementFailed {
			j.terminal = j.limited.Close()
		} else {
			j.terminal = j.limited.CloseGraceful(framing.MinDeadline(j.end, time.Now().Add(time.Second)))
		}
		return
	}
	if j.retirementDisposition.Swap(retirementSelected) == retirementFailed {
		j.terminal = j.lane.CloseRefused()
	} else {
		j.terminal = j.lane.Close()
	}
}

var _ net.Conn = (*Joined)(nil)
