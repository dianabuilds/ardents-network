//go:build !linux && !darwin && !windows

package artifacts

import (
	"context"
	"io"
)

func writeCLIOutput(ctx context.Context, out io.Writer, raw []byte) error {
	return writeDirect(ctx, out, raw)
}
