//go:build linux && packagee2e

package endpoint_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func verifyUbuntuDebPublicationBoundary(t *testing.T) {
	t.Helper()
	realDPKGDeb, err := exec.LookPath("dpkg-deb")
	if err != nil {
		t.Fatal("installed Endpoint package process profile requires dpkg-deb")
	}
	fixtureRoot := t.TempDir()
	program := filepath.Join(fixtureRoot, "ardents")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	staticRoot := filepath.Join(fixtureRoot, "static")
	if err := os.Mkdir(staticRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"RELEASE", "SHA256SUMS"} {
		if err := os.WriteFile(filepath.Join(staticRoot, name), []byte(name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("rejects dangling output symlink", func(t *testing.T) {
		parent := t.TempDir()
		output := filepath.Join(parent, "ardents.deb")
		target := filepath.Join(parent, "missing-target")
		if err := os.Symlink(target, output); err != nil {
			t.Fatal(err)
		}
		result, runErr := runUbuntuPackageBuilder(t, program, staticRoot, output, nil)
		if runErr == nil || !bytes.Contains(result, []byte("refusing to overwrite package output")) {
			t.Fatalf("dangling output symlink build = %v, %q", runErr, result)
		}
		if info, err := os.Lstat(output); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("dangling output changed: %v, %v", info, err)
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatalf("dangling target created: %v", err)
		}
	})

	t.Run("preserves existing output", func(t *testing.T) {
		output := filepath.Join(t.TempDir(), "ardents.deb")
		if err := os.WriteFile(output, []byte("existing\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		result, runErr := runUbuntuPackageBuilder(t, program, staticRoot, output, nil)
		if runErr == nil || !bytes.Contains(result, []byte("refusing to overwrite package output")) {
			t.Fatalf("existing output build = %v, %q", runErr, result)
		}
		if contents, err := os.ReadFile(output); err != nil || string(contents) != "existing\n" {
			t.Fatalf("existing output = %q, %v", contents, err)
		}
	})

	t.Run("preserves output created during build", func(t *testing.T) {
		parent := t.TempDir()
		output := filepath.Join(parent, "ardents.deb")
		fakeBin := t.TempDir()
		writePackageDPKGDebWrapper(t, fakeBin, `printf 'raced\n' > "$ARDENTS_PACKAGE_OUTPUT"
exec "$ARDENTS_REAL_DPKG_DEB" "$@"`)
		extra := map[string]string{
			"ARDENTS_REAL_DPKG_DEB": realDPKGDeb,
			"PATH":                  fakeBin + string(os.PathListSeparator) + os.Getenv("PATH"),
		}
		result, runErr := runUbuntuPackageBuilder(t, program, staticRoot, output, extra)
		if runErr == nil || !bytes.Contains(result, []byte("package output appeared during publication")) {
			t.Fatalf("raced output build = %v, %q", runErr, result)
		}
		if contents, err := os.ReadFile(output); err != nil || string(contents) != "raced\n" {
			t.Fatalf("raced output = %q, %v", contents, err)
		}
	})

	t.Run("rejects replaced parent", func(t *testing.T) {
		root := t.TempDir()
		parent := filepath.Join(root, "output")
		retained := filepath.Join(root, "retained")
		if err := os.Mkdir(parent, 0o700); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(parent, "ardents.deb")
		fakeBin := t.TempDir()
		writePackageDPKGDebWrapper(t, fakeBin, `mv "$ARDENTS_PACKAGE_OUTPUT_PARENT" "$ARDENTS_PACKAGE_RETAINED_PARENT"
mkdir -m 700 "$ARDENTS_PACKAGE_OUTPUT_PARENT"
exec "$ARDENTS_REAL_DPKG_DEB" "$@"`)
		extra := map[string]string{
			"ARDENTS_PACKAGE_OUTPUT_PARENT":   parent,
			"ARDENTS_PACKAGE_RETAINED_PARENT": retained,
			"ARDENTS_REAL_DPKG_DEB":           realDPKGDeb,
			"PATH":                            fakeBin + string(os.PathListSeparator) + os.Getenv("PATH"),
		}
		result, runErr := runUbuntuPackageBuilder(t, program, staticRoot, output, extra)
		if runErr == nil || !bytes.Contains(result, []byte("package output parent changed during build")) {
			t.Fatalf("replaced parent build = %v, %q", runErr, result)
		}
		for _, path := range []string{output, filepath.Join(retained, filepath.Base(output))} {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("replaced parent received package %s: %v", path, err)
			}
		}
	})

	t.Run("rejects shared writable parent", func(t *testing.T) {
		parent := t.TempDir()
		if err := os.Chmod(parent, 0o770); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(parent, "ardents.deb")
		result, runErr := runUbuntuPackageBuilder(t, program, staticRoot, output, nil)
		if runErr == nil || !bytes.Contains(result, []byte("package output parent must not be group or other writable")) {
			t.Fatalf("shared writable parent build = %v, %q", runErr, result)
		}
		if _, err := os.Lstat(output); !os.IsNotExist(err) {
			t.Fatalf("shared writable parent received package: %v", err)
		}
	})
}

func runUbuntuPackageBuilder(t *testing.T, program, staticRoot, output string, extra map[string]string) ([]byte, error) {
	t.Helper()
	values := map[string]string{
		"ARDENTS_PACKAGE_VERSION":     "0.0.0~publication1",
		"ARDENTS_PACKAGE_PROGRAM":     program,
		"ARDENTS_PACKAGE_STATIC_ROOT": staticRoot,
		"ARDENTS_PACKAGE_OUTPUT":      output,
	}
	for name, value := range extra {
		values[name] = value
	}
	environment := make([]string, 0, len(os.Environ())+len(values))
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if _, replaced := values[name]; !replaced {
			environment = append(environment, entry)
		}
	}
	for name, value := range values {
		environment = append(environment, name+"="+value)
	}
	command := exec.Command("sh", packageBuilder(t))
	command.Env = environment
	return command.CombinedOutput()
}

func writePackageDPKGDebWrapper(t *testing.T, directory, body string) {
	t.Helper()
	wrapper := []byte("#!/bin/sh\nset -eu\n" + body + "\n")
	if err := os.WriteFile(filepath.Join(directory, "dpkg-deb"), wrapper, 0o700); err != nil {
		t.Fatal(err)
	}
}
