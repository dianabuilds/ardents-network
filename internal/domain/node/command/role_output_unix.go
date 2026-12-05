//go:build linux || darwin

package command

import (
	"context"
	"io"

	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
)

func writeNodeOutput(ctx context.Context, out io.Writer, raw []byte) error {
	return artifacts.WriteReport(ctx, out, raw)
}
