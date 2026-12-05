//go:build !linux && !darwin

package command

import (
	"context"
	"io"
)

// Unsupported Node platforms still render their existing refusal.
func writeNodeOutput(ctx context.Context, out io.Writer, raw []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	count, err := out.Write(raw)
	if err != nil {
		return err
	}
	if count != len(raw) {
		return io.ErrShortWrite
	}
	return ctx.Err()
}
