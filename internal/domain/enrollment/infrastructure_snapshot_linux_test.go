//go:build linux

package enrollment

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/dianabuilds/ardents-network/internal/domain/enrollment/infrastructureinventory"
)

func forwardingCandidateFiles() map[string][]byte {
	files := make(map[string][]byte)
	for _, name := range []string{"ardents-node-linux-amd64", "ardents-forwarding.service", "infrastructure-forwarding.json", "root.json", "snapshot.json", "targets.json", "timestamp.json"} {
		files[name] = []byte("opaque public candidate input: " + name)
	}
	return files
}

func writeForwardingInventory(t *testing.T, root string, files map[string][]byte, programMode os.FileMode) {
	t.Helper()
	inventory, err := infrastructureinventory.Prepare(infrastructureinventory.Facts{
		Platform: "linux-amd64", ReleaseIdentity: "candidate-access",
		ReleaseVersion: 2, Invocation: "forwarding",
	}, files)
	if err != nil {
		t.Fatal(err)
	}
	files[infrastructureinventory.Name] = inventory
	for name, raw := range files {
		mode := os.FileMode(0600)
		if name == infrastructureinventory.ProgramName {
			mode = programMode
		}
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatal("invalid environment: actual native access control differs", err)
		}
	}
}

// Inventory hashes alone do not admit a delivery with public native access.
// This reader control creates no Release proof or executable Node authority.
func TestForwardingCandidateRequiresPrivateExecutableDelivery(t *testing.T) {
	for _, scenario := range []struct {
		name string
		mode os.FileMode
		want error
	}{{"private executable", 0700, nil}, {"public executable", 0755, ErrInventory}} {
		t.Run(scenario.name, func(t *testing.T) {
			root := t.TempDir()
			files := forwardingCandidateFiles()
			writeForwardingInventory(t, root, files, scenario.mode)
			candidate, err := ReadInfrastructureCandidate(t.Context(), root)
			if !errors.Is(err, scenario.want) {
				t.Fatal("candidate access admission differs", err, scenario.want)
			}
			facts, accepted := candidate.Facts()
			if scenario.want != nil {
				_, exposed := candidate.File("ardents-node-linux-amd64")
				if accepted || exposed {
					t.Fatal("refused public delivery exposed a candidate")
				}
				return
			}
			if !accepted || facts.Invocation != "forwarding" || candidate.Check() != nil {
				t.Fatal("private executable delivery lacks a complete retained candidate")
			}
			for name, want := range files {
				got, found := candidate.File(name)
				if !found || !bytes.Equal(got, want) {
					t.Fatal("private candidate lost an original file", name)
				}
			}
		})
	}
}

func TestInfrastructurePinPrecedesInventoryParsing(t *testing.T) {
	root := t.TempDir()
	raw := []byte("malformed inventory\n")
	if err := os.WriteFile(filepath.Join(root, infrastructureinventory.Name), raw, 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	for _, scenario := range []struct {
		name string
		pin  string
		want error
	}{
		{"wrong pin", strings.Repeat("0", 64), ErrPin},
		{"exact pin", hex.EncodeToString(digest[:]), ErrInventory},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			bundle, err := VerifyInfrastructure(t.Context(), root, scenario.pin)
			_, facts := bundle.Facts()
			_, file := bundle.File(infrastructureinventory.Name)
			if !errors.Is(err, scenario.want) || facts || file || bundle.Check() == nil {
				t.Fatalf("refusal returned facts=%t file=%t error=%v, want %v", facts, file, err, scenario.want)
			}
		})
	}
}

func TestInfrastructureProgramReadsThroughEOF(t *testing.T) {
	raw := bytes.Repeat([]byte("abc"), 22000)
	failure := errors.New("terminal read")
	for _, tt := range []struct {
		name  string
		input io.Reader
		match bool
		err   error
	}{
		{"fragmented", iotest.HalfReader(bytes.NewReader(raw)), true, nil},
		{"final data with EOF", iotest.DataErrReader(bytes.NewReader(raw)), true, nil},
		{"short", bytes.NewReader(raw[:len(raw)-1]), false, nil},
		{"extra", io.MultiReader(bytes.NewReader(raw), strings.NewReader("x")), false, nil},
		{"terminal error", iotest.DataErrReader(io.MultiReader(bytes.NewReader(raw), iotest.ErrReader(failure))), false, failure},
		{"error after mismatch", io.MultiReader(strings.NewReader("x"), iotest.ErrReader(failure)), false, failure},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := matchesInfrastructureProgram(tt.input, raw)
			if got != tt.match || !errors.Is(err, tt.err) {
				t.Fatalf("match %t, error %v", got, err)
			}
		})
	}
}

type failingProcessClose struct {
	*os.File
	failure error
}

func (f failingProcessClose) Close() error { return errors.Join(f.File.Close(), f.failure) }

func TestInfrastructureRunningProgram(t *testing.T) {
	raw, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyInfrastructureProcess(t.Context(), info, raw); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "copy")
	if err := os.WriteFile(path, raw, 0700); err != nil {
		t.Fatal(err)
	}
	copyInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyInfrastructureProcess(t.Context(), copyInfo, raw); !errors.Is(err, ErrBinding) {
		t.Fatal("copy", err)
	}
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	failure := errors.New("close")
	raw[len(raw)-1] ^= 1
	err = checkInfrastructureProcess(ctx, failingProcessClose{f, failure}, info, raw)
	if !errors.Is(err, ErrBinding) || !errors.Is(err, context.Canceled) || !errors.Is(err, failure) {
		t.Fatal("lost refusal", err)
	}
}

// Run the test binary from a private inventory so both process checks see
// the enrolled inode. Only the disposable child replaces its executable.
func TestInfrastructureMappedProgramReplacement(t *testing.T) {
	if pin := os.Getenv("ARDENTS_TEST_MAPPED_PROGRAM_PIN"); pin != "" {
		path, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Dir(path)
		bundle, err := VerifyInfrastructure(t.Context(), root, pin)
		if err != nil || bundle.Check() != nil {
			t.Fatal("original program", err)
		}
		raw, ok := bundle.File(infrastructureinventory.ProgramName)
		if !ok {
			t.Fatal("missing enrolled program")
		}
		if err := os.WriteFile(path+".new", raw, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyInfrastructure(t.Context(), root, pin); !errors.Is(err, ErrBinding) {
			t.Fatal("same bytes at replaced path", err)
		}
		return
	}
	root := t.TempDir()
	files := forwardingCandidateFiles()
	raw, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	files[infrastructureinventory.ProgramName] = raw
	writeForwardingInventory(t, root, files, 0700)
	digest := sha256.Sum256(files[infrastructureinventory.Name])
	cmd := exec.CommandContext(t.Context(), filepath.Join(root, infrastructureinventory.ProgramName), "-test.run=^TestInfrastructureMappedProgramReplacement$", "-test.v")
	cmd.Env = append(os.Environ(), "ARDENTS_TEST_MAPPED_PROGRAM_PIN="+hex.EncodeToString(digest[:]))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mapped program: %v\n%s", err, output)
	}
}
