//go:build linux || darwin || windows

package artifacts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if code, handled := RunOutputHelper(os.Args[1:]); handled {
		syscall.Exit(code)
	}
	os.Exit(m.Run())
}

func TestCLIOutputKeepsFileRedirectionAndFinalReport(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "report")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := fmt.Fprintln(CommandOutput(ctx, file), "first"); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := fmt.Fprintln(CommandOutput(ctx, file), "ignored"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write = %v", err)
	}
	report, finish := FinalOutput(ctx, file)
	defer finish()
	if _, err := fmt.Fprintln(report, "final"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file.Name())
	if err != nil || string(raw) != "first\nfinal\n" {
		t.Fatalf("redirected output = %q, %v", raw, err)
	}
}

func TestCLIOutputCancelsAndJoinsNativePipe(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	_ = writer.Fd()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	payload := bytes.Repeat([]byte("record\n"), 1<<20)
	done := make(chan error, 1)
	go func() {
		_, err := CommandOutput(ctx, writer).Write(payload)
		done <- err
	}()
	// Observe physical progress before canceling, then leave the reader idle.
	started := make(chan error, 1)
	go func() {
		var first [1]byte
		_, err := io.ReadFull(reader, first[:])
		started <- err
	}()
	select {
	case err := <-started:
		if err != nil {
			t.Fatal(err)
		}
	case err := <-done:
		t.Fatalf("output finished without a reader: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("native output never started")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("output error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("native output did not join")
	}
}
