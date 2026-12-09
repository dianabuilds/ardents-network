package main

import (
	"fmt"
	"os"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/diagnostics/telemetry"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
	"github.com/dianabuilds/ardents-network/internal/host/process"
)

func main() {
	if code, handled := artifacts.RunOutputHelper(os.Args[1:]); handled {
		syscall.Exit(code)
	}
	ctx, stop := process.InterruptContext()
	work := func() int { return run(ctx, os.Args[1:], os.Stdout, os.Stderr) }
	code := 2
	switch os.Getenv("ARDENTS_LOCAL_METRICS") {
	case "":
		code = work()
	case "1":
		endpoint := os.Getenv("ARDENTS_METRICS_OTLP_ENDPOINT")
		observer, err := telemetry.Open(endpoint)
		var exporter measurement.Exporter
		if err != nil {
			exporter = measurement.UnavailableExporter()
		} else if observer != nil {
			exporter = observer
		}
		code = measurement.Run(artifacts.CommandOutput(ctx, os.Stderr), work, exporter)
	default:
		fmt.Fprintln(artifacts.CommandOutput(ctx, os.Stderr), "invalid local measurement configuration")
	}
	stop()
	os.Exit(code)
}
