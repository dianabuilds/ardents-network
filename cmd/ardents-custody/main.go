package main

import (
	"fmt"
	"os"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/measurement"
	"github.com/dianabuilds/ardents-network/internal/domain/custody/command"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
	"github.com/dianabuilds/ardents-network/internal/host/process"
)

func main() {
	if code, handled := artifacts.RunOutputHelper(os.Args[1:]); handled {
		syscall.Exit(code)
	}
	ctx, cancel := process.InterruptContext()
	work := func() int {
		if err := command.Run(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Stdin); err != nil {
			diagnostic, finish := artifacts.FinalOutput(ctx, os.Stderr)
			defer finish()
			fmt.Fprintln(diagnostic, err)
			return 2
		}
		return 0
	}
	code := 2
	switch os.Getenv("ARDENTS_LOCAL_METRICS") {
	case "":
		code = work()
	case "1":
		code = measurement.Run(artifacts.CommandOutput(ctx, os.Stderr), work, nil)
	default:
		fmt.Fprintln(artifacts.CommandOutput(ctx, os.Stderr), "invalid local measurement configuration")
	}
	cancel()
	os.Exit(code)
}
