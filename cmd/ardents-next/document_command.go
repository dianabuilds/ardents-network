package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/dianabuilds/ardents-network/internal/application/administration"
	appconsole "github.com/dianabuilds/ardents-network/internal/application/console"
	"github.com/dianabuilds/ardents-network/internal/application/document/localread"
)

var errDocumentUsage = errors.New("invalid document command arguments")

func runDocumentCommand(ctx context.Context, arguments []string, diagnostic io.Writer) int {
	if err := executeDocumentCommand(ctx, arguments); err != nil {
		if errors.Is(err, errDocumentUsage) {
			fmt.Fprintln(diagnostic, participantUsage)
			return 2
		}
		if arguments[0] == "publish" {
			fmt.Fprintln(diagnostic, administration.PublishFailure(err))
			return 1
		}
		fmt.Fprintln(diagnostic, documentCommandFailure(arguments[0], err))
		return 2
	}
	return 0
}

func documentCommandFailure(operation string, err error) string {
	if operation == "link" {
		switch {
		case errors.Is(err, context.Canceled):
			return "link cancelled"
		case errors.Is(err, context.DeadlineExceeded):
			return "link timed out"
		}
	}
	return localread.Failure(err)
}

func executeDocumentCommand(ctx context.Context, arguments []string) error {
	switch {
	case len(arguments) == 2 && arguments[0] == "link" && filepath.IsAbs(arguments[1]):
		return administration.PresentLocalLink(ctx, arguments[1])
	case len(arguments) == 3 && arguments[0] == "publish" && filepath.IsAbs(arguments[1]) && filepath.IsAbs(arguments[2]):
		return administration.PublishLocal(ctx, arguments[1], arguments[2])
	case len(arguments) == 2 && arguments[0] == "read" && filepath.IsAbs(arguments[1]):
		input, output, err := appconsole.Open()
		if err != nil {
			return err
		}
		return localread.Run(ctx, arguments[1], input, output)
	default:
		return errDocumentUsage
	}
}
