//go:build linux || darwin || windows

package commandoutput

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
	if len(os.Args) == 3 && os.Args[1] == "--test-output-peer" {
		syscall.Exit(runOutputPeer(os.Args[2]))
	}
	if code, handled := RunHelper(os.Args[1:]); handled {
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
	if _, err := fmt.Fprintln(Writer(ctx, file), "first"); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := fmt.Fprintln(Writer(ctx, file), "ignored"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write = %v", err)
	}
	report, finish := Final(ctx, file)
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
		_, err := Writer(ctx, writer).Write(payload)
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

func TestOutputHelperStopsWhenOwnerLeaseCloses(t *testing.T) {
	input, lease, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	reply, status, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reply.Close()
	reader, target, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	program, err := outputHelperProgram()
	if err != nil {
		t.Fatal(err)
	}
	const size = 4 << 20
	child, err := os.StartProcess(program, []string{program, outputProcessArg, fmt.Sprint(size)}, outputProcessAttributes(input, status, target))
	_ = input.Close()
	_ = status.Close()
	_ = target.Close()
	if err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	var waitErr error
	go func() {
		defer close(waited)
		state, err := child.Wait()
		if err == nil && state.ExitCode() != 2 {
			err = fmt.Errorf("helper exit = %v, want status 2", state)
		}
		waitErr = err
	}()
	defer func() {
		_ = child.Kill()
		<-waited
	}()
	progress := make(chan error, 1)
	go func() {
		var first [1]byte
		_, err := io.ReadFull(reader, first[:])
		progress <- err
	}()
	sent := make(chan error, 1)
	go func() {
		_, err := lease.Write(make([]byte, size))
		sent <- err
	}()
	select {
	case err := <-sent:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("helper never received its payload")
	}
	select {
	case err := <-progress:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("helper never started native output")
	}
	// The remaining payload cannot fit, and no further reads will occur.
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-waited:
		if waitErr != nil {
			t.Fatal(waitErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("helper survived loss of its owner lease")
	}
}
