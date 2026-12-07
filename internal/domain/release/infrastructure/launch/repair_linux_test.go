package launch

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRepairReportsOriginalOperation(t *testing.T) {
	for _, test := range []struct {
		role      string
		operation string
	}{
		{"forwarding", "node.forwarding"},
		{"join", "node.join"},
		{"descriptor", "node.descriptor"},
		{"introduction", "node.introduction"},
		{"source", "source.serve"},
	} {
		t.Run(test.role, func(t *testing.T) {
			missing := filepath.Join(t.TempDir(), "private-plan")
			var stdout, diagnostic bytes.Buffer
			code := RunRepair(t.Context(), test.role, []string{missing}, &stdout, &diagnostic)
			checkRepairFailure(t, code, &stdout, &diagnostic, test.operation)
			if strings.Contains(diagnostic.String(), "private-plan") {
				t.Fatal("diagnostic exposed the declaration path")
			}

			code = RunRepair(t.Context(), test.role, []string{missing}, &stdout, failedRepairWriter{})
			if code != 2 || stdout.Len() != 0 {
				t.Fatalf("diagnostic writer failure returned exit %d and stdout %q", code, stdout.Bytes())
			}
		})
	}
}

func checkRepairFailure(t *testing.T, code int, stdout, diagnostic *bytes.Buffer, operation string) {
	t.Helper()
	var report map[string]string
	if err := json.Unmarshal(diagnostic.Bytes(), &report); err != nil {
		t.Fatal("invalid repair diagnostic", err)
	}
	if code != 1 || stdout.Len() != 0 || len(report) != 4 || report["operation"] != operation ||
		report["phase"] != "repair" || report["outcome"] != "failed" || report["first_owner"] != "state" {
		t.Fatalf("repair exit %d, stdout %q, diagnostic %s, want %s/repair/failed with first_owner=state",
			code, stdout.Bytes(), diagnostic.Bytes(), operation)
	}
}

type failedRepairWriter struct{}

func (failedRepairWriter) Write([]byte) (int, error) {
	return 0, errors.New("repair writer unavailable")
}
