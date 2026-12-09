package console

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestRunCancellationClosesOriginalInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		input, writer := io.Pipe()
		defer input.Close()
		defer writer.Close()
		var output bytes.Buffer
		done := make(chan int, 1)
		go func() {
			done <- Run(ctx, input, &output, func(_ context.Context, request []byte) (any, bool, error) {
				return string(request), false, nil
			})
		}()
		if _, err := io.WriteString(writer, "status\n"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if output.String() != "\"status\"\n" {
			t.Fatalf("original conversation did not render the request: %q", output.String())
		}
		cancel()
		synctest.Wait()
		select {
		case code := <-done:
			if code != 130 {
				t.Fatalf("canceled conversation returned %d", code)
			}
		default:
			t.Fatal("canceled conversation still holds the original input")
		}
		if _, err := io.WriteString(writer, "late\n"); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("cancellation left the original input open: %v", err)
		}
	})
}

func TestRunStepCancellation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		deadline bool
		idle     bool
	}{
		{name: "caller"},
		{name: "conversation deadline", deadline: true},
		{name: "conversation deadline while idle", deadline: true, idle: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var input io.ReadCloser = io.NopCloser(strings.NewReader("status\n"))
				if tc.idle {
					reader, writer := io.Pipe()
					defer writer.Close()
					input = reader
				}
				start := time.Now()
				var output bytes.Buffer
				got := Run(ctx, input, &output, func(stepCtx context.Context, _ []byte) (any, bool, error) {
					if !tc.deadline {
						cancel()
					}
					<-stepCtx.Done()
					return nil, true, stepCtx.Err()
				})
				if got != 130 || output.Len() != 0 {
					t.Fatalf("interrupted conversation returned %d, output %q", got, output.String())
				}
				if tc.deadline && time.Since(start) != 5*time.Minute {
					t.Fatalf("conversation deadline elapsed after %s", time.Since(start))
				}
			})
		})
	}
}

func TestRunStepOutput(t *testing.T) {
	step := func(context.Context, []byte) (any, bool, error) {
		return "ok", true, nil
	}
	input := func() io.ReadCloser { return io.NopCloser(strings.NewReader("close\n")) }
	var output bytes.Buffer
	if code := Run(t.Context(), input(), &output, step); code != 0 || output.String() != "\"ok\"\n" {
		t.Fatalf("successful step returned %d, output %q", code, output.String())
	}
	_, writer := io.Pipe()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if code := Run(t.Context(), input(), writer, step); code != 2 {
		t.Fatalf("ordinary write failure returned %d, want 2", code)
	}
	output.Reset()
	oversized := io.NopCloser(strings.NewReader(strings.Repeat("x", 64<<10) + "\n"))
	if code := Run(t.Context(), oversized, &output, step); code != 2 || output.Len() != 0 {
		t.Fatalf("oversized input returned %d, output %q", code, output.String())
	}

	// Cancellation can interrupt a response write even after the step returns.
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		reader, writer := io.Pipe()
		defer reader.Close()
		done := make(chan int, 1)
		go func() { done <- Run(ctx, input(), writer, step) }()
		synctest.Wait()
		cancel()
		if code := <-done; code != 130 {
			t.Fatalf("interrupted response write returned %d, want 130", code)
		}
	})
}
