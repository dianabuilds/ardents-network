package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/dianabuilds/ardents-network/internal/application/administration"
	appconsole "github.com/dianabuilds/ardents-network/internal/application/console"
	"github.com/dianabuilds/ardents-network/internal/application/filetransfer/localread"
	"github.com/dianabuilds/ardents-network/internal/host/commandoutput"
)

var errDocumentUsage = errors.New("invalid document command arguments")

func runDocumentCommand(ctx context.Context, arguments []string, diagnostic io.Writer) int {
	if err := executeDocumentCommand(ctx, arguments); err != nil {
		if len(arguments) > 0 && arguments[0] == "link" {
			var finish context.CancelFunc
			diagnostic, finish = commandoutput.Final(ctx, diagnostic)
			defer finish()
		}
		if errors.Is(err, errDocumentUsage) {
			fmt.Fprintln(diagnostic, participantUsage)
			return 2
		}
		if arguments[0] == "publish" {
			fmt.Fprintln(diagnostic, administration.PublishFailure(err))
			return 1
		}
		if arguments[0] == "link" {
			if message := administration.LinkInterruption(err); message != "" {
				fmt.Fprintln(diagnostic, message)
				return 2
			}
		}
		fmt.Fprintln(diagnostic, localread.Failure(err))
		return 2
	}
	return 0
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
		if appconsole.IsTerminal(input) {
			return localread.RunInteractive(ctx, arguments[1], input, output)
		}
		return localread.Run(ctx, arguments[1], input, output)
	default:
		return errDocumentUsage
	}
}
