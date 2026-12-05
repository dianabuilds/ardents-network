//go:build linux

package service_test

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

	pty "github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/unix"
)

func TestCustodySIGTERMRestoresTerminal(t *testing.T) {
	binary := buildProductCommand(t, "ardents-custody")
	directory := t.TempDir()
	terminal, err := pty.New()
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	unixTerminal, ok := terminal.(pty.UnixPty)
	if !ok {
		t.Fatal("invalid environment: Unix PTY unavailable")
	}
	fd := int(unixTerminal.Slave().Fd())
	before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil || before.Lflag&unix.ECHO == 0 || before.Lflag&unix.ICANON == 0 {
		t.Fatalf("invalid initial PTY state: %v", err)
	}
	one, two, three := [32]byte{71}, [32]byte{72}, [32]byte{73}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	command := terminal.CommandContext(ctx, binary, "create-admission-authority", "-vault-root", filepath.Join(directory, "vault"),
		"-environment-commitment", hex.EncodeToString(one[:]), "-network-commitment", hex.EncodeToString(two[:]),
		"-root-commitment", hex.EncodeToString(three[:]))
	command.Dir = directory
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	joined := make(chan error, 1)
	go func() { joined <- command.Wait() }()
	waited := false
	defer func() {
		if !waited {
			_ = command.Process.Kill()
			<-joined
		}
	}()
	capture := new(interactiveProductCapture)
	readerDone := make(chan struct{})
	go func() { _, _ = io.Copy(capture, terminal); close(readerDone) }()
	if err := waitForInteractivePrompt(ctx, capture, "vault-create password:"); err != nil {
		t.Fatalf("password prompt unavailable: %v", err)
	}
	if err := waitForInteractiveNoEcho(ctx, terminal); err != nil {
		t.Fatalf("password input did not enter raw mode: %v", err)
	}
	during, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil || during.Lflag&(unix.ECHO|unix.ICANON) != 0 {
		t.Fatalf("password terminal is not raw: %v", err)
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	var waitErr error
	select {
	case waitErr = <-joined:
		waited = true
	case <-ctx.Done():
		t.Fatalf("SIGTERM did not join Custody: %v", ctx.Err())
	}
	after, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Errorf("terminal settings not restored after SIGTERM: before=%+v after=%+v err=%v", before, after, err)
	}
	if status, ok := command.ProcessState.Sys().(syscall.WaitStatus); !ok || status.Signaled() || command.ProcessState.ExitCode() != 2 {
		t.Errorf("SIGTERM bypassed command cancellation: state=%v err=%v", command.ProcessState, waitErr)
	}
	_ = unixTerminal.Slave().Close()
	select {
	case <-readerDone:
	case <-ctx.Done():
		t.Fatal("terminal output reader did not join")
	}
}

func interactiveProductLineEnding(bool) string {
	return "\n"
}

func waitForInteractiveNoEcho(ctx context.Context, terminal pty.Pty) error {
	unixTerminal, ok := terminal.(pty.UnixPty)
	if !ok {
		return errors.New("product pseudo-terminal lacks a Unix terminal endpoint")
	}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		state, err := unix.IoctlGetTermios(int(unixTerminal.Slave().Fd()), unix.TCGETS)
		if err != nil {
			return err
		}
		if state.Lflag&unix.ECHO == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func isExpectedInteractiveProductReadError(err error) bool {
	return errors.Is(err, syscall.EIO)
}
