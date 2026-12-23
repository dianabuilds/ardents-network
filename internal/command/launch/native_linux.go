//go:build linux

package launch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	endpointlaunch "github.com/dianabuilds/ardents-network/internal/domain/endpoint/launch"
	"github.com/dianabuilds/ardents-network/internal/domain/release"
	infrastructurelaunch "github.com/dianabuilds/ardents-network/internal/domain/release/infrastructure/launch"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
)

func Run(ctx context.Context, args []string, out io.Writer) int {
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || len(args) < 2 {
		return 2
	}
	// Trust initialization, staging and pre-start verification authenticate the
	// signed distribution. Unit rendering has a separate, shorter budget.
	timeout := 2 * time.Minute
	if args[0] == "unit" {
		timeout = 30 * time.Second
	}
	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if args[0] == "stage-endpoint" {
		if len(args) != 2 && len(args) != 3 {
			return 2
		}
		var err error
		if len(args) == 3 {
			err = endpointlaunch.StagePlatformReplacement(bounded, args[1], args[2])
		} else {
			err = endpointlaunch.StagePlatformInitial(bounded, args[1])
			if errors.Is(err, endpointlaunch.ErrPlatformIncompatible) {
				return writeDeliveryReport(out, "installation-incompatible", 1)
			}
		}
		if err != nil {
			return reportSoftwareDeliveryFailure(bounded, out, err)
		}
		return writeDeliveryReport(out, "generation-staged", 0)
	}
	initial := args[0] == "initialize-trust"
	if (args[0] != "unit" && args[0] != "check" && !initial) || (args[0] == "unit" && len(args) != 2) || (args[0] != "unit" && len(args) != 3) {
		return 2
	}
	files := &artifacts.PlatformInputs{}
	err := executePlatformCheck(bounded, args, out, files)
	err = errors.Join(err, bounded.Err())
	if err != nil {
		return 1
	}
	return 0
}

func executePlatformCheck(ctx context.Context, args []string, out io.Writer, files *artifacts.PlatformInputs) error {
	declaration, err := infrastructurelaunch.ReadDeclaration(files, args[1])
	if err != nil {
		return errors.Join(err, files.Close())
	}
	if declaration.Role() == "endpoint" {
		err := executeEndpointPlatformCheck(ctx, args, out, files, declaration.Bytes())
		return errors.Join(err, files.Close())
	}
	operation := infrastructurelaunch.RenderUnit
	var pin string
	switch args[0] {
	case "check":
		operation, pin = infrastructurelaunch.CheckStart, args[2]
	case "initialize-trust":
		operation, pin = infrastructurelaunch.InitializeTrust, args[2]
	}
	return declaration.VerifyAndClose(ctx, operation, pin, func(unit []byte) error {
		_, err := out.Write(unit)
		return err
	})
}

func executeEndpointPlatformCheck(ctx context.Context, args []string, out io.Writer, files *artifacts.PlatformInputs, raw []byte) error {
	operation := endpointlaunch.PlatformRenderUnit
	var pin string
	switch args[0] {
	case "check":
		operation, pin = endpointlaunch.PlatformCheckStart, args[2]
	case "initialize-trust":
		operation, pin = endpointlaunch.PlatformInitializeTrust, args[2]
	}
	unit, err := endpointlaunch.VerifyPlatform(ctx, files, operation, args[1], pin, raw)
	if err != nil || operation != endpointlaunch.PlatformRenderUnit {
		return err
	}
	_, err = out.Write(unit)
	return err
}

func reportSoftwareDeliveryFailure(ctx context.Context, out io.Writer, err error) int {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		return writeDeliveryReport(out, "installation-canceled", 130)
	}
	if errors.Is(err, release.ErrTrustUnavailable) {
		return writeDeliveryReport(out, "installation-trust-unavailable", 1)
	}
	return writeDeliveryReport(out, "installation-refused", 1)
}

func writeDeliveryReport(out io.Writer, outcome string, code int) int {
	if json.NewEncoder(out).Encode(struct {
		Outcome string `json:"outcome"`
	}{outcome}) != nil {
		return 2
	}
	return code
}
