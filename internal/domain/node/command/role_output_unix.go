//go:build linux || darwin

package command

import (
	"context"
	"github.com/dianabuilds/ardents-network/internal/host/commandoutput"
	"io"
)

func writeNodeOutput(ctx context.Context, out io.Writer, raw []byte) error {
	return commandoutput.WriteReport(ctx, out, raw)
}
