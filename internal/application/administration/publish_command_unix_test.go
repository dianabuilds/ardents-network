//go:build linux || darwin

package administration_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishReportsUsageInputAndAdministrationSeparately(t *testing.T) {
	binary := buildArdentsNext(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "missing.sock")
	input := filepath.Join(root, "document")
	if err := os.WriteFile(input, []byte("private contents"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name, outcome, message string
		arguments              []string
		code                   int
	}{
		{"missing argument", "usage-or-output-failure", "", []string{"publish", socket}, 2},
		{"missing file", "failed", "publication requires an accessible, unchanged regular file", []string{"publish", socket, filepath.Join(root, "missing")}, 1},
		{"missing socket", "failed", "could not connect to Endpoint Administration", []string{"publish", socket, input}, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := exec.CommandContext(t.Context(), binary, test.arguments...)
			var stdout, stderr bytes.Buffer
			command.Stdout, command.Stderr = &stdout, &stderr
			var exit *exec.ExitError
			if err := command.Run(); !errors.As(err, &exit) || exit.ExitCode() != test.code || stdout.Len() != 0 {
				t.Fatalf("publish returned %v, output %q", err, stdout.String())
			}
			want := `{"operation":"application.publish","phase":"command","outcome":"` + test.outcome + `"}` + "\n"
			if !strings.HasSuffix(stderr.String(), want) || strings.Contains(stderr.String(), root) || strings.Contains(stderr.String(), "private contents") {
				t.Fatalf("invalid or revealing diagnostic %q", stderr.String())
			}
			if test.message != "" && !strings.HasPrefix(stderr.String(), test.message+"\n") {
				t.Fatalf("wrong publication failure %q", stderr.String())
			}
		})
	}
}
