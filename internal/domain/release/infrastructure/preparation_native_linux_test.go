//go:build linux && network_signing_native

package infrastructure

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
)

func TestNetworkSigningInfrastructureLateInventoryMutation(t *testing.T) {
	parent := infrastructureNativeWorkspace(t)
	dir := infrastructureInventoryFixture(t, parent)
	extra := filepath.Join(dir, "extra")
	raw, err := PrepareRuntimeInventoryFile(t.Context(), "source", dir, filepath.Join(parent, "late-inventory"), func(stage string, _ *os.File) {
		if stage == "before-directory-sync" {
			if err := os.WriteFile(extra, []byte("added after readback"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	})
	if raw != nil || err == nil {
		t.Fatal("late inventory addition published", err)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkSigningInfrastructureBindsOriginalPublicInput(t *testing.T) {
	destination := filepath.Join(infrastructureNativeWorkspace(t), "output")
	parent := t.TempDir()
	path := filepath.Join(parent, "public")
	if err := os.WriteFile(path, []byte("public bytes"), 0600); err != nil {
		t.Fatal(err)
	}

	raw, err := PrepareRuntimeCommand(t.Context(), []string{"prepare-runtime-descriptor", "source", "one", "1", path, path, destination})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateResources(raw, []byte("public bytes"), []byte("public bytes")); err != nil {
		t.Fatal("published descriptor does not bind the original program and template", err)
	}
	refused := destination + "-substitution"
	raw, err = PrepareRuntimeDescriptorFile(t.Context(), "source", "one", 1, path, path, refused, func(stage string, _ *os.File) {
		if stage == "before-directory" {
			if err := os.WriteFile(path, []byte("substitution"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	})
	if raw != nil || err == nil {
		t.Fatal("substituted input produced a descriptor", err)
	}
	if _, err := os.Lstat(refused); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("substitution reached output creation", err)
	}
}

func TestNetworkSigningInfrastructureReobservesOutputMetadata(t *testing.T) {
	for _, fault := range []string{"group", "modification-time"} {
		t.Run(fault, func(t *testing.T) {
			parent := infrastructureNativeWorkspace(t)
			input := filepath.Join(parent, "public")
			if err := os.WriteFile(input, []byte("public bytes"), 0600); err != nil {
				t.Fatal(err)
			}
			destination := filepath.Join(parent, "descriptor")
			path := filepath.Join(destination, "infrastructure-source.json")
			changed := false
			raw, err := PrepareRuntimeDescriptorFile(t.Context(), "source", "one", 1, input, input, destination, func(stage string, _ *os.File) {
				if stage != "closed" {
					return
				}
				var err error
				if fault == "group" {
					err = os.Chown(path, 0, 1)
				} else {
					then := time.Unix(1_700_000_000, 0)
					err = os.Chtimes(path, then, then)
				}
				if err != nil {
					t.Fatal(err)
				}
				changed = true
			})
			if !changed || raw != nil || err == nil {
				t.Fatalf("changed output metadata published: changed=%v err=%v", changed, err)
			}
		})
	}
}

func TestNetworkSigningInfrastructureOriginalCustodyRefusesMutationAndLateClose(t *testing.T) {
	for _, stage := range []string{"before-file", "written", "commit"} {
		t.Run(stage, func(t *testing.T) {
			parent := infrastructureNativeWorkspace(t)
			program, template := filepath.Join(parent, "program"), filepath.Join(parent, "template")
			if err := os.WriteFile(program, []byte("public program"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(template, []byte("public template"), 0600); err != nil {
				t.Fatal(err)
			}
			destination := filepath.Join(parent, "output")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			observed := false
			raw, err := PrepareRuntimeDescriptorFile(ctx, "source", "one", 1, program, template, destination, func(label string, f *os.File) {
				if label != stage || observed {
					return
				}
				observed = true
				if stage == "written" {
					cancel()
					if err := f.Close(); err != nil {
						t.Error(err)
					}
					return
				}
				if err := os.WriteFile(template, []byte("changed resource"), 0600); err != nil {
					t.Error(err)
				}
			})
			if !observed || err == nil || raw != nil {
				t.Fatal("original custody loss published", observed, err)
			}
			if stage == "written" && (!strings.Contains(err.Error(), "closed") || !strings.Contains(err.Error(), "canceled")) {
				t.Fatal("independent cancellation/physical Close lost", err)
			}
			// Restored bytes cannot adopt partial original output. A fresh output
			// with independently re-admitted inputs supplies the healthy counterpart.
			if err := os.WriteFile(template, []byte("public template"), 0600); err != nil {
				t.Fatal(err)
			}
			if raw, err := PrepareRuntimeDescriptorFile(t.Context(), "source", "one", 1, program, template, destination, nil); err == nil || raw != nil {
				t.Fatal("partial output adopted")
			}
			if raw, err := PrepareRuntimeDescriptorFile(t.Context(), "source", "one", 1, program, template, filepath.Join(parent, "fresh"), nil); err != nil || len(raw) == 0 {
				t.Fatal("fresh healthy counterpart", err)
			}
		})
	}
}

func infrastructureNativeWorkspace(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Fatal("invalid environment: Linux root required")
	}
	parent := t.TempDir()
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	chain, err := artifacts.OpenDirectoryChain(t.Context(), parent, nil)
	if err != nil {
		t.Fatal("invalid environment", err)
	}
	if err := errors.Join(chain.CheckRootAccess(), chain.Close()); err != nil {
		t.Fatal("invalid environment: root-controlled ancestors required", err)
	}

	return parent
}

func infrastructureInventoryFixture(t *testing.T, parent string) string {
	t.Helper()
	dir := filepath.Join(parent, "distribution")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	program, unit := filepath.Join(dir, "ardents-node-linux-amd64"), filepath.Join(dir, "ardents-source.service")
	for path, value := range map[string][]byte{program: []byte("public program"), unit: []byte("public template")} {
		if err := os.WriteFile(path, value, 0600); err != nil {
			t.Fatal(err)
		}
	}
	output := filepath.Join(parent, "descriptor")
	if _, err := PrepareRuntimeDescriptorFile(t.Context(), "source", "one", 1, program, unit, output, nil); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(output, "infrastructure-source.json"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"infrastructure-source.json": raw, "root.json": []byte("{}"), "timestamp.json": []byte("{}"), "snapshot.json": []byte("{}"), "targets.json": []byte("{}")}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
