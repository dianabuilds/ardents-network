//go:build linux

package runner

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiagnosticExecutableReportsUnknownOperation(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "ardents-diagnostics")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "../../../cmd/ardents-diagnostics")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build diagnostic executable: %v\n%s", err, output)
	}
	cmd := exec.CommandContext(t.Context(), binary, "unsupported-operation")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || len(stdout) != 0 || stderr.String() != "unknown diagnostic operation\n" {
		t.Fatalf("unknown operation: stdout=%q stderr=%q exit=%v", stdout, stderr.String(), err)
	}
}
