package command

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/custody"
	"github.com/dianabuilds/ardents-network/internal/host/commandoutput"
)

var errUsage = errors.New("usage: ardents-custody <create-service-authority|issue-service-credential|create-admission-authority|issue-admission-permission|delegate-admission-signer|verify-record|export-recovery-bundle|restore-recovery-bundle|purge-record> [flags]")

// Run executes the custody command with the supplied terminal and output streams.
func Run(ctx context.Context, arguments []string, output, prompts io.Writer, terminal *os.File) (result error) {
	if len(arguments) > 0 {
		if observation, valid := runtimeevent.ClassifyCommand("custody."+arguments[0], "command", "completed"); valid {
			defer func() {
				result = observeResult(ctx, prompts, observation.Operation, result)
			}()
		}
	}
	return run(ctx, arguments, output, terminalSecretInput{terminal: terminal, prompts: prompts})
}

func observeResult(ctx context.Context, prompts io.Writer, operation string, result error) error {
	if prompts == nil {
		return result
	}
	outcome := "completed"
	report := commandoutput.Writer(ctx, prompts)
	if result != nil {
		outcome = "failed"
		var finish context.CancelFunc
		report, finish = commandoutput.Final(ctx, prompts)
		defer finish()
	}
	// The terminal prompt can end mid-line. Keep the observation independent.
	_, err := io.WriteString(report, "\n")
	if err == nil {
		err = runtimeevent.WriteCommand(report, operation, "command", outcome)
	}
	if result == nil && err != nil && errors.Is(err, ctx.Err()) {
		return ctx.Err()
	}
	return result
}

func run(ctx context.Context, arguments []string, output io.Writer, input custody.SecretInput) error {
	if len(arguments) == 0 {
		return errUsage
	}
	switch arguments[0] {
	case "create-service-authority", "issue-service-credential":
		return serviceAuthority(ctx, arguments[0], arguments[1:], output, input)
	case "create-admission-authority", "issue-admission-permission", "delegate-admission-signer":
		return admissionAuthority(ctx, arguments[0], arguments[1:], output, input)
	case "verify-record":
		return verifyRecord(ctx, arguments[1:], output, input)
	case "export-recovery-bundle", "restore-recovery-bundle":
		return recoveryBundle(ctx, arguments[0], arguments[1:], output, input)
	case "purge-record":
		return purgeRecord(ctx, arguments[1:], output, input)
	default:
		return errUsage
	}
}
