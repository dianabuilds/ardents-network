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
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, int64(size)))
	if err != nil || len(raw) != size {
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
		_ = payload.Close()
		return errors.Join(err, input.Close())
	}
	var original *os.Process
	if err = ctx.Err(); err == nil {
		original, err = os.StartProcess(program, []string{program, outputProcessArg, strconv.Itoa(len(raw))}, outputProcessAttributes(input, status, target))
	}
	_ = input.Close()
	_ = status.Close()
	if err != nil {
		_ = payload.Close()
		_ = reply.Close()
		return err
	}
	return exchangeOutput(ctx, original, payload, reply, raw)
}

// exchangeOutput takes ownership of both parent pipe ends and the original
// process. The lease stays open until the status exchange and Wait finish.
func exchangeOutput(ctx context.Context, original *os.Process, payload, reply *os.File, raw []byte) error {
	defer payload.Close()
	defer reply.Close()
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
			_ = payload.Close()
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
