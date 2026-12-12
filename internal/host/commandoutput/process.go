//go:build linux || darwin || windows

package commandoutput

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strconv"
	"syscall"
)

const outputProcessArg = "--internal-write-output"

var errOutputProcess = errors.New("native output process did not confirm completion")

// RunHelper handles the internal entry point before command setup. The
// child owns only the payload on stdin and the inherited output handles.
func RunHelper(args []string) (int, bool) {
	if len(args) == 0 || args[0] != outputProcessArg {
		return 0, false
	}
	if len(args) != 2 {
		return 2, true
	}
	size, err := strconv.Atoi(args[1])
	if err != nil || size <= 0 {
		return 2, true
	}
	raw, err := readOutputPayload(os.Stdin, size)
	if err != nil {
		return 2, true
	}
	// Stdin remains open as long as the owner is alive. If the owner is
	// terminated during a blocking native write, EOF retires this process
	// without needing progress from the destination.
	go func() {
		var unused [1]byte
		_, _ = os.Stdin.Read(unused[:])
		syscall.Exit(2)
	}()
	output, status := outputHelperFiles()
	err = output(raw)
	var cause syscall.Errno
	if err != nil && !errors.As(err, &cause) {
		return 2, true
	}
	var encoded [4]byte
	binary.LittleEndian.PutUint32(encoded[:], uint32(cause))
	if _, err := status.Write(encoded[:]); err != nil {
		return 2, true
	}
	return 0, true
}

// Cover short reports without reserving more up front than the initial
// ReadAll buffer. Larger declarations are valid but do not predict input.
const exactPayloadLimit = 512

// readOutputPayload consumes only the declared body. The next read belongs
// to the owner watcher, which must start only after a complete body.
func readOutputPayload(input io.Reader, size int) ([]byte, error) {
	if size <= exactPayloadLimit {
		raw := make([]byte, size)
		_, err := io.ReadFull(input, raw)
		return raw, err
	}
	raw, err := io.ReadAll(io.LimitReader(input, int64(size)))
	if err == nil && len(raw) != size {
		err = io.ErrUnexpectedEOF
	}
	return raw, err
}

func writeOutputProcess(ctx context.Context, target *os.File, raw []byte) error {
	program, err := outputHelperProgram()
	if err != nil {
		return err
	}
	input, payload, err := os.Pipe()
	if err != nil {
		return err
	}
	reply, status, err := os.Pipe()
	if err != nil {
		return errors.Join(err, input.Close(), payload.Close())
	}
	pipes := outputPipes{input: input, payload: payload, reply: reply, status: status}
	return pipes.write(ctx, program, target, raw)
}

type outputPipes struct {
	input, payload *os.File
	reply, status  *os.File
}

// write consumes all four pipe ends, including when canceled before spawn.
func (pipes outputPipes) write(ctx context.Context, program string, target *os.File, raw []byte) error {
	var original *os.Process
	err := ctx.Err()
	if err == nil {
		args := []string{program, outputProcessArg, strconv.Itoa(len(raw))}
		original, err = os.StartProcess(program, args, outputProcessAttributes(pipes.input, pipes.status, target))
	}
	childEnds := errors.Join(pipes.input.Close(), pipes.status.Close())
	if err != nil {
		return withCloseError(err, errors.Join(childEnds, pipes.payload.Close(), pipes.reply.Close()))
	}
	return withCloseError(exchangeOutput(ctx, original, pipes.payload, pipes.reply, raw), childEnds)
}

// Preserve the exact cancellation or writer error on ordinary cleanup.
func withCloseError(result, closeErr error) error {
	if closeErr != nil {
		return errors.Join(result, closeErr)
	}
	return result
}

// exchangeOutput owns both parent pipe ends and the original process.
// A successful send retains the lease until the status exchange and Wait finish.
func exchangeOutput(ctx context.Context, original *os.Process, payload *os.File, reply io.ReadCloser, raw []byte) (returned error) {
	defer func() {
		closeErr := payload.Close()
		if errors.Is(closeErr, os.ErrClosed) { // Failed send already closed the lease.
			closeErr = nil
		}
		returned = withCloseError(returned, errors.Join(closeErr, reply.Close()))
	}()
	// Keep the original PID unreaped until the interruption decision. The
	// child retains its status FD until exit, so EOF lets us wait without a
	// concurrent Kill racing the reuse of an already reaped PID.
	type result struct {
		cause syscall.Errno
		err   error
	}
	var outcome result
	done := make(chan struct{})
	go func() {
		defer close(done)
		var sendErr error
		if ctx.Err() == nil {
			_, sendErr = payload.Write(raw)
		}
		if sendErr != nil {
			sendErr = withCloseError(sendErr, payload.Close())
		}
		var encoded [5]byte
		count, readErr := io.ReadFull(reply, encoded[:])
		if count != 4 || readErr != io.ErrUnexpectedEOF {
			outcome = result{err: errors.Join(errOutputProcess, sendErr, readErr)}
			return
		}
		outcome = result{cause: syscall.Errno(binary.LittleEndian.Uint32(encoded[:4])), err: sendErr}
	}()
	var killErr error
	select {
	case <-done:
		if outcome.err != nil {
			killErr = original.Kill()
		}
	case <-ctx.Done():
		killErr = original.Kill()
		<-done
	}
	if errors.Is(killErr, os.ErrProcessDone) {
		killErr = nil
	}
	state, waitErr := original.Wait()
	if waitErr != nil || killErr != nil {
		return errors.Join(errOutputProcess, ctx.Err(), killErr, waitErr, outcome.err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !state.Success() {
		return errors.Join(errOutputProcess, outcome.err)
	}
	if outcome.err != nil {
		return outcome.err
	}
	if outcome.cause != 0 {
		return outcome.cause
	}
	return nil
}
