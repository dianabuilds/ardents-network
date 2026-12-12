package main

import (
	"context"
	"os"

	"github.com/dianabuilds/ardents-network/internal/host/worker"
)

func main() {
	if len(os.Args) != 3 || worker.ServeLifetime(context.Background(), os.Args[1], os.Args[2]) != nil {
		os.Exit(1)
	}
}
