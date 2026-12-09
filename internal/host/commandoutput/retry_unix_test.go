//go:build linux || darwin

package commandoutput

import (
	"context"
	"errors"
	"io"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestNativeOutputRetriesOnlyUnwrittenBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		steps := []struct {
			want  string
			count int
			err   error
		}{
			{"abcdef", 2, nil},
			{"cdef", 1, syscall.EINTR},
			{"def", 0, syscall.EAGAIN},
			{"def", 0, syscall.EWOULDBLOCK},
			{"def", 3, nil},
		}
		calls := 0
		err := writeNativeOutput(t.Context(), []byte("abcdef"), func(raw []byte) (int, error) {
			if calls >= len(steps) {
				t.Fatal("unexpected extra write")
			}
			step := steps[calls]
			calls++
			if string(raw) != step.want {
				t.Fatalf("write %d = %q, want %q", calls, raw, step.want)
			}
			return step.count, step.err
		})
		if err != nil || calls != len(steps) {
			t.Fatalf("result = %v after %d writes", err, calls)
		}
	})
}

func TestNativeOutputRetryKeepsAbsoluteDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Millisecond)
		defer cancel()
		calls := 0
		err := writeNativeOutput(ctx, []byte("record"), func([]byte) (int, error) {
			calls++
			return 0, syscall.EAGAIN
		})
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 12*time.Millisecond || calls != 3 {
			t.Fatalf("result = %v, elapsed = %v, calls = %d", err, time.Since(start), calls)
		}
	})
}

func TestNativeOutputCancellationStopsRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		calls := 0
		err := writeNativeOutput(ctx, []byte("record"), func([]byte) (int, error) {
			calls++
			cancel()
			return 0, syscall.EINTR
		})
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("result = %v after %d writes", err, calls)
		}
	})
}

func TestNativeOutputStopsOnTerminalResult(t *testing.T) {
	for _, tc := range []struct {
		name      string
		raw       string
		count     int
		err, want error
		calls     int
	}{
		{name: "empty"},
		{name: "zero-progress", raw: "record", want: io.ErrShortWrite, calls: 1},
		{name: "broken-pipe", raw: "record", err: syscall.EPIPE, want: syscall.EPIPE, calls: 1},
		{name: "partial-failure", raw: "record", count: 2, err: syscall.EBADF, want: syscall.EBADF, calls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := writeNativeOutput(t.Context(), []byte(tc.raw), func([]byte) (int, error) { calls++; return tc.count, tc.err })
			if err != tc.want || calls != tc.calls {
				t.Fatalf("result = %v after %d writes", err, calls)
			}
		})
	}
}

// BenchmarkNativeOutputImmediate isolates retry-loop overhead with a successful
// native-write stub. It does not measure a syscall or network throughput.
func BenchmarkNativeOutputImmediate(b *testing.B) {
	raw := make([]byte, 1024)
	ctx := context.Background()
	write := func(raw []byte) (int, error) { return len(raw), nil }
	b.ReportAllocs()
	for b.Loop() {
		if err := writeNativeOutput(ctx, raw, write); err != nil {
			b.Fatal(err)
		}
	}
}
