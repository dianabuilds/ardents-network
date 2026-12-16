package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/runtimeevent"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/telemetry"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/host/lineguard"
)

type hostingResult struct {
	Operation   string               `json:"operation"`
	Phase       string               `json:"phase"`
	Outcome     string               `json:"outcome"`
	ObservedAt  *time.Time           `json:"observed_at,omitempty"`
	ValidUntil  *time.Time           `json:"valid_until,omitempty"`
	Observation *hosting.Observation `json:"observation,omitempty"`
}

func runHosting(ctx context.Context, args []string, out, diagnostic io.Writer) int {
	if len(args) == 1 && args[0] == "operate" {
		if lineguard.Operate(ctx) != nil {
			return 1
		}
		return 0
	}
	if len(args) > 0 && (args[0] == "manage" || args[0] == "inspect-line") {
		return runManagedLine(ctx, args, out)
	}
	if len(args) > 0 && args[0] == "guard" {
		hold := lineguard.Hold
		if len(args) == 2 && args[1] == "--terminal" {
			hold = lineguard.HoldTerminal
		} else if len(args) != 1 {
			return 2
		}
		if err := hold(ctx, out); err != nil {
			if errors.Is(err, context.Canceled) {
				return 130
			}
			return 1
		}
		return 0
	}
	r := hostingResult{Operation: "hosting", Phase: "input", Outcome: "invalid-input"}
	write := func() int {
		code := 1
		switch r.Outcome {
		case "completed":
			code = 0
		case "invalid-input":
			code = 2
		case "canceled":
			code = 130
		}
		if json.NewEncoder(out).Encode(r) != nil {
			return 2
		}
		return code
	}
	if len(args) != 3 && len(args) != 4 {
		return write()
	}
	if args[1] != "--config" || (args[0] != "initialize" && args[0] != "observe") {
		return write()
	}
	r.Operation = "hosting." + args[0]
	if !hosting.Supported() {
		r.Outcome = hostingOutcome(hosting.ErrUnsupportedPlatform)
		return write()
	}
	if ctx == nil {
		return write()
	}
	if ctx.Err() != nil {
		r.Outcome = "canceled"
		return write()
	}
	endpoint := ""
	if len(args) == 4 {
		endpoint = args[3]
	}
	if telemetry.ValidateCollector(endpoint) != nil {
		return write()
	}
	raw, err := readBounded(args[2], 16<<10)
	if err != nil {
		return write()
	}
	defer clear(raw)
	p, err := decodeHostingConfig(raw, args[0])
	if err != nil {
		return write()
	}
	o, telemetryErr := telemetry.Open(endpoint)
	observedOperation := runtimeevent.LookupOperation(r.Operation)
	finish := o.Begin(observedOperation)
	r.Phase = "execute"
	result, err := executeHosting(ctx, args[0], p)
	if result.Sampled {
		observation, at, until := result.Snapshot.Observation(), result.Snapshot.ObservedAt(), result.Snapshot.ValidUntil()
		r.Observation, r.ObservedAt, r.ValidUntil = &observation, &at, &until
	}
	if result.CloseFailed {
		r.Phase = "close"
	}
	r.Outcome = hostingOutcome(err)
	finish(observedOperation.Classify(r.Phase, r.Outcome))
	delivery := o.CloseWithStatus(telemetryErr)
	_ = json.NewEncoder(diagnostic).Encode(struct{ Operation, Phase, Outcome, Telemetry string }{r.Operation, r.Phase, string(r.Outcome), string(delivery)})
	return write()
}

// executeHosting initializes a budget or obtains a joined observation.
func executeHosting(ctx context.Context, operation string, plan hostingConfig) (hosting.SampleResult, error) {
	switch operation {
	case "initialize":
		return hosting.SampleResult{}, hosting.InitializeContext(ctx, plan.Root, plan.Policy)
	case "observe":
		return hosting.SampleRoot(ctx, plan.Root, time.Second)
	default:
		return hosting.SampleResult{}, hosting.ErrInvalid
	}
}

// hostingOutcome classifies a local Hosting operation without exposing private causes.
func hostingOutcome(err error) string {
	switch {
	case errors.Is(err, hosting.ErrUncertain):
		return "storage-uncertain"
	case errors.Is(err, hosting.ErrUnsupportedPlatform):
		return "unsupported-platform"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "canceled"
	case errors.Is(err, hosting.ErrInvalid):
		return "invalid-input"
	case errors.Is(err, hosting.ErrCapacity):
		return "budget-exhausted"
	case err != nil:
		return "budget-unavailable"
	default:
		return "completed"
	}
}

// The original receiver owns joined cleanup. This local signal can only
// shorten its lifetime, never authenticate the operator or fund a request.
func watchLineStop(ctx context.Context) (context.Context, func(), error) {
	return lineguard.WatchStop(ctx)
}

// runManagedLine keeps the sole physical budget outside transport processes.
func runManagedLine(ctx context.Context, args []string, out io.Writer) int {
	if len(args) != 3 || args[1] != "--config" {
		return 2
	}
	raw, err := readBounded(args[2], 16<<10)
	if err != nil {
		return 2
	}
	defer clear(raw)
	var result hosting.LineReceipt
	if args[0] == "inspect-line" {
		plan, e := decodeHostingConfig(raw, "observe")
		if e != nil {
			return 2
		}
		result, err = hosting.InspectLine(ctx, plan.Root)
	} else {
		p, e := decodeLinePlan(raw)
		if e != nil {
			return 2
		}
		ports, e := lineguard.TakePorts(len(p.Work))
		if e != nil {
			return 1
		}
		defer ports.Close()
		result, err = hosting.RunLine(ctx, p, ports.Namespace, ports.Operator, ports.Supervisor, ports.Consumers)
	}
	if err != nil {
		return 1
	}
	if json.NewEncoder(out).Encode(result) != nil {
		return 1
	}
	return 0
}

type endpointLine interface {
	Context() context.Context
	PrepareTerminalContext(context.Context) error
}

func withEndpointLine(ctx context.Context, run func(endpointLine) error) (bool, error) {
	port, work, err := lineguard.EndpointPort()
	if err != nil {
		return true, err
	}
	if port == nil {
		return false, nil
	}
	defer port.Close()
	return true, hosting.WithLine(ctx, port, work, func(line hosting.LineUse) error { return run(line) })
}
