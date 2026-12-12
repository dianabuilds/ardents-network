package service_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/aymanbagabas/go-pty"
)

const interactiveProductCommandTimeout = 30 * time.Second

type interactiveProductInput struct {
	prompt string
	value  string
	secret bool
}

type interactiveProductCapture struct {
	mu     sync.Mutex
	output bytes.Buffer
}

func (capture *interactiveProductCapture) Write(value []byte) (int, error) {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return capture.output.Write(value)
}

func (capture *interactiveProductCapture) bytes() []byte {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return append([]byte(nil), capture.output.Bytes()...)
}

func runInteractiveProductCommandResult(t *testing.T, directory, binary string, inputs []interactiveProductInput, arguments ...string) ([]byte, error) {
	t.Helper()
	return runInteractiveProductCommandUntil(t, directory, binary, inputs, "", arguments...)
}

func runInteractiveProductCommandUntil(t *testing.T, directory, binary string, inputs []interactiveProductInput, completion string, arguments ...string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), interactiveProductCommandTimeout)
	defer cancel()
	terminal, err := pty.New()
	if err != nil {
		t.Fatalf("open product pseudo-terminal: %v", err)
	}
	command := terminal.CommandContext(ctx, binary, arguments...)
	command.Dir = directory
	if err := command.Start(); err != nil {
		_ = terminal.Close()
		t.Fatalf("start interactive product command: %v", err)
	}
	capture := new(interactiveProductCapture)
	copyDone := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(capture, terminal)
		copyDone <- copyErr
	}()
	for _, input := range inputs {
		if err := waitForInteractivePrompt(ctx, capture, input.prompt); err != nil {
			_ = terminal.Close()
			_ = command.Wait()
			t.Fatalf("interactive product prompt: %v\n%s", err, capture.bytes())
		}
		if input.secret {
			if err := waitForInteractiveNoEcho(ctx, terminal); err != nil {
				_ = terminal.Close()
				_ = command.Wait()
				t.Fatalf("interactive product password terminal: %v\n%s", err, capture.bytes())
			}
		}
		if _, err := io.WriteString(terminal, input.value+interactiveProductLineEnding(input.secret)); err != nil {
			_ = terminal.Close()
			_ = command.Wait()
			t.Fatalf("write interactive product input: %v", err)
		}
	}
	waitErr := command.Wait()
	// Process exit can precede delivery of the final ConPTY output. Closing
	// the terminal also closes its output pipe, so keep the reader alive
	// until it has captured the expected record or the command deadline.
	if waitErr != nil {
		completion = ""
	}
	for _, input := range inputs {
		if input.value == "\x03" {
			completion = "context canceled"
		}
	}
	var terminalCauseErr error
	if completion != "" {
		terminalCauseErr = waitForInteractivePrompt(ctx, capture, completion)
	}
	closeErr := terminal.Close()
	select {
	case copyErr := <-copyDone:
		if copyErr != nil && !errors.Is(copyErr, io.EOF) && !errors.Is(copyErr, os.ErrClosed) &&
			!errors.Is(copyErr, errors.ErrUnsupported) && !isExpectedInteractiveProductReadError(copyErr) {
			t.Fatalf("read interactive product output: %v", copyErr)
		}
	case <-ctx.Done():
		t.Fatalf("interactive product output did not close: %v", ctx.Err())
	}
	output := capture.bytes()
	if terminalCauseErr != nil {
		t.Fatalf("terminal output %q not observed: %v / %q", completion, terminalCauseErr, output)
	}
	return output, errors.Join(waitErr, closeErr)
}

func waitForInteractivePrompt(ctx context.Context, capture *interactiveProductCapture, prompt string) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if bytes.Contains(capture.bytes(), []byte(prompt)) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
