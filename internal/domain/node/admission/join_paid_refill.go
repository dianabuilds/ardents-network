//go:build join_limits && (linux || darwin)

package admission

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/channel"
	"github.com/dianabuilds/ardents-network/internal/domain/route/join/pairing"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

const joinClosedTokenBytes = 354

// JoinPresentation binds one original Stock owner to the exact data JOIN
// channel. Each successful presentation is durably marked by Stock before its
// returned token can be emitted. Only a definitive local shortage before
// consumption is classified as an empty RefillShortage.
func JoinPresentation(holder *stock.Owner, hello ardp.Hello, guard func(stock.Presentation) error) (channel.LimitedPresentation, error) {
	if holder == nil {
		return nil, errors.New("original JOIN stock owner unavailable")
	}
	class, err := role.AdmissionClass(hello.Purpose)
	if err != nil || class != admission.ForwardClass || hello.Purpose != ardp.PurposeDataJoin ||
		hello.NetworkID == [32]byte{} || hello.StateGeneration == [32]byte{} || hello.StateDigest == [32]byte{} ||
		hello.ProfileDigest == [32]byte{} || hello.RecipientNodeID == [32]byte{} || hello.RecipientDutyGeneration == 0 ||
		hello.ChannelNonce == [32]byte{} || hello.Deadline.IsZero() {
		return nil, errors.New("original JOIN presentation binding unavailable")
	}
	presentation := stock.Presentation{
		NetworkID: hello.NetworkID, StateGeneration: hello.StateGeneration, StateDigest: hello.StateDigest,
		ProfileDigest: hello.ProfileDigest, RecipientNodeID: hello.RecipientNodeID,
		RecipientDutyGeneration: hello.RecipientDutyGeneration, ChannelNonce: hello.ChannelNonce, Deadline: hello.Deadline,
	}
	return func(ctx context.Context) ([]byte, error) {
		if ctx == nil {
			return nil, errors.New("original JOIN presentation caller unavailable")
		}
		if guard != nil {
			if err := guard(presentation); err != nil {
				return nil, err
			}
		}
		raw, missing, takeErr := holder.TakeAvailable(ctx, presentation, uint8(class))
		if missing && len(raw) == 0 {
			if takeErr == nil {
				takeErr = errors.New("admission token stock unavailable")
			}
			return nil, &channel.RefillShortage{Cause: takeErr}
		}
		if takeErr != nil {
			clear(raw)
			return nil, takeErr
		}
		if len(raw) != joinClosedTokenBytes {
			clear(raw)
			return nil, errors.New("route refill token length invalid")
		}
		return raw, nil
	}, nil
}

// JoinAdmission composes one receiving owner and provider budget for the
// initial admission of an exact data JOIN channel. The original Hosting
// reservation is held on the Route capacity until physical join.
type JoinAdmission struct {
	Owner       *receiving.Owner
	Receiver    receiving.Receiver
	Hello       ardp.Hello
	Budget      *hosting.Budget
	Capacity    *pairing.InitialCapacity
	Work        hosting.Traffic
	Termination hosting.Traffic
}

func joinHelloClass(hello ardp.Hello) (admission.Class, error) {
	class, err := role.AdmissionClass(hello.Purpose)
	if err != nil || class != admission.ForwardClass || hello.Purpose != ardp.PurposeDataJoin || hello.ProfileDigest == [32]byte{} || hello.Deadline.IsZero() {
		return 0, errors.New("original JOIN channel binding unavailable")
	}
	return class, nil
}

func validateJoinReceiver(hello ardp.Hello, receiver receiving.Receiver) error {
	if receiver.NetworkID == [32]byte{} || receiver.StateGeneration == [32]byte{} || receiver.StateDigest == [32]byte{} ||
		receiver.ProfileDigest == [32]byte{} || receiver.NodeID == [32]byte{} || receiver.DutyGeneration == 0 {
		return errors.New("original JOIN receiver binding unavailable")
	}
	if hello.NetworkID != receiver.NetworkID || hello.StateGeneration != receiver.StateGeneration ||
		hello.StateDigest != receiver.StateDigest || hello.ProfileDigest != receiver.ProfileDigest ||
		hello.RecipientNodeID != receiver.NodeID || hello.RecipientDutyGeneration != receiver.DutyGeneration ||
		hello.ChannelNonce == [32]byte{} {
		return errors.New("original JOIN channel receiver differs")
	}
	if _, err := joinHelloClass(hello); err != nil {
		return err
	}
	return nil
}

// JoinCustody keeps the original Hosting reservation private to the JOIN
// composition. Only the original Grant and the Route InitialCapacity lifetime
// can request its joined return; no raw provider reservation leaves this owner.
type JoinCustody struct {
	capacity *pairing.InitialCapacity
	original *hosting.Reservation
}

// AcceptJoin verifies and spends the initial class-2 right through the genuine
// receiving owner after reserving the original provider work and termination.
// The opaque custody retains the original Hosting reservation for later
// refills and joined return through Route capacity.
func AcceptJoin(ctx context.Context, config JoinAdmission, raw []byte) (receiving.Grant, *JoinCustody, error) {
	if config.Owner == nil || config.Budget == nil || config.Capacity == nil {
		return receiving.Grant{}, nil, errors.New("original JOIN admission owner unavailable")
	}
	if err := validateJoinReceiver(config.Hello, config.Receiver); err != nil {
		return receiving.Grant{}, nil, err
	}
	if err := config.Owner.JoinLimitDeadline(admission.ForwardClass, config.Hello.Deadline); err != nil {
		return receiving.Grant{}, nil, err
	}
	if (config.Work == hosting.Traffic{}) || (config.Termination == hosting.Traffic{}) {
		return receiving.Grant{}, nil, errors.New("original JOIN provider reservation unavailable")
	}
	limit := admission.ForwardClass.ByteLimit()
	var held *hosting.Reservation
	var holdRequest func() error
	grant, err := config.Owner.Accept(ctx, admission.ForwardClass, raw, config.Hello.Deadline, func() (func() error, error) {
		if err := config.Capacity.CheckAdmission(); err != nil {
			return nil, err
		}
		reserved, reserveErr := config.Budget.Reserve(ctx, hosting.ReservationRequest{
			Work: config.Work, Termination: config.Termination,
			WorkUntil: config.Hello.Deadline, HoldUntil: config.Hello.Deadline.Add(5 * time.Second),
			RequiredWork: hosting.JointTraffic{Tx: limit, Rx: limit, Total: limit},
		})
		if reserveErr != nil {
			return nil, reserveErr
		}
		release, holdErr := config.Capacity.HoldReservation(reserved.ReleaseJoined)
		if holdErr != nil {
			return nil, errors.Join(holdErr, reserved.ReleaseJoined())
		}
		held, holdRequest = reserved, release
		return release, nil
	})
	if err != nil {
		if held != nil {
			// The pair never started; request the deferred return and let the
			// original capacity owner complete it synchronously.
			err = errors.Join(err, holdRequest())
			err = errors.Join(err, config.Capacity.ReleaseJoined())
		}
		return receiving.Grant{}, nil, err
	}
	if grant.Allowance().Deadline() != config.Hello.Deadline {
		released := grant.Release()
		released = errors.Join(released, config.Capacity.ReleaseJoined())
		return receiving.Grant{}, nil, errors.Join(errors.New("original JOIN admitted horizon differs"), released)
	}
	return grant, &JoinCustody{capacity: config.Capacity, original: held}, nil
}

// JoinRefillConfig binds one receiving owner to the live data JOIN stream,
// its opaque original Hosting custody and the Route capacity lifetime.
type JoinRefillConfig struct {
	Owner    *receiving.Owner
	Receiver receiving.Receiver
	Hello    ardp.Hello
	Budget   *hosting.Budget
	Custody  *JoinCustody
	Prior    receiving.Grant
}

// JoinRefill advances one live receiving Grant exactly once per matching
// ADMIT, retaining additional Hosting coverage until physical join.
type JoinRefill struct {
	mu       sync.Mutex
	owner    *receiving.Owner
	receiver receiving.Receiver
	hello    ardp.Hello
	budget   *hosting.Budget
	custody  *JoinCustody
	prior    receiving.Grant
	current  receiving.Grant
}

func NewJoinRefill(config JoinRefillConfig) (*JoinRefill, error) {
	if config.Owner == nil || config.Budget == nil || config.Custody == nil ||
		config.Custody.capacity == nil || config.Custody.original == nil {
		return nil, errors.New("original JOIN refill owner unavailable")
	}
	if err := validateJoinReceiver(config.Hello, config.Receiver); err != nil {
		return nil, err
	}
	if config.Prior.Allowance().Deadline().IsZero() || config.Prior.Allowance().Deadline() != config.Hello.Deadline {
		return nil, errors.New("original JOIN refill horizon differs")
	}
	if !config.Prior.HoldsReservation() {
		return nil, errors.New("original JOIN refill reservation absent")
	}
	return &JoinRefill{
		owner: config.Owner, receiver: config.Receiver, hello: config.Hello,
		budget: config.Budget, custody: config.Custody,
		prior: config.Prior, current: config.Prior,
	}, nil
}

// Current returns the latest Grant transferred for this live stream.
func (r *JoinRefill) Current() receiving.Grant {
	if r == nil {
		return receiving.Grant{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current
}

// joinRefillAttempt owns the provider finish handle of one live exchange.
// It resolves exactly once: a refused attempt returns its unused addition,
// while an exposed attempt keeps the transfer until the Route pair joins.
type joinRefillAttempt struct {
	mu       sync.Mutex
	finish   func(bool) (func() error, error)
	resolved bool
	exposed  bool
	request  func() error
	err      error
}

func (a *joinRefillAttempt) release() error {
	a.mu.Lock()
	if !a.resolved {
		a.resolved, a.exposed = true, false
		finish := a.finish
		a.mu.Unlock()
		var settled error
		if finish != nil {
			release, err := finish(false)
			settled = err
			if release != nil {
				settled = errors.Join(settled, release())
			}
		}
		a.mu.Lock()
		a.err = errors.Join(a.err, settled)
		err := a.err
		a.mu.Unlock()
		return err
	}
	request, exposed, err := a.request, a.exposed, a.err
	a.mu.Unlock()
	if exposed && request != nil {
		return errors.Join(err, request())
	}
	return err
}

func (a *joinRefillAttempt) resolve(exposed bool, capacity *pairing.InitialCapacity) error {
	a.mu.Lock()
	if a.resolved {
		request, exp, err := a.request, a.exposed, a.err
		a.mu.Unlock()
		if exp && request != nil {
			return errors.Join(err, request())
		}
		return err
	}
	a.resolved, a.exposed = true, exposed
	finish := a.finish
	a.mu.Unlock()
	var settled error
	var release func() error
	if finish != nil {
		var err error
		release, err = finish(exposed)
		settled = err
	}
	if exposed && release != nil {
		request, holdErr := capacity.HoldRefill(release)
		if holdErr != nil {
			settled = errors.Join(settled, holdErr, release())
		} else {
			a.mu.Lock()
			a.request = request
			a.mu.Unlock()
			settled = errors.Join(settled, request())
		}
	}
	a.mu.Lock()
	a.err = errors.Join(a.err, settled)
	err := a.err
	a.mu.Unlock()
	return err
}

// Refill verifies the bound right and existing recipient, reserves the full
// additional provider work against the original reservation, spends once,
// rechecks current authority, and returns the restored balance.
func (r *JoinRefill) Refill(ctx context.Context, remaining uint64, raw []byte) (uint64, error) {
	if r == nil {
		return 0, errors.New("original JOIN refill owner unavailable")
	}
	if ctx == nil || len(raw) != joinClosedTokenBytes {
		return 0, errors.New("original JOIN refill token unavailable")
	}
	limit := admission.ForwardClass.ByteLimit()
	if remaining == 0 || remaining > limit {
		return 0, errors.New("original JOIN refill balance unavailable")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	attempt := &joinRefillAttempt{}
	var finish func(bool) (func() error, error)
	next, err := r.owner.Refill(ctx, r.prior, remaining, raw, func() (func() error, error) {
		if err := r.custody.capacity.CheckRefill(); err != nil {
			return nil, err
		}
		reserve, reserveErr := r.budget.ReserveRefill(ctx, r.custody.original, hosting.JointTraffic{Tx: limit, Rx: limit, Total: limit})
		if reserveErr != nil {
			return nil, reserveErr
		}
		finish = reserve
		attempt.mu.Lock()
		attempt.finish = reserve
		attempt.mu.Unlock()
		return attempt.release, nil
	})
	var settled error
	if finish != nil {
		settled = errors.Join(settled, attempt.resolve(err == nil, r.custody.capacity))
	}
	if err != nil {
		return 0, errors.Join(err, settled)
	}
	if next.Allowance().Deadline() != r.hello.Deadline {
		settled = errors.Join(settled, errors.New("original JOIN refill horizon differs"))
	}
	if next.Allowance().Bytes() != remaining+limit {
		settled = errors.Join(settled, errors.New("original JOIN refill balance differs"))
	}
	if settled != nil {
		// The successor owns only its release obligation; keeping the
		// previous returned Grant visible preserves the failed-exchange base.
		return 0, errors.Join(settled, next.Release())
	}
	r.prior, r.current = next, next
	return next.Allowance().Bytes(), nil
}
