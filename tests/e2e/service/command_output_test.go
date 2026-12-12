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
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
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
	_ = lease.Close()
	_ = signal.Close()
	t.Cleanup(func() {
		if owner.ProcessState == nil {
			_ = owner.Process.Kill()
			_ = owner.Wait()
		}
	})
	var marker [1]byte
	if _, err := io.ReadFull(ready, marker[:]); err != nil || marker[0] != 1 {
		t.Fatalf("owner did not send %d bytes: %v, marker %d", size, err, marker[0])
	}
	return owner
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
			for _, tc := range []outputCase{
				{"missing", nil, 0},
				{"extra", []string{"1", "2"}, 0},
				{"invalid", []string{"x"}, 0},
				{"zero", []string{"0"}, 0},
				{"negative", []string{"-1"}, 0},
				{"overflow", []string{"999999999999999999999999"}, 0},
				{"short", []string{"8"}, 7},
				{"large-short", []string{"134217728"}, 1},
				{"exact", []string{"8"}, 8},
				{"leading-zero", []string{"008"}, 8},
				{"plus", []string{"+8"}, 8},
				{"broken-pipe", []string{"8"}, 8},
				{"slow-reader", []string{strconv.Itoa(outputBodySize)}, outputBodySize},
				{"owner-before", []string{strconv.Itoa(outputBodySize)}, 0},
				{"owner-during", []string{strconv.Itoa(outputBodySize)}, outputBodySize / 2},
				{"owner-after", []string{strconv.Itoa(outputBodySize)}, outputBodySize},
			} {
				t.Run(tc.name, func(t *testing.T) {
					tc.check(t, program)
				})
			}
		})
	}
}

type outputCase struct {
	name string
	args []string
	send int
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
	if runtime.GOOS == "windows" {
		cmd.Stdout, cmd.Stderr = target, &status
	} else {
		cmd.Stdout = &status
		cmd.ExtraFiles = []*os.File{target}
	}
	var wantErrno syscall.Errno
	if tc.name == "broken-pipe" {
		_ = reader.Close()
		_, err := target.Write([]byte("x"))
		if !errors.As(err, &wantErrno) || wantErrno == 0 {
			t.Fatalf("reference broken pipe: %v", err)
		}
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = input.Close()
	_ = target.Close()
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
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
	if tc.name == "broken-pipe" {
		return
	}
	// Drain only after Wait. A blocked orphan must retire without a reader.
	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, rest...)
	if tc.name == "owner-after" {
		if len(got) == 0 || len(got) >= tc.send {
			t.Fatalf("expected partial output, got %d", len(got))
		}
	} else if (wantExit == 2 && len(got) != 0) || (wantExit == 0 && len(got) != tc.send) {
		t.Fatalf("target received %d bytes after sending %d", len(got), tc.send)
	}
	if !bytes.Equal(got, bytes.Repeat([]byte{'x'}, len(got))) {
		t.Fatal("target content changed")
	}
}

func (tc outputCase) feed(t *testing.T, ctx context.Context, lease, reader *os.File) ([]byte, int) {
	var got []byte
	wantExit := 2
	switch tc.name {
	case "owner-before", "owner-during", "owner-after":
		owner := outputOwner(t, ctx, lease, tc.send)
		if tc.name == "owner-after" {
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
	case "short", "large-short", "missing", "extra", "invalid", "zero", "negative", "overflow":
		if tc.send > 0 {
			if _, err := lease.Write(bytes.Repeat([]byte{'x'}, tc.send)); err != nil {
				t.Fatal(err)
			}
		}
		_ = lease.Close()
	default:
		wantExit = 0
		if _, err := lease.Write(bytes.Repeat([]byte{'x'}, tc.send)); err != nil {
			t.Fatal(err)
		}
		if tc.name == "slow-reader" {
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
