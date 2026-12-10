//go:build linux

package main

import (
	"fmt"
	"os"

	"github.com/dianabuilds/ardents-network/internal/diagnostics/runner"
)

func main() {
	if err := runner.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
