package sourcegenesis

import (
	"context"
	"errors"
	"io"
)

// Run executes the selected fixed Source genesis operation.
func Run(ctx context.Context, args []string, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(args) > 0 {
		switch args[0] {
		case "prepare-initial-plan":
			return runSourceInitialPlan(ctx, args[1:], out)
		case "prepare-initial-record", "prepare-initial-epoch", "sign-initial-record", "sign-initial-epoch":
			return runSourceInitialNetwork(ctx, args, out)
		case "prepare-initial-keys":
			return runSourceInitialKeys(ctx, args[1:], out)
		}
	}
	return errors.New("infrastructure provisioning operation unavailable")
}
