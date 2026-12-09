package artifacts

import (
	"context"
	"io"
	"time"
)

type commandOutput struct {
	ctx context.Context
	out io.Writer
}

// CommandOutput binds local CLI writes to cancellation and a one-second
// native stream write limit. Ordinary regular files and synchronous in-memory
// projections use their original writer. The caller retains the output.
func CommandOutput(ctx context.Context, out io.Writer) io.Writer {
	return commandOutput{ctx, out}
}

func (w commandOutput) Write(raw []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(raw) == 0 {
		return 0, nil
	}
	if err := writeCLIOutput(w.ctx, w.out, raw); err != nil {
		return 0, err
	}
	return len(raw), nil
}

// FinalOutput gives a short terminal report a chance to reach an available
// sink after cancellation. A single grace period covers the canceled report.
func FinalOutput(ctx context.Context, out io.Writer) (io.Writer, context.CancelFunc) {
	if ctx.Err() == nil {
		return CommandOutput(ctx, out), func() {}
	}
	report, cancel := context.WithTimeout(context.WithoutCancel(ctx), 100*time.Millisecond)
	return CommandOutput(report, out), cancel
}

func writeDirect(ctx context.Context, out io.Writer, raw []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n, err := out.Write(raw)
	if err != nil {
		return err
	}
	if n != len(raw) {
		return io.ErrShortWrite
	}
	return ctx.Err()
}
