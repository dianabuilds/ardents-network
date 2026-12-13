//go:build linux || darwin || windows

package service_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"
)

const outputBodySize = 4 << 20

func commandPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, file := range []*os.File{r, w} {
			if err := file.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
				t.Error(err)
			}
		}
	})
	return r, w
}

// The test retains Wait on the actual CLI. Only the feeder inherits the
// write end of its stdin, so killing the feeder removes the entire lease.
func outputOwner(t *testing.T, ctx context.Context, lease *os.File, size int) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	owner := exec.CommandContext(ctx, executable, "-test.run=^TestCommandOutputHelper$")
	owner.Env = []string{"ARDENTS_TEST_OUTPUT_BYTES=" + strconv.Itoa(size)}
	owner.Stdout = lease
	ready, signal := commandPipe(t)
	owner.Stderr = signal
	control, _ := commandPipe(t)
	owner.Stdin = control
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(lease.Close(), signal.Close()); err != nil {
		t.Error(err)
	}
	t.Cleanup(func() { stopOutputCommand(t, owner) })
	var marker [1]byte
	if _, err := io.ReadFull(ready, marker[:]); err != nil || marker[0] != 1 {
		t.Fatalf("owner did not send %d bytes: %v, marker %d", size, err, marker[0])
	}
	return owner
}

func stopOutputCommand(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if cmd.ProcessState != nil {
		return
	}
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Error(err)
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); err != nil && !errors.As(err, &exit) {
		t.Error(err)
	}
}

func TestCommandOutputHelper(t *testing.T) {
	if count, ok := os.LookupEnv("ARDENTS_TEST_OUTPUT_BYTES"); ok {
		n, err := strconv.Atoi(count)
		if err != nil || n < 0 || n > outputBodySize {
			t.Fatal("invalid feeder size")
		}
		if _, err := os.Stdout.Write(bytes.Repeat([]byte{'x'}, n)); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stderr.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
		var release [1]byte
		_, _ = os.Stdin.Read(release[:])
		t.Fatal("owner released before termination")
	}
	for _, name := range []string{"ardents-next", "ardents-custody"} {
		t.Run(name, func(t *testing.T) {
			program := buildProductCommand(t, name)
			large := []string{strconv.Itoa(outputBodySize)}
			for _, tc := range []outputCase{
				{"missing", nil, 0, rejectInput},
				{"extra", []string{"1", "2"}, 0, rejectInput},
				{"invalid", []string{"x"}, 0, rejectInput},
				{"zero", []string{"0"}, 0, rejectInput},
				{"negative", []string{"-1"}, 0, rejectInput},
				{"overflow", []string{"999999999999999999999999"}, 0, rejectInput},
				{"short", []string{"8"}, 7, rejectInput},
				{"large-short", []string{"134217728"}, 1, rejectInput},
				{"exact", []string{"8"}, 8, completeOutput},
				{"leading-zero", []string{"008"}, 8, completeOutput},
				{"plus", []string{"+8"}, 8, completeOutput},
				{"broken-pipe", []string{"8"}, 8, brokenTarget},
				{"broken-status", []string{"8"}, 8, brokenStatus},
				{"slow-reader", large, outputBodySize, slowReader},
				{"owner-before", large, 0, loseOwner},
				{"owner-during", large, outputBodySize / 2, loseOwner},
				{"owner-after", large, outputBodySize, loseOwner},
			} {
				t.Run(tc.name, func(t *testing.T) { tc.check(t, program) })
			}
		})
	}
}

type outputScenario int

const (
	rejectInput outputScenario = iota
	completeOutput
	brokenTarget
	brokenStatus
	slowReader
	loseOwner
)

type outputCase struct {
	name     string
	args     []string
	send     int
	scenario outputScenario
}

func (tc outputCase) check(t *testing.T, program string) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	input, lease := commandPipe(t)
	reader, target := commandPipe(t)
	cmd := exec.CommandContext(ctx, program, append([]string{"--internal-write-output"}, tc.args...)...)
	cmd.Env = []string{}
	cmd.Stdin = input
	var status bytes.Buffer
	var statusSink io.Writer = &status
	if tc.scenario == brokenStatus {
		// On Unix this is stdout. Without SIGPIPE handling, the kernel
		// would terminate the process instead of the helper returning 2.
		readEnd, writeEnd := commandPipe(t)
		if err := readEnd.Close(); err != nil {
			t.Fatal(err)
		}
		statusSink = writeEnd
	}
	if runtime.GOOS == "windows" {
		cmd.Stdout, cmd.Stderr = target, statusSink
	} else {
		cmd.Stdout = statusSink
		cmd.ExtraFiles = []*os.File{target}
	}
	var wantErrno syscall.Errno
	if tc.scenario == brokenTarget {
		if err := reader.Close(); err != nil {
			t.Fatal(err)
		}
		_, err := target.Write([]byte("x"))
		if !errors.As(err, &wantErrno) || wantErrno == 0 {
			t.Fatalf("reference broken pipe: %v", err)
		}
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer stopOutputCommand(t, cmd)
	if err := errors.Join(input.Close(), target.Close()); err != nil {
		t.Fatal(err)
	}
	got, wantExit := tc.feed(t, ctx, lease, reader)
	err := cmd.Wait()
	if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != wantExit || (wantExit == 0 && err != nil) {
		t.Fatalf("helper: %v, state %v, watchdog %v", err, cmd.ProcessState, ctx.Err())
	}
	var expected []byte
	if wantExit == 0 {
		expected = binary.LittleEndian.AppendUint32(nil, uint32(wantErrno))
	}
	if !bytes.Equal(status.Bytes(), expected) {
		t.Fatalf("status %x, want %x", status.Bytes(), expected)
	}
	if tc.scenario == brokenTarget {
		return
	}
	// Drain only after Wait. A blocked orphan must retire without a reader.
	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, rest...)
	if tc.scenario == loseOwner && tc.send == outputBodySize {
		if len(got) == 0 || len(got) >= tc.send {
			t.Fatalf("expected partial output, got %d", len(got))
		}
	} else {
		want := tc.send
		if tc.scenario == rejectInput || tc.scenario == loseOwner {
			want = 0
		}
		if len(got) != want {
			t.Fatalf("target received %d bytes after sending %d", len(got), tc.send)
		}
	}
	if !bytes.Equal(got, bytes.Repeat([]byte{'x'}, len(got))) {
		t.Fatal("target content changed")
	}
}

func (tc outputCase) feed(t *testing.T, ctx context.Context, lease, reader *os.File) ([]byte, int) {
	var got []byte
	wantExit := 2
	switch tc.scenario {
	case loseOwner:
		owner := outputOwner(t, ctx, lease, tc.send)
		if tc.send == outputBodySize {
			got = make([]byte, 1)
			if _, err := io.ReadFull(reader, got); err != nil {
				t.Fatal(err)
			}
		}
		if err := owner.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		var exit *exec.ExitError
		if !errors.As(owner.Wait(), &exit) {
			t.Fatal("owner did not terminate abnormally")
		}
	case rejectInput:
		if tc.send > 0 {
			if _, err := lease.Write(bytes.Repeat([]byte{'x'}, tc.send)); err != nil {
				t.Fatal(err)
			}
		}
		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
	default:
		if tc.scenario != brokenStatus {
			wantExit = 0
		}
		if _, err := lease.Write(bytes.Repeat([]byte{'x'}, tc.send)); err != nil {
			t.Fatal(err)
		}
		if tc.scenario == slowReader {
			// Pause between chunks while retaining the lease through Wait.
			got = make([]byte, tc.send)
			const chunk = 64 << 10
			for i := 0; i < len(got); i += chunk {
				if _, err := io.ReadFull(reader, got[i:i+chunk]); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Millisecond)
			}
		}
	}

	return got, wantExit
}
