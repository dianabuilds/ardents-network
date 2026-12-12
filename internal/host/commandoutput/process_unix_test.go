//go:build linux || darwin

package commandoutput

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestBorrowedPipeOutputPreservesAliases(t *testing.T) {
	writers := map[string]func(context.Context, io.Writer, []byte) error{
		"report": WriteReport, "receipt": WriteReceipt,
	}
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			for _, mode := range []string{"blocking", "nonblocking", "partial-cancellation"} {
				t.Run(mode, func(t *testing.T) {
					reader, writer, err := os.Pipe()
					if err != nil {
						t.Fatal(err)
					}
					defer reader.Close()
					defer writer.Close()
					if mode != "nonblocking" {
						_ = writer.Fd() // Deliberately make the fixture blocking.
					}
					alias := os.NewFile(uintptr(outputFcntl(t, writer, unix.F_DUPFD_CLOEXEC)), "output-alias")
					defer alias.Close()
					before := outputFcntl(t, writer, unix.F_GETFL)
					if got := outputFcntl(t, alias, unix.F_GETFL); got != before {
						t.Fatalf("alias = %#x, original = %#x", got, before)
					}
					payload := []byte("native output\n")
					if mode == "partial-cancellation" {
						testPartialOutputJoin(t, write, reader, writer, alias, before)
						return
					}
					if err := write(t.Context(), writer, payload); err != nil {
						t.Fatal(err)
					}
					assertOutputFlags(t, before, writer, alias)
					if err := reader.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
						t.Fatal(err)
					}
					got := make([]byte, len(payload))
					if _, err := io.ReadFull(reader, got); err != nil || !bytes.Equal(got, payload) {
						t.Fatalf("output = %q, %v", got, err)
					}
				})
			}
		})
	}
}

func testPartialOutputJoin(t *testing.T, write func(context.Context, io.Writer, []byte) error, reader, writer, alias *os.File, flags int) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	payload := bytes.Repeat([]byte("native-prefix:"), 1<<18)
	done := make(chan error, 1)
	go func() { done <- write(ctx, writer, payload) }()
	// The payload cannot fit. Observe a written byte before cancellation,
	// then leave the reader idle until the call returns.
	if err := reader.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	first := make([]byte, 1)
	if _, err := io.ReadFull(reader, first); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatalf("cancellation = %v", err)
	}
	assertOutputFlags(t, flags, writer, alias)
	if err := errors.Join(writer.Close(), alias.Close()); err != nil {
		t.Fatal(err)
	}
	remaining, err := io.ReadAll(reader)
	got := append(first, remaining...)
	if err != nil || len(got) >= len(payload) || !bytes.HasPrefix(payload, got) {
		t.Fatalf("joined output = %d bytes, %v, prefix=%v", len(got), err, bytes.HasPrefix(payload, got))
	}
}

func assertOutputFlags(t *testing.T, before int, files ...*os.File) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		before |= 0x10000 // XNU FWASWRITTEN
	}
	for _, file := range files {
		if got := outputFcntl(t, file, unix.F_GETFL); got != before {
			t.Errorf("flags after write = %#x, want %#x", got, before)
		}
	}
}

func outputFcntl(t *testing.T, file *os.File, command int) int {
	t.Helper()
	conn, err := file.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var result int
	var opErr error
	controlErr := conn.Control(func(fd uintptr) { result, opErr = unix.FcntlInt(fd, command, 0) })
	if err := errors.Join(controlErr, opErr); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestOutputHelperStartsOutsideOwnerSignalGroup(t *testing.T) {
	input, lease, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer lease.Close()
	program, err := outputHelperProgram()
	if err != nil {
		t.Fatal(err)
	}
	child, err := os.StartProcess(program, []string{program, outputProcessArg, "1"}, outputProcessAttributes(input, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = lease.Close()
		_, _ = child.Wait()
	}()
	session, err := unix.Getsid(child.Pid)
	if err != nil || session != child.Pid {
		t.Fatalf("helper session = %d, PID = %d, error = %v", session, child.Pid, err)
	}
	group, err := unix.Getpgid(child.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if group != child.Pid || group == unix.Getpgrp() {
		t.Fatalf("output helper group = %d, helper PID = %d, owner group = %d", group, child.Pid, unix.Getpgrp())
	}
}
