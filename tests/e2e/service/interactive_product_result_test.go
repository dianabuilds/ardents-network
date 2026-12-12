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
	wantObservation := fmt.Sprintf("{\"operation\":%q,\"phase\":\"command\",\"outcome\":\"completed\"}", "custody."+arguments[0])
	output, err := runInteractiveProductCommandUntil(t, directory, binary, inputs, wantObservation, arguments...)
	if err != nil {
		t.Fatalf("interactive product command failed: %v\n%s", err, output)
	}
	if !bytes.Contains(output, []byte(wantObservation)) {
		t.Fatalf("terminal observation absent: %q", output)
	}
	return output
}

func interactiveProductJSON(t *testing.T, terminal []byte) []byte {
	t.Helper()
	receipt, err := decodeInteractiveProductJSON(terminal, runtime.GOOS == "windows")
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func decodeInteractiveProductJSON(terminal []byte, conPTY bool) ([]byte, error) {
	start := bytes.IndexByte(terminal, '{')
	if start < 0 {
		return nil, fmt.Errorf("interactive product output lacks one JSON receipt: %q", terminal)
	}
	content := terminal[start:]
	decoder := json.NewDecoder(bytes.NewReader(content))
	var receipt, observation json.RawMessage
	if err := decoder.Decode(&receipt); err != nil {
		return nil, fmt.Errorf("terminal receipt: %w", err)
	}
	content = content[decoder.InputOffset():]
	if conPTY {
		content = skipConPTYReceiptControls(content)
	}
	decoder = json.NewDecoder(bytes.NewReader(content))
	if err := decoder.Decode(&observation); err != nil {
		return nil, fmt.Errorf("terminal observation: %w", err)
	}
	if conPTY && conPTYReceiptSuffix(content[decoder.InputOffset():]) {
		return receipt, nil
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("unexpected terminal suffix: %v", err)
	}
	return receipt, nil
}

// ConPTY can show the cursor and reset input and focus modes as the console
// flushes. Allow exactly those terminal controls between or after the records.
func skipConPTYReceiptControls(content []byte) []byte {
	for {
		content = bytes.TrimLeft(content, " \t\r\n")
		before := len(content)
		for _, control := range []string{"\x1b[?25h", "\x1b[?9001l", "\x1b[?1004l"} {
			if rest, ok := bytes.CutPrefix(content, []byte(control)); ok {
				content = rest
				break
			}
		}
		if len(content) == before {
			return content
		}
	}
}

func conPTYReceiptSuffix(suffix []byte) bool {
	return len(skipConPTYReceiptControls(suffix)) == 0
}

func TestInteractiveProductJSONConPTYRecordBoundary(t *testing.T) {
	const receipt = `{"record_id":"original"}`
	const observation = `{"operation":"custody.create-admission-authority","phase":"command","outcome":"completed"}`
	for _, test := range []struct {
		name, between, after string
		conPTY, valid        bool
	}{
		{"records", "\r\n", "\r\n", false, true},
		{"interleaved ConPTY resets", "\r\n\x1b[?25h\x1b[?1004l", "\x1b[?9001l", true, true},
		{"interrupted control", "\r\n\x1b[?9001", "", true, false},
		{"unknown control", "\x1b]0;unexpected title\x07", "", true, false},
		{"unexpected third record", "\x1b[?25h", "\x1b[?1004l" + receipt, true, false},
		{"controls outside ConPTY", "\x1b[?25h", "", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			terminal := []byte(receipt + test.between + observation + test.after)
			got, err := decodeInteractiveProductJSON(terminal, test.conPTY)
			if test.valid {
				if err != nil || string(got) != receipt {
					t.Fatalf("receipt = %s / %v", got, err)
				}
			} else if err == nil {
				t.Fatal("unexpected terminal stream accepted")
			}
		})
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
