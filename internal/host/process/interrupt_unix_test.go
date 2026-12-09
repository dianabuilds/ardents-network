//go:build linux || darwin

package process

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

func TestInterruptRestoresDefaultBeforeCleanup(t *testing.T) {
	if os.Getenv("ARDENTS_TEST_INTERRUPT_CHILD") == "1" {
		ctx, stop := InterruptContext()
		defer stop()
		operation, stopOperation := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stopOperation()
		fmt.Println("ready")
		<-ctx.Done()
		<-operation.Done()
		fmt.Println(ctx.Err())
		// The parent keeps this pipe open to hold cleanup. EOF permits the
		// ordinary cancellation path to finish with its selected exit code.
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(2)
	}
	for _, second := range []syscall.Signal{0, syscall.SIGINT, syscall.SIGTERM} {
		name := "ordinary"
		if second != 0 {
			name = second.String()
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInterruptRestoresDefaultBeforeCleanup$")
			cmd.Env = append(os.Environ(), "ARDENTS_TEST_INTERRUPT_CHILD=1")
			control, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer control.Close()
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}()
			lines := bufio.NewScanner(output)
			expect := func(line string) {
				t.Helper()
				if !lines.Scan() || lines.Text() != line {
					t.Fatalf("child output %q, want %q (read error %v)", lines.Text(), line, lines.Err())
				}
			}
			expect("ready")
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			expect("context canceled")
			if second == 0 {
				err = control.Close()
			} else {
				err = cmd.Process.Signal(second)
			}
			if err != nil {
				t.Fatal(err)
			}
			var exit *exec.ExitError
			if err := cmd.Wait(); !errors.As(err, &exit) || ctx.Err() != nil {
				t.Fatalf("child exit = %v (context %v)", err, ctx.Err())
			}
			status := exit.Sys().(syscall.WaitStatus)
			if second == 0 {
				if status.ExitStatus() != 2 {
					t.Fatalf("ordinary exit = %v", status)
				}
			} else if !status.Signaled() || status.Signal() != second {
				t.Fatalf("second signal %v, wait status %v", second, status)
			}
		})
	}
}
