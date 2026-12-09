package main

import (
	"context"
	"fmt"
	"io"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/timeline"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
)

func runDiagnostics(ctx context.Context, args []string, input io.ReadCloser, output, diagnostic io.Writer) int {
	if len(args) != 1 || args[0] != "timeline" {
		fmt.Fprintln(diagnostic, "usage: ardents-next diagnostics timeline")
		return 2
	}
	if err := timeline.Project(ctx, input, artifacts.CommandOutput(ctx, output)); err != nil {
		report, finish := artifacts.FinalOutput(ctx, diagnostic)
		defer finish()
		fmt.Fprintln(report, err)
		return 1
	}
	return 0
}
