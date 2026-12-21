//go:build join_limits && (linux || darwin)

package receiving

import (
	"errors"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

// JoinLimitDeadline checks the original operation bound against the current
// owner authority before the isolated JOIN composition reserves or spends.
// The exact bound must remain the owner's allowance deadline.
func (o *Owner) JoinLimitDeadline(class admission.Class, deadline time.Time) error {
	if o == nil || class.Lifetime() == 0 || deadline.IsZero() {
		return errors.New("admission deadline unavailable")
	}
	observation, err := o.current()
	if err != nil {
		return err
	}
	allowance, err := NewAllowance(class, observation.Now, deadline, observation.NotAfter)
	if err != nil {
		return err
	}
	if allowance.Deadline() != deadline {
		return errors.New("admission deadline exceeds allowance")
	}
	return nil
}
