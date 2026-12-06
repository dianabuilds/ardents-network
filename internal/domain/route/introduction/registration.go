package introduction

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/prefix"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

// RegistrationConfig retains the selected exact delivery duty, transport
// revision and original expiry. It grants no Publication or Service authority.
type RegistrationConfig struct {
	Duty     network.RetainedDuty
	Revision uint64
	Deadline time.Time
}

// HolderRegistration retains the holder side of one channel-owned slot.
// Its reader, owning
// withdrawal and physical termination share the immutable original lifetime.
// Close joins every borrower and retains the same result on repeated calls.
type HolderRegistration struct {
	self            *HolderRegistration
	borrow          *prefix.Borrow
	conn            net.Conn
	terminal        *prefix.IntroductionChannel
	request         Request
	receipt         Receipt
	ctx             context.Context
	caller          context.Context
	cancel          context.CancelFunc
	check           func() error
	observationTurn chan struct{}
	observationMu   sync.Mutex
	observedAt      time.Time // Scheduling only; never an accepting authority result.

	mu                                              sync.Mutex
	pending                                         [32]byte
	withdrawing, stopped                            bool
	failure, physicalErr, withdrawErr, result       error
	reply                                           chan error
	readerDone, watcherDone, physicalDone, retiring chan struct{}
	withdrawal                                      sync.WaitGroup
	writer                                          sync.Mutex
	deliveryQueue                                   chan *Delivery
	deliveries                                      map[uint32]*Delivery
	deliveryNonces                                  map[[32]byte]bool
	deliveryStarts                                  []time.Time
	deliveryLane                                    uint32
	deliveryUsed                                    uint64
	deliveryUsers                                   sync.WaitGroup
	deliveryErr                                     error
	once                                            sync.Once
	cleanupErr                                      error
	cleanupJoined                                   atomic.Bool
}

// Register reaches a selected Introduction duty through this retained Domain4
// Entry/Interior prefix and presents genuine class3 Stock on fresh inner TLS.
func Register(ctx context.Context, p *prefix.Prefix, config RegistrationConfig) (_ *HolderRegistration, result error) {
	if p == nil || ctx == nil || config.Revision == 0 || config.Deadline != config.Deadline.UTC().Truncate(time.Second) || !time.Now().Before(config.Deadline) || config.Deadline.After(time.Now().Add(admission.RegistrationClass.Lifetime())) {
		return nil, errors.New("route registration bounds invalid")
	}
	if end, exists := ctx.Deadline(); exists && config.Deadline.After(end) {
		return nil, errors.New("route registration exceeds caller bound")
	}
	t, err := p.OpenIntroductionChannel(ctx, config.Duty, config.Deadline)
	if err != nil {
		return nil, err
	}
	defer func() {
		if result != nil {
			result = errors.Join(result, t.CloseSetup())
		}
		t.FinishSetup()
	}()
	child, cancel, check := t.Context(), t.Cancel, t.Check
	secured := t.Stream()
	created := time.Now()
	request := Request{Revision: config.Revision, Expiry: config.Deadline}
	if _, err := rand.Read(request.Nonce[:]); err != nil {
		return nil, err
	}
	if _, err := rand.Read(request.Slot[:]); err != nil {
		return nil, err
	}
	body, err := EncodeRequest(request)
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	if err := ardp.WriteFrame(secured, ardp.Frame{Kind: ardp.KindOperation, Body: body}); err != nil {
		return nil, err
	}
	frame, err := ardp.ReadFrame(secured)
	if err != nil {
		return nil, err
	}
	status, err := DecodeResult(frame.Body, request.Nonce)
	if err != nil || frame.Kind != ardp.KindResult || frame.Lane != 0 || status != 0 {
		return nil, errors.Join(errors.New("route registration refused"), err)
	}
	if err := check(); err != nil {
		return nil, err
	}
	if err := errors.Join(ctx.Err(), child.Err()); err != nil {
		return nil, err
	}
	if err := t.StopOpening(); err != nil {
		return nil, err
	}
	r := &HolderRegistration{conn: secured, terminal: t, request: request, ctx: child, caller: ctx, cancel: cancel, check: check, reply: make(chan error, 1), readerDone: make(chan struct{}), watcherDone: make(chan struct{}), physicalDone: make(chan struct{}), retiring: make(chan struct{})}
	r.self = r
	r.deliveryQueue = make(chan *Delivery, 16)
	r.deliveries = make(map[uint32]*Delivery)
	r.deliveryNonces = make(map[[32]byte]bool)
	r.deliveryUsed = role.AdmissionWireBytes + registrationExchangeBytes
	r.receipt = Receipt{owner: r, facts: RegistrationFacts{Network: config.Duty.Epoch.Network, Profile: t.ProfileDigest(), Node: config.Duty.NodeID, Slot: request.Slot, Revision: request.Revision, Created: created, Expiry: request.Expiry, Acknowledgement: sha256.Sum256(frame.Body)}}
	r.borrow = t.Borrow(func() { r.stop(nil) }, func() error {
		_ = r.Close()
		cleanup, complete := r.CleanupResult()
		if !complete {
			return errors.Join(cleanup, errors.New("original registration cleanup did not join"))
		}
		return cleanup
	}, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return !r.stopped
	})
	context.AfterFunc(child, r.interruptPhysical)
	go r.read()
	go r.watch()
	if err := t.Publish(r.borrow); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	if err := errors.Join(ctx.Err(), child.Err()); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
}

// RegistrationFacts are detached public facts of the actual REGISTER. They
// grant neither a live registration nor Descriptor acknowledgement/readiness.
// Created precedes REGISTER output; ACK delay never moves the refresh origin.
type RegistrationFacts struct {
	Network, Profile, Node, Slot [32]byte
	Revision                     uint64
	Created, Expiry              time.Time
	Acknowledgement              [32]byte
}

// Receipt retains the immutable original channel identity. Only a completed
// genuine REGISTER can produce one. Copies do not prolong its lifetime.
type Receipt struct {
	owner *HolderRegistration
	facts RegistrationFacts
}

// ErrRegistrationRetired means the receipt check observed the original
// registration's stop. Failure to observe its duty or caller is returned separately.
var ErrRegistrationRetired = errors.New("route registration unavailable")

func (receipt Receipt) Facts() RegistrationFacts { return receipt.facts }

// CommitReceipt fences a short local handoff after a fresh CheckReceipt. Stop
// and Withdraw share this registration's mutex with the handoff. The callback
// must not reenter the registration, perform I/O or wait for physical cleanup.
func (r *HolderRegistration) CommitReceipt(receipt Receipt, handoff func() error) error {
	if r == nil || r.self != r || receipt.owner != r || receipt != r.receipt || handoff == nil {
		return errors.New("route registration receipt differs")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.receiptCurrentLocked(); err != nil {
		return err
	}
	return handoff()
}

// Receipt checks the original channel before handing out its public binding.
// The consumer must CheckReceipt again at its own effects and handoffs.
func (r *HolderRegistration) Receipt() (Receipt, error) {
	if r == nil {
		return Receipt{}, errors.New("route registration unavailable")
	}
	receipt := r.receipt
	if err := r.CheckReceipt(receipt); err != nil {
		return Receipt{}, err
	}
	return receipt, nil
}

// CheckReceipt reobserves the genuine original Prefix/duty/caller and then
// synchronously checks withdrawal, retirement and expiry. No domain lock is
// held during Network observation. A detached Facts value cannot pass it.
func (r *HolderRegistration) CheckReceipt(receipt Receipt) error {
	if r == nil || receipt.owner != r || receipt != r.receipt || r.check == nil || r.ctx == nil {
		return errors.New("route registration receipt differs")
	}
	r.mu.Lock()
	stopped, withdrawing := r.stopped, r.withdrawing
	r.mu.Unlock()
	if stopped {
		return ErrRegistrationRetired
	}
	if withdrawing {
		return errors.New("route registration unavailable")
	}
	if err := r.checkOriginal(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.receiptCurrentLocked()
}

func (r *HolderRegistration) receiptCurrentLocked() error {
	if r.stopped {
		return ErrRegistrationRetired
	}
	if r.withdrawing || !time.Now().Before(r.receipt.facts.Expiry) {
		return errors.New("route registration unavailable")
	}
	return errors.Join(r.caller.Err(), r.ctx.Err())
}

func (r *HolderRegistration) interruptPhysical() {
	defer close(r.physicalDone)
	// Seal before interrupting the idle reader. An owning successful stop
	// already retained its outcome before canceling the private terminal.
	// Otherwise the original child may have lost its parent while the
	// registration caller remains live; that interruption is still failure.
	r.stop(errors.Join(r.caller.Err(), r.ctx.Err()))
	err := r.conn.Close()
	r.mu.Lock()
	r.physicalErr = err
	r.mu.Unlock()
}

func (r *HolderRegistration) stop(cause error) {
	r.mu.Lock()
	if !r.stopped {
		if cause == nil && r.caller != nil {
			cause = r.caller.Err()
		}
		r.stopped = true
		r.failure = cause
		close(r.retiring)
	}
	r.mu.Unlock()
	r.cancel()
	if r.borrow != nil {
		r.borrow.ChangedActivity()
	}
}

func (r *HolderRegistration) watch() {
	defer close(r.watcherDone)
	// A slow original-owner observation must not leave an overdue tick that
	// immediately starts another scan ahead of delivery/effect checks.
	observation := time.NewTimer(100 * time.Millisecond)
	defer observation.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-observation.C:
			remaining, err := r.checkSupervision()
			if err != nil {
				r.stop(err)
				return
			}
			observation.Reset(remaining)
		}
	}
}

// checkOriginal always observes authority. Only successful completion starts
// the existing idle-supervision interval; no caller reuses its result.
func (r *HolderRegistration) checkOriginal() error {
	turn := r.observationQueue()
	<-turn
	defer func() { turn <- struct{}{} }()
	return r.observeOriginal()
}

func (r *HolderRegistration) observationQueue() chan struct{} {
	r.observationMu.Lock()
	defer r.observationMu.Unlock()
	if r.observationTurn == nil {
		r.observationTurn = make(chan struct{}, 1)
		r.observationTurn <- struct{}{}
	}
	return r.observationTurn
}

// Only periodic supervision may use a completed-check timestamp. Recheck it
// after joining any earlier observation; foreground callers always observe.
// This observation gate owns no registration state or accepting result.
func (r *HolderRegistration) checkSupervision() (time.Duration, error) {
	turn := r.observationQueue()
	<-turn
	defer func() { turn <- struct{}{} }()
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	r.observationMu.Lock()
	remaining := time.Until(r.observedAt.Add(100 * time.Millisecond))
	r.observationMu.Unlock()
	if remaining > 0 {
		return remaining, nil
	}
	return 100 * time.Millisecond, r.observeOriginal()
}

func (r *HolderRegistration) observeOriginal() error {
	if err := r.check(); err != nil {
		return err
	}
	r.observationMu.Lock()
	r.observedAt = time.Now()
	r.observationMu.Unlock()
	return nil
}

func (r *HolderRegistration) read() {
	defer close(r.readerDone)
	defer r.abortDeliveries()
	for {
		frame, err := ardp.ReadFrame(r.conn)
		if err != nil {
			r.stop(err)
			return
		}
		if frame.Kind == ardp.KindOperation && frame.Lane != 0 {
			if err := r.receiveDelivery(frame); err != nil {
				r.stop(err)
				return
			}
			continue
		}
		if frame.Kind == ardp.KindClose && frame.Lane != 0 {
			if err := r.closeDelivery(frame); err != nil {
				r.stop(err)
				return
			}
			continue
		}
		r.mu.Lock()
		nonce, withdrawing := r.pending, r.withdrawing
		r.mu.Unlock()
		status, err := DecodeResult(frame.Body, nonce)
		if !withdrawing || frame.Kind != ardp.KindResult || frame.Lane != 0 || status != 0 || err != nil {
			err = errors.Join(errors.New("route withdrawal result differs"), err)
		}
		if err == nil {
			err = r.checkOriginal()
		}
		if err == nil {
			// A matching ACK does not join the peer. The sole reader retains
			// the original terminal while both TLS and lower EOF complete,
			// before cancellation can interrupt the receiving withdrawal.
			r.writer.Lock()
			err = r.terminal.FinishExchange()
			r.writer.Unlock()
		}
		r.reply <- err
		r.stop(err)
		return
	}
}

// ErrWithdrawalUnavailable is the original stopped or already withdrawing
// Registration's refusal. It proves neither a withdrawal ACK nor physical join.
var ErrWithdrawalUnavailable = errors.New("route withdrawal unavailable")

// Withdraw sends one fresh owning request and joins physical retirement before
// returning the original result. Cancellation never authorizes another attempt.
func (r *HolderRegistration) Withdraw(ctx context.Context) error {
	if r == nil || ctx == nil {
		return errors.New("route registration unavailable")
	}
	r.mu.Lock()
	if r.stopped || r.withdrawing {
		r.mu.Unlock()
		return ErrWithdrawalUnavailable
	}
	r.withdrawing = true
	request := Request{Slot: r.request.Slot, Revision: r.request.Revision, Withdraw: true}
	_, err := rand.Read(request.Nonce[:])
	r.pending = request.Nonce
	r.withdrawal.Add(1)
	r.mu.Unlock()
	callerDone := make(chan struct{})
	stopCaller := context.AfterFunc(ctx, func() {
		defer close(callerDone)
		r.stop(ctx.Err())
	})
	// Completion joins cancellation and retains the original caller result
	// before publishing physical completion. A concurrent Close waits for this
	// entire withdrawal, including ACK and caller handoff, not just its write.
	finish := func(err error) error {
		if !stopCaller() {
			<-callerDone
		}
		err = errors.Join(err, ctx.Err())
		r.mu.Lock()
		r.withdrawErr = errors.Join(r.withdrawErr, err)
		r.mu.Unlock()
		if err != nil {
			r.stop(err)
		}
		r.withdrawal.Done()
		return errors.Join(err, r.Close())
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = errors.Join(r.checkOriginal(), ctx.Err())
	}
	if err == nil {
		var body []byte
		body, err = EncodeRequest(request)
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			r.writer.Lock()
			err = errors.Join(ctx.Err(), r.checkOriginal())
			if err == nil {
				err = ardp.WriteFrame(r.conn, ardp.Frame{Kind: ardp.KindOperation, Body: body})
			}
			r.writer.Unlock()
		}
		if err == nil {
			err = ctx.Err()
		}
	}
	if err != nil {
		return finish(err)
	}
	select {
	case err = <-r.reply:
	case <-r.ctx.Done():
		select {
		case err = <-r.reply:
		default:
			err = r.ctx.Err()
		}
	}
	return finish(err)
}

// Done signals retirement. The work owner must call Close to retrieve the
// joined result before releasing its roots or declaring withdrawal completed.
func (r *HolderRegistration) Done() <-chan struct{} { return r.retiring }

// Slot is the opaque exact receiving slot. Possession of this transport result
// does not authorize publication or make a Service ready.
func (r *HolderRegistration) Slot() [32]byte { return r.request.Slot }

// Stop seals this original registration and interrupts its physical work
// without joining it. The owner must still call Close before returning any
// resources. An already canceled original caller remains a retained failure.
func (r *HolderRegistration) Stop() {
	if r != nil {
		r.stop(nil)
	}
}

func (r *HolderRegistration) Close() error {
	if r == nil {
		return nil
	}
	r.once.Do(func() {
		r.stop(nil)
		r.terminal.JoinCaller()
		<-r.readerDone
		<-r.watcherDone
		<-r.physicalDone
		r.withdrawal.Wait()
		r.mu.Lock()
		queued := make([]*Delivery, 0, len(r.deliveries))
		for _, delivery := range r.deliveries {
			if !delivery.claimed {
				queued = append(queued, delivery)
			}
		}
		r.mu.Unlock()
		for _, delivery := range queued {
			delivery.Close()
		}
		r.deliveryUsers.Wait()
		r.terminal.FinishParent()
		r.mu.Lock()
		r.result = errors.Join(r.failure, r.physicalErr, r.withdrawErr, r.deliveryErr)
		r.mu.Unlock()
		cleanup, complete := r.terminal.CleanupResult()
		if !complete {
			cleanup = errors.Join(cleanup, errors.New("original Introduction parent cleanup did not join"))
		}
		r.cleanupErr = cleanup
		r.borrow.ReturnJoined()
		r.cleanupJoined.Store(true)
	})
	return r.result
}

// CleanupResult observes the original registration after its readers, writers,
// delivery users and parent return have joined. Work/refusal/withdrawal results
// remain with Close; actual lower output/deadline failures remain physical.
func (r *HolderRegistration) CleanupResult() (error, bool) {
	if r == nil || r.self != r || !r.cleanupJoined.Load() {
		return nil, false
	}
	return r.cleanupErr, true
}
