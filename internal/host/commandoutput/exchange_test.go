//go:build linux || darwin || windows

package commandoutput

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// A real subprocess holds one side of the exchange at a boundary that
// RunHelper normally crosses immediately. The target signals progress.
func runOutputPeer(mode string) int {
	write, status := outputHelperFiles()
	var first [1]byte
	if _, err := io.ReadFull(os.Stdin, first[:]); err != nil || first[0] != 'p' {
		return 3
	}
	var reply [5]byte
	switch mode {
	case "feed", "status":
		if mode == "status" {
			if _, err := status.Write(reply[:4]); err != nil {
				return 3
			}
		}
		if err := write(first[:]); err != nil {
			return 3
		}
		// Keep both pipes open until the parent kills this child.
		time.Sleep(time.Minute)
		return 3
	case "failed-exit":
		if _, err := status.Write(reply[:4]); err != nil {
			return 3
		}
		return 2
	case "errno":
		binary.LittleEndian.PutUint32(reply[:], uint32(syscall.EACCES))
		if _, err := status.Write(reply[:4]); err != nil {
			return 3
		}
	default:
		n, err := strconv.Atoi(mode)
		if err != nil || n < 0 || n > len(reply) {
			return 3
		}
		if _, err := status.Write(reply[:n]); err != nil {
			return 3
		}
	}
	return 0
}

func outputPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

func TestOutputExchangeJoinsOriginalProcess(t *testing.T) {
	program, err := outputHelperProgram()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode string
		want error
	}{
		{"feed", context.Canceled}, {"status", context.Canceled},
		{"0", errOutputProcess}, {"1", errOutputProcess}, {"2", errOutputProcess},
		{"3", errOutputProcess}, {"4", nil}, {"5", errOutputProcess},
		{"failed-exit", errOutputProcess}, {"errno", syscall.EACCES},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			input, payload := outputPipe(t)
			reply, status := outputPipe(t)
			progress, target := outputPipe(t)
			original, err := os.StartProcess(program, []string{program, "--test-output-peer", tc.mode},
				outputProcessAttributes(input, status, target))
			if err != nil {
				t.Fatal(err)
			}
			_ = input.Close()
			_ = status.Close()
			_ = target.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			body := []byte("p")
			if tc.mode == "feed" {
				body = bytes.Repeat(body, 4<<20)
			}
			result := make(chan error, 1)
			go func() { result <- exchangeOutput(ctx, original, payload, reply, body) }()
			watchdog := time.AfterFunc(10*time.Second, func() {
				cancel()
				_ = original.Kill()
			})

			if tc.want == context.Canceled {
				var marker [1]byte
				if _, err := io.ReadFull(progress, marker[:]); err != nil || marker[0] != 'p' {
					t.Errorf("peer failed to reach %s: marker %q, error %v", tc.mode, marker, err)
				}
				cancel()
			}
			got := <-result
			if !watchdog.Stop() {
				t.Fatal("watchdog interrupted the exchange")
			}
			if !errors.Is(got, tc.want) {
				t.Errorf("exchange returned %v, want %v", got, tc.want)
			}
			// Windows releases its process handle in Wait. Unix marks the
			// process done while retaining its PID for diagnostics.
			retired := os.ErrProcessDone
			if runtime.GOOS == "windows" {
				retired = syscall.EINVAL
			}
			if err := original.Kill(); !errors.Is(err, retired) {
				_, _ = original.Wait()
				t.Fatalf("returned before original process was reaped: Kill = %v", err)
			}
			for _, file := range []*os.File{payload, reply} {
				if err := file.Close(); !errors.Is(err, os.ErrClosed) {
					t.Fatalf("exchange retained %s: %v", file.Name(), err)
				}
			}
		})
	}
	stacks := make([]byte, 1<<20)
	n := runtime.Stack(stacks, true)
	if n == len(stacks) || bytes.Contains(stacks[:n], []byte("commandoutput.exchangeOutput.func")) {
		t.Fatal("cannot confirm retirement of the exchange goroutine")
	}
}
