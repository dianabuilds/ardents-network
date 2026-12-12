//go:build linux

package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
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
