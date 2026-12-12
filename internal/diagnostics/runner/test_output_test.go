//go:build linux

package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const sourceFailure = `{"schema":"ardents-source-event-v1","kind":"source-failed","reason":"cleanup"}`

func testOutput(pkg, test, output string) string {
	b, _ := json.Marshal(map[string]string{"Package": pkg, "Test": test, "Action": "output", "Output": output})
	return string(b) + "\n"
}

func collectLines(t *testing.T, body string) summary {
	t.Helper()
	p := newProjection(t)
	if err := drain(strings.NewReader(body), nil, p, true); err != nil {
		t.Fatal(err)
	}
	s := p.summary
	if s.StdoutBytes != int64(len(body)) {
		t.Fatal("incorrect wire byte count")
	}
	s.StdoutBytes = 0
	for i := range s.LastEvents {
		s.LastEvents[i].ObservedAt = time.Time{}
	}
	raw, err := os.ReadFile(p.events.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	safe, err := json.Marshal(s)
	if err != nil || bytes.Contains(raw, []byte("PRIVATE")) || bytes.Contains(safe, []byte("PRIVATE")) || bytes.Count(raw, []byte("\n")) != len(s.LastEvents) {
		t.Fatal("unexpected saved projection")
	}
	return s
}

func TestGoTestJSONLines(t *testing.T) {
	var input strings.Builder
	for _, n := range []int{1023, 1024, 1025, 2050} {
		line := strings.TrimSuffix(sourceFailure, "}") + strings.Repeat(" ", n-len(sourceFailure)-1) + "}\n"
		input.WriteString(line)
	}
	// Put a multi-byte rune across the converter's usual split point.
	prefix := strings.TrimSuffix(sourceFailure, "}") + `,"PRIVATE":"`
	input.WriteString(prefix + strings.Repeat("x", 1023-len(prefix)) + "界  PRIVATE\"}\n")
	file := filepath.Join(t.TempDir(), "output_test.go")
	code := fmt.Sprintf("package sample\nimport (\"testing\"; \"fmt\")\nfunc TestPRIVATE(t *testing.T){fmt.Print(%q)}\n", input.String())
	if err := os.WriteFile(file, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", file)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test: %v: %s", err, raw)
	}
	var joined, wrapped, whole strings.Builder
	var sizes []int
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		var w struct{ Action, Test, Output string }
		if err := json.Unmarshal(line, &w); err != nil {
			t.Fatal(err)
		}
		if w.Action != "output" || w.Test != "TestPRIVATE" || strings.HasPrefix(w.Output, "=== RUN") || strings.HasPrefix(w.Output, "--- PASS") {
			continue
		}
		sizes = append(sizes, len(w.Output))
		joined.WriteString(w.Output)
		wrapped.Write(line)
		wrapped.WriteByte('\n')
	}
	for line := range strings.SplitAfterSeq(input.String(), "\n") {
		if line != "" {
			whole.WriteString(testOutput("pkg", "TestPRIVATE", line))
		}
	}
	if joined.String() != input.String() || len(sizes) <= 5 {
		t.Fatalf("expected fragmented test output, got %v", sizes)
	}
	want := collectLines(t, input.String())
	if want.Counts["source-failed"] != 5 || want.CaptureIncomplete {
		t.Fatalf("invalid fixture: %+v", want)
	}
	for name, body := range map[string]string{"whole": whole.String(), "go test": wrapped.String()} {
		if got := collectLines(t, body); !reflect.DeepEqual(got, want) {
			t.Errorf("%s chunks %v: %+v, want %+v", name, sizes, got, want)
		}
	}
}

func TestSeparateOutputSources(t *testing.T) {
	a := func(s string) string { return testOutput("a", "one", s) }
	b := func(s string) string { return testOutput("b", "one", s) }
	c := func(s string) string { return testOutput("a", "two", s) }
	journal, _ := json.Marshal(map[string]string{"MESSAGE": sourceFailure})
	cmd := `{"operation":"source.serve","phase":"joined","outcome":"failed"}`
	body := a(sourceFailure[:12]) + b(string(journal[:10])) + c(cmd[:8]) + b(string(journal[10:])+"\n") + c(cmd[8:]+"\n") + a(sourceFailure[12:]+"\n")
	want := collectLines(t, string(journal)+"\n"+cmd+"\n"+sourceFailure+"\n")
	if got := collectLines(t, body); !reflect.DeepEqual(got, want) || got.Counts["source.serve"] != 1 || got.Counts["source-failed"] != 2 {
		t.Fatalf("interleaved output: %+v", got)
	}
	// Trimming the middle fragment would invent a known category.
	got := collectLines(t, a(`{"schema":"ardents-source-event-v1","kind":"source-`)+a(" ")+a("failed\",\"reason\":\"cleanup\"}\n")+a("plain")+a(" text\n"))
	if got.UnrecognizedLines != 2 || got.CaptureIncomplete || len(got.Counts) != 0 {
		t.Fatalf("changed output: %+v", got)
	}
}

func TestOutputLossAndRecovery(t *testing.T) {
	wrap := func(s string) string { return testOutput("p", "t", s) }
	valid := wrap(sourceFailure + "\n")
	exact := wrap(strings.Repeat(" ", lineLimit/2)) + wrap(strings.Repeat(" ", lineLimit/2-len(sourceFailure)-1)) + valid
	if got := collectLines(t, exact); got.Counts["source-failed"] != 1 || got.CaptureIncomplete {
		t.Fatalf("exact limit: %+v", got)
	}
	for _, tc := range []struct {
		name, body         string
		oversized, invalid uint64
	}{
		{"physical", strings.Repeat(" ", lineLimit) + "\n" + valid, 1, 0},
		{"logical", wrap(" ") + exact + valid, 1, 0},
		{"discard tail", wrap(strings.Repeat("x", 9000)) + wrap(strings.Repeat("y", 9000)) + valid + valid, 1, 0},
		{"broken wrapper", wrap("{") + "{bad\n" + valid, 0, 2},
		{"broken", wrap("{") + wrap("oops}\n") + valid, 0, 1},
		{"EOF", valid + wrap("{"), 0, 1},
		{"terminal", wrap("{") + `{"Action":"pass","Package":"p","Test":"t"}` + "\n" + valid, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := collectLines(t, tc.body)
			if !got.CaptureIncomplete || got.InvalidLines != tc.invalid || got.OversizedLines != tc.oversized || got.Counts["source-failed"] != 1 {
				t.Fatalf("loss: %+v", got)
			}
		})
	}
}

func TestPendingOutputCapacity(t *testing.T) {
	p := newProjection(t)
	lines := make(testLines)
	for i := range pendingOutputLimit + 1 {
		lines.accept(p, []byte(testOutput("p", fmt.Sprint(i), "{")))
	}
	if len(lines) != pendingOutputLimit || !p.summary.CaptureIncomplete || p.summary.OversizedLines != 1 {
		t.Fatalf("saturation: %d %+v", len(lines), p.summary)
	}
	for i := range pendingOutputLimit {
		lines.accept(p, []byte(testOutput("p", fmt.Sprint(i), sourceFailure[1:]+"\n")))
	}
	lines.accept(p, []byte(testOutput("p", "new", sourceFailure+"\n")))
	if len(lines) != 0 || p.summary.Counts["source-failed"] != pendingOutputLimit+1 || !p.summary.CaptureIncomplete {
		t.Fatalf("recovery: %+v", p.summary)
	}
}

func TestPendingOutputPipeInterruption(t *testing.T) {
	p := newProjection(t)
	prefix := testOutput("p", "t", sourceFailure[:15])
	tail := testOutput("p", "t", sourceFailure[15:]+"\n")
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	done := make(chan error, 1)
	go func() { done <- drain(r, nil, p, true) }()
	if _, err := io.WriteString(w, prefix); err != nil {
		t.Fatal(err)
	}
	// A second write waits for drain to process the prefix.
	if _, err := io.WriteString(w, "\n"); err != nil {
		t.Fatal(err)
	}
	if err := drain(strings.NewReader(tail), nil, p, false); err != nil {
		t.Fatal(err)
	}
	w.CloseWithError(io.ErrUnexpectedEOF)
	if err := <-done; err != io.ErrUnexpectedEOF {
		t.Fatalf("interruption: %v", err)
	}
	s := p.summary
	if s.StdoutBytes != int64(len(prefix)+1) || s.StderrBytes != int64(len(tail)) || s.InvalidLines != 1 || s.UnrecognizedLines != 1 || !s.CaptureIncomplete || len(s.Counts) != 0 {
		t.Fatalf("mixed pipes or lost interruption: %+v", s)
	}
}
