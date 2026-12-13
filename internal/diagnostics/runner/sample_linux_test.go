package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestFinalGroupSample(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		snapshots, scans, samples, failures int
	}{
		{"exit before tick", 0, 0, 0, 0},
		{"exit during snapshot", 1, 0, 0, 0},
		{"exit before stat", 1, 1, 0, 0},
		{"exit after stat", 1, 1, 1, 0},
		{"read failure during exit", 1, 1, 0, 1},
		{"live failure then exit", 2, 2, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			observe, stop := context.WithCancel(ctx)
			defer stop()
			// EOF is the only normal way out. No descendant can supply a live stat.
			cmd := exec.Command("sh", "-c", "read line; exit 17")
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = input.Close()
				err := cmd.Wait()
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 17 {
					t.Errorf("command result: %v", err)
				}
			}()
			pid := cmd.Process.Pid
			finish := func() {
				if err := input.Close(); err != nil {
					t.Fatal(err)
				}
				if err := stopGroup(ctx, pid, stop); err != nil {
					t.Fatal(err)
				}
				if observe.Err() != context.Canceled || ctx.Err() != nil {
					t.Fatal("exit did not stop sampling")
				}
			}
			dir := t.TempDir()
			samples, err := openBounded(dir, "samples.ndjson", recordLimit)
			if err != nil {
				t.Fatal(err)
			}
			defer samples.Close()
			// Leave another tick ready at each exit barrier.
			ticks := make(chan time.Time, 3)
			for range cap(ticks) {
				ticks <- time.Now()
			}
			if tc.name == "exit before tick" {
				finish()
			}
			snapshots, scans := 0, 0
			write := func(f *os.File, b []byte) (int, error) {
				snapshots++
				if tc.name == "exit during snapshot" {
					finish()
				}
				return f.Write(b)
			}
			stat := fmt.Sprintf("/proc/%d/stat", pid)
			read := func(path string) ([]byte, error) {
				if path == stat {
					scans++
					if tc.name == "exit before stat" || (tc.name == "live failure then exit" && scans == 2) {
						finish()
					}
					body, err := os.ReadFile(path)
					if tc.name == "exit after stat" {
						finish()
					}
					return body, err
				}
				if path == "/proc/net/snmp" && (tc.name == "read failure during exit" || tc.name == "live failure then exit") {
					// A real EISDIR, after observing the live leader.
					body, err := os.ReadFile(dir)
					if tc.name == "read failure during exit" {
						finish()
					}
					return body, err
				}
				return os.ReadFile(path)
			}
			var p projection
			err = p.collectSamples(observe, dir, pid, samples, write, ticks, read)
			if (tc.failures == 0 && err != nil) || (tc.failures != 0 && !errors.Is(err, syscall.EISDIR)) {
				t.Errorf("collection error: %v", err)
			}
			if snapshots != tc.snapshots || scans != tc.scans || int(p.summary.Samples) != tc.samples || int(p.summary.SampleFailures) != tc.failures || ctx.Err() != nil {
				t.Errorf("snapshots=%d scans=%d samples=%d failures=%d context=%v", snapshots, scans, p.summary.Samples, p.summary.SampleFailures, ctx.Err())
			}
			body, err := os.ReadFile(filepath.Join(dir, "samples.ndjson"))
			var sample processSample
			if err != nil || (tc.samples == 0 && len(body) != 0) || (tc.samples == 1 && (json.Unmarshal(body, &sample) != nil || sample.Processes != 1)) {
				t.Errorf("sample evidence: %d bytes, %v", len(body), err)
			}
		})
	}
}
