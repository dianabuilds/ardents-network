//go:build linux || darwin

package command

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestAuthorityRequestKeepsInspectionFailureDistinctFromInvalidInput(t *testing.T) {
	root := t.TempDir()
	const request = "service Instance request"
	const limit = 3
	longPath := filepath.Join(root, strings.Repeat("x", 1024))
	if raw, err := readAuthorityRequest(longPath, limit, request); raw != nil || !errors.Is(err, syscall.ENAMETOOLONG) || strings.Contains(err.Error(), root) {
		t.Fatalf("inspection returned %q, %v; want filesystem cause without path", raw, err)
	}

	file := filepath.Join(root, "request")
	if err := os.WriteFile(file, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(root, "missing"), root, file} {
		if raw, err := readAuthorityRequest(path, limit, request); raw != nil || err == nil || err.Error() != request+" file is invalid" {
			t.Fatalf("invalid input returned %q, %v", raw, err)
		}
	}
}
