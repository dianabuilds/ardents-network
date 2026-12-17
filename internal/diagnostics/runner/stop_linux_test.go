package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCaptureBlockedWrite(t *testing.T) {
	for _, sink := range []string{"events.ndjson", ".live-", "samples.ndjson"} {
		for _, mode := range []string{"cancel", "deadline", "natural"} {
			t.Run(sink+"/"+mode, func(t *testing.T) {
				t.Parallel()
				checkBlockedWrite(t, sink, mode)
			})
		}
	}
}

func checkBlockedWrite(t *testing.T, sink, mode string) {
	root := t.TempDir()
	dir := filepath.Join(root, "run")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	timeout := 20 * time.Second
	if mode == "deadline" {
		timeout = 3 * time.Second
	}
	blocked, release := make(chan struct{}), make(chan struct{})
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	var lost int
	write := func(f *os.File, b []byte) (int, error) {
		if !strings.HasPrefix(filepath.Base(f.Name()), sink) {
			return f.Write(b)
		}
		if lost == 0 {
			lost = len(b)
			close(blocked)
			<-release
		}
		return full.Write(b)
	}
	// The shell owns a second process which inherits both pipes and ignores TERM.
	script := `
trap 'echo term >> "$1/term"; if [ "$2" = cancel ]; then exit 23; fi' TERM
sh -c 'trap "" TERM; echo $$ > "$1/child"; exec sleep 60' sh "$1" &
while [ ! -s "$1/child" ]; do sleep .02; done
echo diagnostic >&2
echo '{"schema":"ardents-node-event-v1","kind":"lifecycle","state":"READY"}'
while [ ! -f "$1/finish" ]; do sleep .02; done
exit 17`
	done := make(chan error, 1)
	source := t.TempDir()
	start := time.Now()
	go func() {
		done <- capture(ctx, dir, source, []string{"sh", "-c", script, "sh", root, mode}, timeout, true, reportConditions{}, write)
	}()
	defer func() {
		if t.Failed() {
			cancel()
		}
		close(release)
		err := <-done
		if !errors.Is(err, syscall.ENOSPC) {
			t.Errorf("lost sink error: %v", err)
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) || (mode == "deadline" && exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL) {
			t.Errorf("command result: %v", err)
		}
		marker, _ := os.ReadFile(filepath.Join(root, "term"))
		if (mode == "natural" && len(marker) != 0) || (mode != "natural" && string(marker) != "term\n") {
			t.Errorf("unexpected TERM receipt %q", marker)
		}
		var s summary
		body, err := os.ReadFile(filepath.Join(dir, "summary.json"))
		if err != nil || json.Unmarshal(body, &s) != nil {
			t.Errorf("summary: %v", err)
			return
		}
		wantExit := map[string]int{"cancel": 23, "deadline": -1, "natural": 17}[mode]
		if !s.CaptureIncomplete || s.TimedOut != (mode == "deadline") || s.Interrupted != (mode == "cancel") ||
			s.ExitCode != wantExit || s.StdoutBytes == 0 || s.StderrBytes == 0 || s.Counts["lifecycle"] != 1 || s.RawDroppedBytes != 0 {
			t.Errorf("terminal outcome: %+v", s)
		}
		if (sink == "events.ndjson" && s.EventDroppedBytes != int64(lost)) || (sink == "samples.ndjson" && s.SampleDroppedBytes != int64(lost)) {
			t.Errorf("lost %d, events %d samples %d", lost, s.EventDroppedBytes, s.SampleDroppedBytes)
		}
	}()
	select {
	case <-blocked:
	case <-time.After(6 * time.Second):
		t.Fatal("write not reached")
	}
	stop := time.Now()
	switch mode {
	case "cancel":
		cancel()
	case "deadline":
		stop = start.Add(timeout)
	case "natural":
		if err := os.WriteFile(filepath.Join(root, "finish"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if mode != "natural" {
		waitForStop(t, stop.Add(time.Second), "TERM while write blocked", func() bool { _, err := os.Stat(filepath.Join(root, "term")); return err == nil })
		t.Logf("TERM after %v", time.Since(stop))
	}
	child, err := os.ReadFile(filepath.Join(root, "child"))
	if err != nil {
		t.Fatal(err)
	}
	waitForStop(t, stop.Add(5*time.Second), "descendant exit while write blocked", func() bool {
		b, err := os.ReadFile("/proc/" + strings.TrimSpace(string(child)) + "/stat")
		return os.IsNotExist(err) || strings.Contains(string(b), ") Z ")
	})
	t.Logf("descendant stopped after %v", time.Since(stop))
	if mode == "deadline" && time.Since(stop) < 3*time.Second {
		t.Error("shortened grace")
	}
	if len(done) != 0 {
		t.Error("returned before write joined")
	}
}

func waitForStop(t *testing.T, deadline time.Time, what string, ready func() bool) {
	t.Helper()
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
