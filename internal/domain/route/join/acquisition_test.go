package join

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
)

// A failed setup's work refusal is distinct from its actual pipe close. This
// control supplies no admitted channel, authentication or successful JOIN.
type setupWorkRetirement struct {
	conn    net.Conn
	work    error
	once    sync.Once
	cleanup error
	joined  atomic.Bool
}

func (retirement *setupWorkRetirement) CloseSetup() error {
	retirement.once.Do(func() {
		retirement.cleanup = retirement.conn.Close()
		retirement.joined.Store(true)
	})
	return errors.Join(retirement.work, retirement.cleanup)
}

func (retirement *setupWorkRetirement) SetupCleanupResult() (error, bool) {
	if !retirement.joined.Load() {
		return nil, false
	}
	return retirement.cleanup, true
}

func TestAcquisitionUnpublishedSetupWorkRefusalDoesNotFailPrefixCleanup(t *testing.T) {
	local, peer := net.Pipe()
	t.Cleanup(func() { _ = local.Close(); _ = peer.Close() })
	claim := new(acquisitionLifetimeClaim)
	var joinedOriginal func() error
	owner, err := startAcquisition(t.Context(), func(_ func(), join func() error) (joinClaim, error) {
		joinedOriginal = join
		return claim, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	work := errors.New("original unpublished setup work refused")
	retirement := &setupWorkRetirement{conn: local, work: work}
	if err := owner.cleanupJoin(nil, retirement); !errors.Is(err, work) {
		t.Fatal("original refused setup outcome lost", err)
	}
	if err := joinedOriginal(); err != nil {
		t.Fatal("setup work refusal became Prefix physical cleanup failure", err)
	}
	if err := owner.Close(); !errors.Is(err, work) || claim.returns.Load() != 1 {
		t.Fatal("original work refusal or once-only return lost", err, claim.returns.Load())
	}
	if cleanup, joined := owner.CleanupResult(); !joined || cleanup != nil {
		t.Fatal("original joined cleanup included an unsuccessful setup", cleanup, joined)
	}
}

// A local lifetime control cannot supply successful authority or physical JOIN.
// Exact pair identity/claims/lock ordering are tested by their Prefix owner.
type acquisitionLifetimeClaim struct {
	returns   atomic.Int32
	local     func() error
	recipient func() error
}

func TestAcquisitionSealRetainsCancellationBeforeContextInterrupt(t *testing.T) {
	a, err := startAcquisition(t.Context(), func(func(), func() error) (joinClaim, error) {
		return new(acquisitionLifetimeClaim), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	// This is the state published by stop before it seals the physical lane
	// and cancels the context. Neither physical retirement nor a new effect
	// is claimed by this local refusal.
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	err = a.checkLocal()
	if !errors.Is(err, net.ErrClosed) || !errors.Is(err, context.Canceled) || a.ctx.Err() != nil {
		t.Fatal("sealed acquisition lost its original cancellation", err, a.ctx.Err())
	}
}

func (b *acquisitionLifetimeClaim) CheckLocal() error {
	if b.local != nil {
		return b.local()
	}
	return nil
}
func (b *acquisitionLifetimeClaim) CheckOriginal() error {
	return errors.New("no authenticated original Prefix fixture")
}
func (b *acquisitionLifetimeClaim) WaitRetirement(ctx context.Context) { <-ctx.Done() }
func (b *acquisitionLifetimeClaim) CheckRecipient(network.RetainedDuty, time.Time) error {
	if b.recipient != nil {
		return b.recipient()
	}
	return errors.New("no authenticated recipient fixture")
}
func (b *acquisitionLifetimeClaim) OpenChannel(context.Context, context.Context, network.RetainedDuty, time.Time, time.Time, time.Time) (*prefix.JoinChannel, uint8, error) {
	return nil, 0, errors.New("no successful channel fixture")
}
func (b *acquisitionLifetimeClaim) Publish(_ context.Context, _ context.Context, _ context.Context, handoff func(func() error) error) error {
	return handoff(b.CheckLocal)
}
func (b *acquisitionLifetimeClaim) ReturnJoined() { b.returns.Add(1) }
func lifetimeAcquisition(t *testing.T, ctx context.Context) (*Acquisition, *acquisitionLifetimeClaim) {
	t.Helper()
	claim := new(acquisitionLifetimeClaim)
	a, err := startAcquisition(ctx, func(func(), func() error) (joinClaim, error) { return claim, nil })
	if err != nil {
		t.Fatal(err)
	}
	return a, claim
}

// A failed recipient observation supplies no authority or physical channel.
// Even when caller cancellation has no Done notification, both causes survive
// the observation and the exact borrow remains held until its owner closes.
func TestAcquisitionRecipientRefusalRetainsOriginalCaller(t *testing.T) {
	caller := &handoffDeferredCaller{Context: context.Background()}
	a, claim := lifetimeAcquisition(t, caller)
	defer a.Close()
	failure := errors.New("original recipient observation failed")
	var called bool
	claim.recipient = func() error {
		called = true
		caller.canceled.Store(true)
		return failure
	}
	end := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	_, err := a.Join(t.Context(), Config{Secret: [32]byte{1}, Context: [32]byte{2}, Deadline: end, SetupDeadline: end.Add(-30 * time.Second)})
	if !called || !errors.Is(err, failure) || !errors.Is(err, context.Canceled) || claim.returns.Load() != 0 {
		t.Fatal("recipient refusal lost original caller or returned its live borrow", called, err, claim.returns.Load())
	}
}

func TestAcquisitionLocalFenceRetainsOriginalCancellation(t *testing.T) {
	for _, original := range []bool{false, true} {
		t.Run(map[bool]string{false: "operation", true: "original-caller"}[original], func(t *testing.T) {
			caller := &handoffDeferredCaller{Context: context.Background()}
			a, claim := lifetimeAcquisition(t, caller)
			defer a.Close()
			claim.local = func() error {
				if original {
					// No Done notification: the caller must be checked directly
					// after the original borrow's local observation.
					caller.canceled.Store(true)
				} else {
					a.cancel()
				}
				return nil
			}
			if err := a.checkLocal(); !errors.Is(err, context.Canceled) {
				t.Fatal("local fence lost cancellation during borrow observation", err)
			}
			if claim.returns.Load() != 0 {
				t.Fatal("local refusal returned an unjoined original borrow")
			}
		})
	}
}

func TestAcquisitionCleanupReceiptRequiresOriginalReturnAndRetainsPhysicalFailure(t *testing.T) {
	a, claim := lifetimeAcquisition(t, t.Context())
	work := errors.New("failed attempt")
	physical := errors.New("owned physical close failure")
	a.setupRetirement, a.setupCleanup = errors.Join(work, physical), physical
	entered, release := make(chan struct{}), make(chan struct{})
	a.completion = func(error) { close(entered); <-release }
	result := make(chan error, 1)
	go func() { result <- a.Close() }()
	<-entered
	if err, joined := a.CleanupResult(); joined || err != nil || claim.returns.Load() != 1 {
		t.Fatal("unfinished original completion supplied a joined cleanup receipt", err, joined)
	}
	close(release)
	if err := <-result; !errors.Is(err, work) || !errors.Is(err, physical) {
		t.Fatal("retirement erased work or physical failure", err)
	}
	if err, joined := a.CleanupResult(); !joined || !errors.Is(err, physical) || errors.Is(err, work) {
		t.Fatal("cleanup receipt conflated work failure with physical cleanup", err, joined)
	}
}

func TestJoinPublicAcquisitionRefusesMissingOriginalAndConsumesFailedAttempt(t *testing.T) {
	for _, acquire := range []func(context.Context, *prefix.Prefix) (*Acquisition, error){AcquireSourceJoin, AcquireResponderJoin} {
		if got, err := acquire(t.Context(), nil); got != nil || err == nil {
			t.Fatal("missing original role produced an acquisition")
		}
	}
	a, claim := lifetimeAcquisition(t, t.Context())
	defer a.Close()
	end := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	config := Config{Secret: [32]byte{1}, Context: [32]byte{2}, Deadline: end, SetupDeadline: end}
	if stream, err := a.Join(t.Context(), config); stream != nil || err == nil {
		t.Fatal("unavailable original authority produced a stream")
	}
	if stream, err := a.Join(t.Context(), config); stream != nil || err == nil || err.Error() != "route JOIN acquisition already used" {
		t.Fatal("failed original attempt could be reused", err)
	}
	if claim.returns.Load() != 0 {
		t.Fatal("failed attempt returned its original acquisition before Close")
	}
}

func TestJoinAcquisitionKeepsOriginalSourceAndJoinsOpening(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		acquisition, claim := lifetimeAcquisition(t, t.Context())
		acquisition.mu.Lock()
		acquisition.opening = make(chan struct{})
		opening := acquisition.opening
		acquisition.mu.Unlock()
		closed := make(chan error, 1)
		go func() { closed <- acquisition.Close() }()
		synctest.Wait()
		if acquisition.ctx.Err() == nil {
			t.Fatal("close did not interrupt original opening")
		}
		select {
		case <-closed:
			t.Fatal("returned acquisition before opening joined")
		default:
		}
		if claim.returns.Load() != 0 {
			t.Fatal("released original pair claim before join")
		}
		close(opening)
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
		if claim.returns.Load() != 1 {
			t.Fatal("original claim retained after join")
		}
		if err := acquisition.current(); !errors.Is(err, context.Canceled) {
			t.Fatal("retired acquisition regained authority", err)
		}
		if err := acquisition.Close(); err != nil || claim.returns.Load() != 1 {
			t.Fatal("repeated close returned original claim twice", err)
		}
	})
}

func TestJoinPublicationChecksExactOriginalCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		caller := &handoffDeferredCaller{Context: context.Background()}
		a, _ := lifetimeAcquisition(t, caller)
		defer a.Close()
		caller.canceled.Store(true)
		if err := a.publish(t.Context(), &Joined{}); err == nil {
			a.mu.Lock()
			a.stream = nil
			a.mu.Unlock()
			t.Fatal("original caller cancellation lost at publication")
		}
		a.mu.Lock()
		stream := a.stream
		a.mu.Unlock()
		if stream != nil {
			t.Fatal("canceled original caller published stream")
		}
	})
}

// The claim is a refusal/retirement control, never successful Prefix authority.
// Sharing its private fields must not let a copied public handle return it.
func TestCopiedJoinAcquisitionCannotReturnOriginalClaim(t *testing.T) {
	a, claim := lifetimeAcquisition(t, t.Context())
	defer a.Close()
	copy := &Acquisition{self: a.self, borrows: a.borrows, caller: a.caller, ctx: a.ctx, cancel: a.cancel, watchDone: a.watchDone}
	if err := copy.Close(); err == nil {
		t.Error("copied acquisition supplied joined retirement")
	}
	if a.ctx.Err() != nil || claim.returns.Load() != 0 {
		t.Error("copied acquisition canceled or returned the original Prefix claim")
	}
	if err := a.Close(); err != nil || claim.returns.Load() != 1 {
		t.Error("original acquisition did not return its own claim exactly once", err)
	}
}

type handoffDeferredCaller struct {
	context.Context
	canceled atomic.Bool
}

func (c *handoffDeferredCaller) Err() error {
	if c.canceled.Load() {
		return context.Canceled
	}
	return nil
}
