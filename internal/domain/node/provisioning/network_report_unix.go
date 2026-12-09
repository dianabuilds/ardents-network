//go:build linux || darwin

package provisioning

import (
	"context"
	"github.com/dianabuilds/ardents-network/internal/host/commandoutput"
	"io"
)

func writeNetworkArtifactReport(ctx context.Context, out io.Writer, raw []byte) error {
	return commandoutput.WriteReport(ctx, out, raw)
}
