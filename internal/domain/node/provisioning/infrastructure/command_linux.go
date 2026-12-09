package infrastructure

import (
	"context"
	"errors"
	"io"

	"github.com/dianabuilds/ardents-network/internal/domain/node/provisioning/sourcegenesis"
)

// Run selects one fixed offline role and performs one provisioning operation.
func Run(ctx context.Context, args []string, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(args) < 2 {
		return errors.New("usage: ardents infrastructure provision ROLE OPERATION [ARGUMENTS]")
	}
	role, operation, operationArgs := nodeProvisioningRole(args[0]), args[1], args[2:]
	if role == "source" {
		return sourcegenesis.Run(ctx, args[1:], out)
	}
	if role.valid() {
		switch operation {
		case "prepare-node-key", "prepare-node-record", "sign-node-record", "prepare-node-certificate":
			return runNodeProvision(ctx, role, args[1:], out)
		case "prepare-state-key", "prepare-epoch", "sign-epoch":
			return runNodeEpochProvision(ctx, role, args[1:], out)
		case "prepare-token-keys":
			return runNodeTokenMaterial(ctx, role, operationArgs, out)
		case "prepare-profile", "sign-profile":
			return runNodeProfileProvision(ctx, role, args[1:], out)
		}
	}
	return errors.New("infrastructure provisioning operation unavailable")
}
