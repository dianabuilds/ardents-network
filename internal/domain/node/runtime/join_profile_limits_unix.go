//go:build join_limits && (linux || darwin)

package runtime

import (
	"context"
	"errors"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	nodeadmission "github.com/dianabuilds/ardents-network/internal/domain/node/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
)

// joinRefillTable retains the exact live JoinRefill per admitted channel until
// that channel's physical pair and original returns join.
type joinRefillTable struct {
	mu sync.Mutex
	m  map[receiver.Channel]*nodeadmission.JoinRefill
}

// joinRefillState embeds the isolated per-channel refill table into the
// original nodeLifetime without adding state to serving A.
type joinRefillState struct {
	joinRefills joinRefillTable
}

func (t *joinRefillTable) store(c receiver.Channel, refill *nodeadmission.JoinRefill) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = make(map[receiver.Channel]*nodeadmission.JoinRefill)
	}
	if _, exists := t.m[c]; exists {
		return errors.New("original JOIN refill already held")
	}
	t.m[c] = refill
	return nil
}

func (t *joinRefillTable) remove(c receiver.Channel) {
	t.mu.Lock()
	delete(t.m, c)
	t.mu.Unlock()
}

func (t *joinRefillTable) get(c receiver.Channel) (*nodeadmission.JoinRefill, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	refill, ok := t.m[c]
	return refill, ok && refill != nil
}

func (f *joinInvocation) admitJoin(ctx context.Context, _ admission.Class, c receiver.Channel, raw []byte) (receiving.Grant, error) {
	capacity := c.JoinCapacity()
	if capacity == nil {
		return receiving.Grant{}, errors.New("original JOIN initial capacity unavailable")
	}
	grant, custody, err := nodeadmission.AcceptJoin(ctx, nodeadmission.JoinAdmission{
		Owner: f.receiving, Receiver: f.binding, Hello: c.Hello, Budget: f.budget, Capacity: capacity,
		Work: f.config.Work, Termination: f.config.Termination,
	}, raw)
	if err != nil {
		return grant, err
	}
	refill, err := nodeadmission.NewJoinRefill(nodeadmission.JoinRefillConfig{
		Owner: f.receiving, Receiver: f.binding, Hello: c.Hello, Budget: f.budget, Custody: custody, Prior: grant,
	})
	if err != nil {
		return receiving.Grant{}, errors.Join(err, grant.Release())
	}
	if err := f.joinRefills.store(c, refill); err != nil {
		return receiving.Grant{}, errors.Join(err, grant.Release())
	}
	if err := c.HoldJoinLifecycle(func() error {
		f.joinRefills.remove(c)
		return nil
	}); err != nil {
		f.joinRefills.remove(c)
		return receiving.Grant{}, errors.Join(err, grant.Release())
	}
	return grant, nil
}

func (l *nodeLifetime) refillJoinProfile(ctx context.Context, c receiver.Channel, _ receiving.Grant, remaining uint64, raw []byte) (receiving.Grant, bool, error) {
	if c.Hello.Purpose != ardp.PurposeDataJoin {
		return receiving.Grant{}, false, nil
	}
	refill, ok := l.joinRefills.get(c)
	if !ok {
		return receiving.Grant{}, true, errors.New("original channel is no longer held")
	}
	if _, err := refill.Refill(ctx, remaining, raw); err != nil {
		return receiving.Grant{}, true, err
	}
	return refill.Current(), true, nil
}
