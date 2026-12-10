//go:build linux || windows

package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"testing"
)

func runCommand(t *testing.T, ctx context.Context, root, binary string, arguments ...string) []byte {
	t.Helper()
	command := exec.CommandContext(ctx, binary, arguments...)
	command.Dir = root
	var diagnostic bytes.Buffer
	command.Stderr = &diagnostic
	output, err := command.Output()
	wantDiagnostic := fmt.Sprintf("{\"operation\":%q,\"phase\":\"command\",\"outcome\":\"completed\"}\n", arguments[0]+"."+arguments[1])
	if diagnostic.String() != wantDiagnostic {
		t.Fatalf("command observation: %q", &diagnostic)
	}
	if err != nil {
		t.Fatalf("command failed: %v\n%s", err, output)
	}
	return output
}

func runInteractiveProductCommand(t *testing.T, directory, binary string, inputs []interactiveProductInput, arguments ...string) []byte {
	t.Helper()
	output, err := runInteractiveProductCommandResult(t, directory, binary, inputs, arguments...)
	if err != nil {
		t.Fatalf("interactive product command failed: %v\n%s", err, output)
	}
	wantObservation := fmt.Sprintf("{\"operation\":%q,\"phase\":\"command\",\"outcome\":\"completed\"}", "custody."+arguments[0])
	if !bytes.Contains(output, []byte(wantObservation)) {
		t.Fatalf("terminal observation absent: %q", output)
	}
	return output
}

func interactiveProductJSON(t *testing.T, terminal []byte) []byte {
	t.Helper()
	start := bytes.IndexByte(terminal, '{')
	if start < 0 {
		t.Fatalf("interactive product output lacks one JSON receipt: %q", terminal)
	}
	content := terminal[start:]
	decoder := json.NewDecoder(bytes.NewReader(content))
	var receipt, observation json.RawMessage
	if err := decoder.Decode(&receipt); err != nil {
		t.Fatal("terminal receipt", err)
	}
	if err := decoder.Decode(&observation); err != nil {
		t.Fatal("terminal observation", err)
	}
	if runtime.GOOS == "windows" && conPTYReceiptSuffix(content[decoder.InputOffset():]) {
		return receipt
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		t.Fatalf("unexpected terminal suffix: %v", err)
	}
	return receipt
}

// ConPTY can show the cursor and reset input and focus modes at shutdown.
// Only those terminal controls may follow the two decoded records.
func conPTYReceiptSuffix(suffix []byte) bool {
	for {
		suffix = bytes.TrimLeft(suffix, " \t\r\n")
		if len(suffix) == 0 {
			return true
		}
		before := len(suffix)
		for _, control := range []string{"\x1b[?25h", "\x1b[?9001l", "\x1b[?1004l"} {
			if rest, ok := bytes.CutPrefix(suffix, []byte(control)); ok {
				suffix = rest
				break
			}
		}
		if len(suffix) == before {
			return false
		}
	}
}

func TestConPTYReceiptSuffix(t *testing.T) {
	for _, test := range []struct {
		suffix string
		valid  bool
	}{
		{"\r\n", true},
		{"\r\n\x1b[?25h\x1b[?9001l\x1b[?1004l", true},
		{"\x1b[?25h {\"extra\":true}", false},
		{"\x1b[?9001", false},
		{"\x1b]0;unexpected title\x07", false},
	} {
		if got := conPTYReceiptSuffix([]byte(test.suffix)); got != test.valid {
			t.Errorf("ConPTY receipt suffix %q accepted = %t, want %t", test.suffix, got, test.valid)
		}
	}
}
