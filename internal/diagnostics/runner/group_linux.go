package runner

import (
	"context"
	"errors"
	"syscall"
	"time"
)

// Observe exit without reaping. Linux accepts a null siginfo pointer for
// waitid. WNOWAIT keeps the leader PID (and thus the group ID) reserved
// until the sole cmd.Wait in capture, even if every descendant has exited.
func observeExit(pid int) error {
	const pPID = 1
	for {
		_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, pPID, uintptr(pid), 0, syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		switch errno {
		case syscall.EINTR:
			continue
		case 0:
			return nil
		default:
			return errno
		}
	}
}

func stopGroup(ctx context.Context, pid int) error {
	exited := make(chan error, 1)
	go func() { exited <- observeExit(pid) }()
	var termErr, exitErr error
	select {
	case exitErr = <-exited:
	case <-ctx.Done():
		termErr = signalGroup(pid, syscall.SIGTERM)
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		select {
		case exitErr = <-exited:
		case <-timer.C:
			killErr := signalGroup(pid, syscall.SIGKILL)
			return errors.Join(termErr, killErr, <-exited)
		}
	}
	// With no waitable child the number is no longer ours. Otherwise remove
	// any descendants still holding output pipes, including on normal exit.
	if errors.Is(exitErr, syscall.ECHILD) {
		return errors.Join(termErr, exitErr)
	}
	return errors.Join(termErr, exitErr, signalGroup(pid, syscall.SIGKILL))
}

func signalGroup(pid int, sig syscall.Signal) error {
	err := syscall.Kill(-pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
