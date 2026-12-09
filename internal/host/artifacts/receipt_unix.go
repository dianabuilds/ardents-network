//go:build linux || darwin

package artifacts

import (
	"context"
	"errors"
	"io"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type outputKind uint8

const (
	receiptOutput outputKind = iota
	reportOutput
	cliOutput
)

// WriteReceipt completes one bounded write to the caller-owned output.
func WriteReceipt(parent context.Context, out io.Writer, raw []byte) error {
	return writeOutput(parent, out, raw, receiptOutput)
}

// WriteReport writes a command report without replacing its original writer
// error with a receipt failure. An already canceled report never opens output.
func WriteReport(parent context.Context, out io.Writer, raw []byte) error {
	if err := parent.Err(); err != nil {
		return err
	}
	return writeOutput(parent, out, raw, reportOutput)
}

func writeCLIOutput(ctx context.Context, out io.Writer, raw []byte) error {
	return writeOutput(ctx, out, raw, cliOutput)
}

func writeOutput(parent context.Context, out io.Writer, raw []byte, kind outputKind) error {
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	file, native := out.(*os.File)
	if !native {
		if err := ctx.Err(); err != nil && kind != reportOutput {
			return err
		}
		count, err := out.Write(raw)
		switch {
		case kind == receiptOutput && (err != nil || count != len(raw)):
			return errors.Join(io.ErrShortWrite, err)
		case err != nil:
			return err
		case count != len(raw):
			return io.ErrShortWrite
		}
		return ctx.Err()
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if kind == cliOutput && info.Mode().IsRegular() {
		return writeDirect(ctx, out, raw)
	}
	if info.Mode()&(os.ModeNamedPipe|os.ModeCharDevice|os.ModeSocket) == 0 {
		if kind != receiptOutput {
			return errors.New("command report requires interruptible output")
		}
		return errors.New("artifact receipt requires interruptible native output")
	}
	conn, err := file.SyscallConn()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil || len(raw) == 0 {
		return err
	}
	socket := info.Mode()&os.ModeSocket != 0
	var target *os.File
	var prepareErr error
	if !socket {
		err := conn.Control(func(fd uintptr) {
			var flags int
			flags, prepareErr = unix.FcntlInt(fd, unix.F_GETFL, 0)
			if prepareErr != nil || flags&syscall.O_NONBLOCK != 0 {
				return
			}
			var dup int
			dup, prepareErr = unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 0)
			if prepareErr == nil {
				target = os.NewFile(uintptr(dup), "output")
			}
		})
		if err != nil {
			return err
		}
		if prepareErr != nil {
			return prepareErr
		}
	}
	if target != nil {
		defer target.Close()
		return writeOutputProcess(ctx, target, raw)
	}
	return writeNativeOutput(ctx, raw, func(data []byte) (count int, writeErr error) {
		err := conn.Control(func(fd uintptr) {
			if socket {
				count, writeErr = unix.SendmsgN(int(fd), data, nil, nil, unix.MSG_DONTWAIT|unix.MSG_NOSIGNAL)
			} else {
				count, writeErr = syscall.Write(int(fd), data)
			}
		})
		if err != nil {
			return 0, err
		}
		return count, writeErr
	})
}

func writeNativeOutput(ctx context.Context, raw []byte, write func([]byte) (int, error)) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for len(raw) != 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		count, err := write(raw)
		if count > 0 {
			raw = raw[count:]
		}
		if err == nil {
			if count == 0 {
				return io.ErrShortWrite
			}
			continue
		}
		if !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

// Refuse presents the selected public failure without disclosing native details.
func Refuse(cause error, message string) error {
	return &refusal{cause, message}
}

type refusal struct {
	cause   error
	message string
}

func (e *refusal) Error() string { return e.message }
func (e *refusal) Unwrap() error { return e.cause }
