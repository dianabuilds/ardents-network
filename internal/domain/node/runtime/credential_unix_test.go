//go:build linux || darwin

package runtime

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestNodeCredentialReaderEnforcesExactSize(t *testing.T) {
	for _, private := range []bool{false, true} {
		name := "certificate"
		if private {
			name = "key"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			atLimit := bytes.Repeat([]byte("x"), 8<<10)
			if err := os.WriteFile(path, atLimit, 0600); err != nil {
				t.Fatal(err)
			}
			raw, err := readCredentialFile(path, private)
			if err != nil || !bytes.Equal(raw, atLimit) {
				t.Fatalf("exact limit: size=%d err=%v", len(raw), err)
			}
			if err := os.WriteFile(path, append(atLimit, 'x'), 0600); err != nil {
				t.Fatal(err)
			}
			if raw, err := readCredentialFile(path, private); err == nil {
				t.Fatalf("oversized %s accepted: %d bytes", name, len(raw))
			}
		})
	}
}

// Detached native metadata tests only the finite file-access grammar. It is
// never passed to the real reader or used as account, Startup or Node authority.
type credentialMetadata struct {
	mode   os.FileMode
	native syscall.Stat_t
}

func (m credentialMetadata) Name() string       { return "key" }
func (m credentialMetadata) Size() int64        { return 1 }
func (m credentialMetadata) Mode() os.FileMode  { return m.mode }
func (m credentialMetadata) ModTime() time.Time { return time.Unix(1, 0) }
func (m credentialMetadata) IsDir() bool        { return m.mode.IsDir() }
func (m credentialMetadata) Sys() any           { return &m.native }

func TestProtectedNodeCredentialAccessRequiresExactRootGroupFile(t *testing.T) {
	good := credentialMetadata{mode: 0640, native: syscall.Stat_t{Uid: 0, Gid: 988, Nlink: 1}}
	if !protectedCredentialAccess(good, 987, 988) || !protectedCredentialAccess(good, 988, 988) {
		t.Fatal("exact root-controlled system-group layout refused")
	}
	for _, ids := range [][2]uint32{{0, 988}, {99, 99}, {1000, 1000}, {988, 989}, {989, 989}} {
		if protectedCredentialAccess(good, ids[0], ids[1]) {
			t.Fatal("foreign principal admitted root-controlled key", ids)
		}
	}
	for _, mode := range []os.FileMode{0600, 0644, 0660, 0440, 0640 | os.ModeSymlink, 0640 | os.ModeDir, 0640 | os.ModeSetuid, 0640 | os.ModeSetgid} {
		other := good
		other.mode = mode
		if protectedCredentialAccess(other, 988, 988) {
			t.Fatal("foreign root key access accepted", mode)
		}
	}
	for _, mutate := range []func(*syscall.Stat_t){func(s *syscall.Stat_t) { s.Uid = 988 }, func(s *syscall.Stat_t) { s.Gid = 989 }, func(s *syscall.Stat_t) { s.Nlink = 2 }} {
		other := good
		mutate(&other.native)
		if protectedCredentialAccess(other, 988, 988) {
			t.Fatal("foreign owner/group/hardlink accepted")
		}
	}
}
