//go:build linux

package command

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint"
	"github.com/dianabuilds/ardents-network/internal/host/commandoutput"
)

func Run(ctx context.Context, args []string, diagnostic io.Writer) int {
	if ctx == nil || len(args) == 0 {
		return 2
	}
	if args[0] == "construct-plan" {
		if len(args) != 5 {
			return 2
		}
		return runEndpointPlanConstruction(ctx, args[1:], diagnostic)
	}
	if args[0] == "prepare-history" {
		if len(args) != 4 && len(args) != 5 {
			return 2
		}
		return runEndpointHistoryPreparation(ctx, args[1:], diagnostic)
	}
	if len(args) != 2 || args[0] != "start-installed" {
		return 2
	}
	if ctx.Err() != nil {
		return 1
	}
	phase, err := endpoint.Run(ctx, args[1], installedProgressReporter(diagnostic))
	code := installedEndpointFailure(ctx, err)
	if code != 0 {
		_ = writeInstalledCommand(context.Background(), diagnostic, phase, "unavailable")
	}
	if code == 0 {
		outcome := "completed"
		if ctx.Err() == context.Canceled {
			outcome = "canceled"
		}
		_ = writeInstalledCommand(context.Background(), diagnostic, "joined", outcome)
	}
	return code
}

// RunLine reports success only after the complete single-use participant joins.
// Requested cancellation is not a completion receipt.
func RunLine(ctx context.Context, root string, diagnostic io.Writer, line interface {
	Context() context.Context
	PrepareTerminalContext(context.Context) error
}) error {
	phase, err := endpoint.RunLine(ctx, root, installedProgressReporter(diagnostic), line)
	if err != nil {
		_ = writeInstalledCommand(context.Background(), diagnostic, phase, "unavailable")
	}
	return err
}

func installedProgressReporter(out io.Writer) func(context.Context, endpoint.Progress) error {
	var mu sync.Mutex
	return func(ctx context.Context, progress endpoint.Progress) error {
		mu.Lock()
		defer mu.Unlock()
		return reportInstalledProgress(ctx, out, progress)
	}
}

// Treat an exclusively canceled result as expected when shutdown was requested.
// The participant marks an independent physical Execution cleanup failure as
// unavailable at its owner boundary, including one that wraps cancellation.
func installedEndpointFailure(ctx context.Context, err error) int {
	if err == nil {
		return 0
	}
	if ctx.Err() == context.Canceled && installedEndpointCanceledOnly(err) {
		return 0
	}
	return 1
}

func installedEndpointCanceledOnly(err error) bool {
	if err == context.Canceled {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !installedEndpointCanceledOnly(cause) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return installedEndpointCanceledOnly(wrapped.Unwrap())
	}
	return false
}

func reportInstalledProgress(ctx context.Context, out io.Writer, progress endpoint.Progress) error {
	if progress.Phase != "permission-pending" && progress.Phase != "permission-accepted" {
		return writeInstalledCommand(ctx, out, progress.Phase, "unavailable")
	}
	outcome := "pending"
	if progress.Phase == "permission-accepted" {
		outcome = "accepted"
	}
	observation, valid := runtimeevent.ClassifyCommand("endpoint.start-installed", progress.Phase, outcome)
	if !valid {
		return errors.New("command diagnostic unavailable")
	}
	raw, err := json.Marshal(map[string]string{
		"operation": observation.Operation, "phase": observation.Phase, "outcome": observation.Outcome,
		"role": progress.Role, "request_digest": hex.EncodeToString(progress.Digest[:]),
	})
	if err != nil {
		return err
	}
	return writeInstalledOutput(ctx, out, append(raw, '\n'))
}

func writeInstalledCommand(ctx context.Context, out io.Writer, phase, outcome string) error {
	var raw bytes.Buffer
	if err := runtimeevent.WriteCommand(&raw, "endpoint.start-installed", phase, outcome); err != nil {
		return err
	}
	return writeInstalledOutput(ctx, out, raw.Bytes())
}

func writeInstalledOutput(ctx context.Context, out io.Writer, raw []byte) error {
	return commandoutput.WriteReport(ctx, out, raw)
}
