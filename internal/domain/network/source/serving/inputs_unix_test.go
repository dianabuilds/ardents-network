//go:build linux || darwin

package serving

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/source/servingdeclaration"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
)

// unixTempDir resolves the platform temp root to its real path: on macOS the
// system temp directory lives behind the /var symlink, and the no-follow walk
// must refuse symlinked ancestors rather than traverse them.
func unixTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// This fixture isolates native file custody. It grants no healthy State,
// process protection, credential, transport or installed admission.
func sourceCustodyFixture(t *testing.T) (string, servingdeclaration.ServingDeclaration) {
	t.Helper()
	parent := unixTempDir(t)
	paths := make([]string, 4)
	for i, name := range []string{"plan", "certificate", "key", "ca"} {
		dir := filepath.Join(parent, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		paths[i] = filepath.Join(dir, "input")
		if err := os.WriteFile(paths[i], []byte("bounded original bytes"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	plan := servingdeclaration.ServingDeclaration{Network: &servingdeclaration.ServingNetwork{Root: filepath.Join(parent, "state"), NetworkID: [32]byte{1}, Authorities: [][32]byte{{2}}, Threshold: 1, ProfileAuthority: [32]byte{2}, ClockObservationFile: filepath.Join(parent, "clock")},
		ProcessProfile: "ardents-source-process-v1", ParticipationRoot: filepath.Join(parent, "participation"), Address: "127.0.0.1:12345", Certificate: paths[1], PrivateKey: paths[2], ClientRoot: paths[3], ClientPins: [][32]byte{{3}}}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths[0], raw, 0600); err != nil {
		t.Fatal(err)
	}
	return paths[0], plan
}

func TestSourceOriginalInputsRetainEveryFileAndAncestor(t *testing.T) {
	for _, name := range []string{"plan", "certificate", "key", "ca"} {
		for _, fault := range []string{"replace", "mutate", "unlink", "access", "ancestor-replace", "ancestor-access"} {
			t.Run(name+"/"+fault, func(t *testing.T) {
				path, plan := sourceCustodyFixture(t)
				selected := map[string]string{"plan": path, "certificate": plan.Certificate, "key": plan.PrivateKey, "ca": plan.ClientRoot}[name]
				inputs, _, err := acquireInputs(t.Context(), path, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer inputs.Close()
				original, err := os.ReadFile(selected)
				if err != nil {
					t.Fatal(err)
				}
				switch fault {
				case "replace":
					if err = os.Rename(selected, selected+".original"); err == nil {
						err = os.WriteFile(selected, original, 0600)
					}
				case "mutate":
					changed := append([]byte(nil), original...)
					changed[len(changed)-1] ^= 1
					err = os.WriteFile(selected, changed, 0600)
				case "unlink":
					err = os.Remove(selected)
				case "access":
					err = os.Chmod(selected, 0400)
				case "ancestor-replace":
					parent := filepath.Dir(selected)
					if err = os.Rename(parent, parent+".original"); err == nil {
						if err = os.Mkdir(parent, 0700); err == nil {
							err = os.WriteFile(selected, original, 0600)
						}
					}
				case "ancestor-access":
					err = os.Chmod(filepath.Dir(selected), 0500)
					defer os.Chmod(filepath.Dir(selected), 0700)
				}
				if err != nil {
					t.Fatal(err)
				}
				if err = inputs.Check(); !errors.Is(err, artifacts.ErrObservedInput) {
					t.Fatal("original loss accepted", err)
				}
				// Restore pathname bytes/access; denial remains original and permanent.
				if fault == "ancestor-access" {
					if err := os.Chmod(filepath.Dir(selected), 0700); err != nil {
						t.Fatal(err)
					}
				}
				if fault == "access" {
					if err := os.Chmod(selected, 0600); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(selected, original, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(selected, 0600); err != nil {
					t.Fatal(err)
				}
				if next := inputs.Check(); next != err {
					t.Fatal("restoration revived original lifetime", next)
				}
			})
		}
	}
}

func TestSourceInputCustodyDoesNotFreezeLiveClockEvidence(t *testing.T) {
	path, plan := sourceCustodyFixture(t)
	inputs, _, err := acquireInputs(t.Context(), path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer inputs.Close()
	if err := os.WriteFile(plan.Network.ClockObservationFile, []byte("external live evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(plan.Network.ClockObservationFile, now, now); err != nil {
		t.Fatal(err)
	}
	if err := inputs.Check(); err != nil {
		t.Fatal("fixed input custody took over live clock policy", err)
	}
}

func TestSourcePartialInputAcquisitionJoinsAndRefusesLateBytes(t *testing.T) {
	for input := range 4 {
		t.Run([]string{"plan", "certificate", "key", "ca"}[input], func(t *testing.T) {
			path, _ := sourceCustodyFixture(t)
			var files []*os.File
			inputs, _, err := acquireInputs(t.Context(), path, func(phase string, f *os.File) {
				if phase != "read" {
					return
				}
				files = append(files, f)
				if len(files) == input+1 {
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
				}
			})
			if inputs != nil || !errors.Is(err, artifacts.ErrObservedInput) || !errors.Is(err, os.ErrClosed) {
				t.Fatal("partial acquisition adopted late input or dropped close failure", err)
			}
			for _, f := range files {
				if _, err := f.Stat(); !errors.Is(err, os.ErrClosed) {
					t.Fatal("partial creator left native input unjoined", err)
				}
			}
		})
	}
}
