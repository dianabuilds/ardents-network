//go:build linux && network_signing_native

package artifacts

import (
	"bytes"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"testing"
)

func TestPlatformRuntimeKeyOwner(t *testing.T) {
	account, err := user.Lookup("nobody")
	if err != nil || os.Geteuid() != 0 {
		t.Fatal("invalid native environment: root and the unprivileged nobody account required", err)
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil || uid == 0 || uid == 555 {
		t.Fatal("invalid unprivileged account ID", account.Uid)
	}
	const base = "/etc/ardents"
	if err := os.Mkdir(base, 0755); err == nil {
		t.Cleanup(func() {
			if err := os.Remove(base); err != nil {
				t.Error(err)
			}
		})
	} else if !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	parent, err := os.MkdirTemp(base, "runtime-key-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(parent); err != nil {
			t.Error(err)
		}
	})
	path := filepath.Join(parent, "key")
	want := []byte("private fixture")
	if err := os.WriteFile(path, want, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		owner   int
		private bool
		admit   bool
	}{
		{"root-owned bootstrap", 0, true, true},
		{"actual service owner", uid, true, true},
		{"foreign system UID", 555, true, false},
		{"public trust requires root", uid, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.Chown(path, tc.owner, 0); err != nil {
				t.Fatal(err)
			}
			var inputs PlatformInputs
			t.Cleanup(func() {
				if err := inputs.Close(); err != nil {
					t.Error(err)
				}
			})
			got, err := inputs.ReadRuntime(path, 128, tc.private, account.Username)
			if tc.admit {
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("role input unavailable: %v", err)
				}
				if err := inputs.Check(t.Context()); err != nil {
					t.Fatal(err)
				}
			} else if err == nil || got != nil {
				t.Fatal("foreign input exposed")
			}
		})
	}
}

func TestNodeKeyOfflineBootstrapDoesNotRequireAccount(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("invalid native environment: root required")
	}
	const base = "/etc/ardents"
	if err := os.Mkdir(base, 0755); err == nil {
		t.Cleanup(func() {
			if err := os.Remove(base); err != nil {
				t.Error(err)
			}
		})
	} else if !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	parent, err := os.MkdirTemp(base, "node-bootstrap-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	path := filepath.Join(parent, "key")
	if err := os.WriteFile(path, []byte("private fixture"), 0400); err != nil {
		t.Fatal(err)
	}
	var inputs PlatformInputs
	t.Cleanup(func() {
		if err := inputs.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := inputs.ReadNodeRuntimeKey(path, 128, "ardents-test-no-such-account", 0, 0, true); err != nil {
		t.Fatalf("offline root-only key required a service account: %v", err)
	}
	if err := inputs.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := inputs.ReadNodeRuntimeKey(path, 128, "ardents-test-no-such-account", 0, 0, false); err == nil {
		t.Fatal("non-root start accepted an unbound root-only key")
	}
}

type failingExecutableClose struct {
	*os.File
	failure error
}

func (f failingExecutableClose) Close() error { return errors.Join(f.File.Close(), f.failure) }

func TestRunningExecutableRequiresOriginalFile(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckRunningExecutable(path, raw); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("close")
	if err := checkExecutableFile(failingExecutableClose{f, failure}, path, raw); !errors.Is(err, failure) {
		t.Fatal("close", err)
	}
	replacement := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(replacement, raw, 0700); err != nil {
		t.Fatal(err)
	}
	if err := CheckRunningExecutable(replacement, raw); !errors.Is(err, ErrInput) {
		t.Fatal("same bytes at another inode", err)
	}
	held, err := os.Open(replacement)
	if err != nil {
		t.Fatal(err)
	}
	next := replacement + ".new"
	if err := os.WriteFile(next, raw, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, replacement); err != nil {
		t.Fatal(err)
	}
	if err := checkExecutableFile(held, replacement, raw); !errors.Is(err, ErrInput) {
		t.Fatal("replaced path", err)
	}
	raw[len(raw)-1] ^= 1
	if err := CheckRunningExecutable(path, raw); !errors.Is(err, ErrInput) {
		t.Fatal("changed bytes", err)
	}
}
