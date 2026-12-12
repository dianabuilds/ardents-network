//go:build !linux

package runtime

import (
	"context"
	"errors"

	nodeplan "github.com/dianabuilds/ardents-network/internal/domain/node/plan"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
)

func startAuthorization(context.Context, role.Authority, nodeplan.AuthorizationPlan, bool) (RuntimeInvocation, error) {
	return nil, errors.New("installed permission signer requires Linux")
}
