package stock

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/attempts"
)

// Owner retains one context's holder and stock. It owns no transport, worker,
// goroutine or external mutex. Open owns the journal lease; New borrows it.
type Owner struct {
	mu            sync.Mutex
	observationMu sync.Mutex
	observe       func() (admission.AuthorityFacts, time.Time, error)
	role          admission.AllocationRole
	journal       *attempts.Journal
	permission    *permission
	active        *attemptState
	preparing     *Preparation
	closed        bool
	failure       error
	floor         time.Time
	ownJournal    bool
	users         sync.WaitGroup // Admission and Close seal share mu.
	closing       chan struct{}
}

// Open owns the presentation journal lease as well as the volatile holder.
// The selected journal implementation requires an existing private Linux root.
func Open(root string, role admission.AllocationRole, observe func() (admission.AuthorityFacts, time.Time, error)) (*Owner, error) {
	return open(root, role, observe, attempts.Open)
}

// OpenRetained requires an existing presentation history; it cannot initialize
// a missing journal or infer a first creation from an empty directory.
func OpenRetained(root string, role admission.AllocationRole, observe func() (admission.AuthorityFacts, time.Time, error)) (*Owner, error) {
	return open(root, role, observe, attempts.OpenRetained)
}

func open(root string, role admission.AllocationRole, observe func() (admission.AuthorityFacts, time.Time, error), openJournal func(string, [32]byte, func() time.Time) (*attempts.Journal, error)) (*Owner, error) {
	if observe == nil || role != admission.AllocationUser && role != admission.AllocationPublisher {
		return nil, errors.New("holder observer absent")
	}
	p, now, err := observe()
	if err != nil || p.ValidateAt(now) != nil {
		return nil, errors.Join(errors.New("holder authority unavailable"), err)
	}
	j, err := openJournal(root, p.NetworkID, func() time.Time {
		current, at, err := observe()
		if err != nil || current.NetworkID != p.NetworkID {
			return time.Time{}
		}
		return at
	})
	if err != nil {
		return nil, err
	}
	o, err := New(role, observe, j)
	if err != nil {
		return nil, errors.Join(err, j.Close())
	}
	o.ownJournal = true
	o.floor = now
	return o, nil
}

func New(role admission.AllocationRole, observe func() (admission.AuthorityFacts, time.Time, error), journal *attempts.Journal) (*Owner, error) {
	if observe == nil || journal == nil || role != admission.AllocationUser && role != admission.AllocationPublisher {
		return nil, errors.New("invalid holder owner")
	}
	return &Owner{observe: observe, role: role, journal: journal}, nil
}

// beginUse retains only original operation/journal lifetime, never authority.
// External observations run outside mu; every effect rechecks local admission.
func (o *Owner) beginUse() error {
	if o == nil {
		return errors.New("holder unavailable")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || o.failure != nil || o.observe == nil {
		return errors.Join(errors.New("holder unavailable"), o.failure)
	}
	o.users.Add(1)
	return nil
}

// observeAndLock orders observations through their local commit. Foreign I/O
// never holds mu, so retirement can still deny effects immediately. Without
// this ordering a newer concurrent observation could advance floor before an
// earlier observation acquires mu, manufacturing a clock-rollback refusal.
// The caller must unlock mu after checking and applying its local transition.
func (o *Owner) observeAndLock() (admission.AuthorityFacts, time.Time, error) {
	o.observationMu.Lock()
	profile, at, err := o.observe()
	o.mu.Lock()
	o.observationMu.Unlock()
	return profile, at, err
}

// current compares freshly observed authority under mu. It performs no I/O.
func (o *Owner) current(p admission.AuthorityFacts, now time.Time, err error) (admission.AuthorityFacts, time.Time, error) {
	if o.closed || o.failure != nil {
		return admission.AuthorityFacts{}, time.Time{}, errors.Join(errors.New("holder unavailable"), o.failure)
	}
	if err != nil || now.IsZero() || now.Before(o.floor) || p.ValidateAt(now) != nil {
		return admission.AuthorityFacts{}, time.Time{}, errors.Join(errors.New("holder authority unavailable"), err)
	}
	o.floor = now
	return p, now, nil
}

func (o *Owner) Request(maxima [3]uint32) ([]byte, [32]byte, error) {
	request, err := o.RequestWithWindow(maxima)
	return request.Raw, request.Digest, err
}

// HourlyRequest contains a detached copy of the signed public request
// and the exact interval checked when Stock encoded it.
type HourlyRequest struct {
	Raw                 []byte
	Digest              [32]byte
	NotBefore, NotAfter time.Time
}

// RequestWithWindow returns the same verified bytes and interval on retry.
func (o *Owner) RequestWithWindow(maxima [3]uint32) (HourlyRequest, error) {
	if err := o.beginUse(); err != nil {
		return HourlyRequest{}, err
	}
	defer o.users.Done()
	profile, at, observedErr := o.observeAndLock()
	defer o.mu.Unlock()
	if o.preparing != nil || o.active != nil {
		return HourlyRequest{}, errors.New("original stock opening is in progress")
	}
	p, now, err := o.current(profile, at, observedErr)
	if err != nil {
		return HourlyRequest{}, err
	}
	scope, err := newRequestScope(p, now, o.role, maxima)
	if err != nil {
		return HourlyRequest{}, err
	}
	if previous := o.permission; previous != nil {
		if !scope.window.Before(previous.request.Permission.NotAfter) {
			o.clear()
		} else if previous.profile != scope.profile || previous.request.Permission.NotBefore != scope.window || previous.request.Permission.Maxima != scope.maxima {
			return HourlyRequest{}, errors.New("admission permission request cannot be replaced in its hour")
		}
	}
	if o.permission == nil {
		prepared, err := preparePermission(scope)
		if err != nil {
			return HourlyRequest{}, err
		}
		o.permission = prepared
	}
	perm := o.permission
	return HourlyRequest{Raw: slices.Clone(perm.public), Digest: perm.digest, NotBefore: perm.request.Permission.NotBefore, NotAfter: perm.request.Permission.NotAfter}, nil
}

func (o *Owner) Import(digest [32]byte, raw []byte) error {
	return o.ImportContext(context.Background(), digest, raw, nil)
}

// ImportContext verifies the signed response against the retained request and
// checks the live caller immediately before committing it under the owner lock.
// An optional check verifies the original handover after independent authority
// observation and before acquiring the state lock. It cannot confer authority
// or reenter Stock.
func (o *Owner) ImportContext(ctx context.Context, digest [32]byte, raw []byte, checkHandover func() error) error {
	if ctx == nil {
		return errors.New("holder unavailable")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := o.beginUse(); err != nil {
		return err
	}
	defer o.users.Done()
	grant, err := admission.DecodePermission(raw)
	if err != nil {
		return err
	}
	o.observationMu.Lock()
	profile, at, observedErr := o.observe()
	if observedErr == nil && checkHandover != nil {
		if err := checkHandover(); err != nil {
			o.observationMu.Unlock()
			return err
		}
	}
	o.mu.Lock()
	o.observationMu.Unlock()
	defer o.mu.Unlock()
	if o.preparing != nil {
		return errors.New("original stock opening is in progress")
	}
	p, now, err := o.current(profile, at, observedErr)
	if err != nil {
		return err
	}
	return o.permission.acceptResponse(p, now, digest, grant, ctx.Err)
}

// CheckPermission refuses unless the retained, signed permission is current
// both at the shared admission phase and at this owner's fresh observation.
// The supplied phase cannot confer authority or extend the permission lifetime.
func (o *Owner) CheckPermission(ctx context.Context, phase admission.AuthorityFacts, at time.Time) error {
	if ctx == nil {
		return errors.New("holder unavailable")
	}
	if err := o.beginUse(); err != nil {
		return err
	}
	defer o.users.Done()
	profile, observedAt, observedErr := o.observeAndLock()
	defer o.mu.Unlock()
	current, now, err := o.current(profile, observedAt, observedErr)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if at.IsZero() || phase.ValidateAt(at) != nil || current != phase || now.Before(at) ||
		!o.permission.CurrentFor(phase, at) || !o.permission.CurrentFor(current, now) {
		return errors.New("holder permission is not current in the admission phase")
	}
	return nil
}

func (o *Owner) clear() {
	o.active = nil
	if o.permission != nil {
		clearPermission(o.permission)
		o.permission = nil
	}
}

// Close immediately revokes secrets. Outstanding public attempts cannot revive
// them. The application separately cancels/joins its own exchange.
func (o *Owner) Close() error {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	if o.closing != nil {
		done := o.closing
		o.mu.Unlock()
		<-done
		o.mu.Lock()
		defer o.mu.Unlock()
		return o.failure
	}
	o.closed = true
	o.closing = make(chan struct{})
	o.clear()
	o.mu.Unlock()
	o.users.Wait()
	var closeErr error
	if o.ownJournal {
		closeErr = o.journal.Close()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.failure = errors.Join(o.failure, closeErr)
	close(o.closing)
	return o.failure
}

// Take irreversibly marks presentation before returning a token. Binding and
// currentness are checked again after journal I/O; refusal never restores stock.
func (o *Owner) Take(ctx context.Context, presentation Presentation, class uint8) ([]byte, error) {
	raw, _, err := o.TakeAvailable(ctx, presentation, class)
	return raw, err
}

// TakeAvailable also reports a fundable shortage. Only the local stock
// selection can report one, before consumption. A retained issuer Control,
// an independent refusal or a failed durable mark never permits funding.
func (o *Owner) TakeAvailable(ctx context.Context, presentation Presentation, class uint8) (rawToken []byte, missing bool, failure error) {
	if ctx == nil {
		return nil, false, errors.New("holder unavailable")
	}
	if err := o.beginUse(); err != nil {
		return nil, false, err
	}
	defer o.users.Done()
	profile, observedAt, observedErr := o.observeAndLock()
	p, now, err := o.current(profile, observedAt, observedErr)
	if err != nil {
		o.mu.Unlock()
		return nil, false, err
	}
	if presentation.NetworkID != p.NetworkID || presentation.StateGeneration != p.StateGeneration || presentation.StateDigest != p.StateDigest ||
		presentation.ProfileDigest != p.Digest || presentation.RecipientNodeID == [32]byte{} || presentation.RecipientDutyGeneration == 0 || presentation.ChannelNonce == [32]byte{} ||
		!now.Before(presentation.Deadline) || presentation.Deadline.After(p.NotAfter) {
		o.mu.Unlock()
		return nil, false, errors.Join(errors.New("presentation binding unavailable"), ctx.Err())
	}
	if err := ctx.Err(); err != nil {
		o.mu.Unlock()
		return nil, false, err
	}
	raw, challenge, err := o.permission.consumeToken(p, now, presentation, class)
	if err != nil {
		o.mu.Unlock()
		return nil, err == shortage, err
	}
	original := o.permission
	record := attempts.Attempt{Profile: p.Digest, Receiver: presentation.RecipientNodeID, Duty: presentation.RecipientDutyGeneration, Window: challenge.WindowStart, ShortCohort: challenge.ShortCohort, Class: class, Nonce: presentation.ChannelNonce}
	permissionEnd := original.accepted.NotAfter
	o.mu.Unlock()
	err = o.journal.Mark(raw, record)
	if err != nil {
		clear(raw)
		o.mu.Lock()
		o.failure = errors.Join(o.failure, err)
		o.clear()
		o.mu.Unlock()
		return nil, false, err
	}
	profile, observedAt, observedErr = o.observeAndLock()
	defer o.mu.Unlock()
	after, at, err := o.current(profile, observedAt, observedErr)
	if err != nil || o.permission != original || after != p || !at.Before(presentation.Deadline) || (!challenge.ShortCohort && !at.Before(permissionEnd)) || !admission.RedeemableCohort(challenge.WindowStart, at, challenge.ShortCohort) {
		clear(raw)
		return nil, false, errors.Join(errors.New("presentation authority changed"), err, ctx.Err())
	}
	if err := ctx.Err(); err != nil {
		clear(raw)
		return nil, false, err
	}
	return raw, false, nil
}

// Status is a defensive observation, never a grant or a mutable owner handle.
type Status struct {
	Accepted, Pending, Busy, Closed bool
	Remaining                       [3]uint32
	BootstrapRemaining              uint8
	// Retry is a detached intent for the exact joined attempt supplied to Status.
	Retry *IssuanceIntent `json:"-"`
}

// Status optionally observes whether one exact joined attempt can be retried.
func (o *Owner) Status(attempt ...Attempt) Status {
	if o == nil {
		return Status{Closed: true}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	s := Status{Closed: o.closed, Busy: o.active != nil}
	if p := o.permission; p != nil {
		s.Accepted = p.HasAccepted()
		s.Pending = p.HasPending()
		s.BootstrapRemaining = p.BootstrapAllowance()
		if len(attempt) == 1 && s.Pending && !s.Busy {
			batch := p.pending
			if latest := batch.latest; latest != nil && latest == attempt[0].state {
				s.Retry = &IssuanceIntent{Challenges: slices.Clone(batch.Challenges), Selection: batch.Selection,
					Bootstrap: batch.Bootstrap, Refill: batch.Refill, Deadline: latest.deadline, previous: latest.retry}
			}
		}
		for i := range s.Remaining {
			s.Remaining[i] = p.Remaining(uint8(i + 1))
		}
	}
	return s
}
