package architecture

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestInstalledFileMeasurementPreparation(t *testing.T) {
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python"
	}
	suite := filepath.Join(repositoryRoot(t), "tests", "qualification", "protected-installation", "test_measure_file.py")
	cmd := exec.CommandContext(t.Context(), python, "-I", "-S", suite)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("offline file measurements: %v\n%s", err, output)
	}
}
