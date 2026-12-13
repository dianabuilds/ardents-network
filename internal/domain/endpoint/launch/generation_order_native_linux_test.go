//go:build installation_native

package launch

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/generation"
)

func TestInstallationNativeGenerationWriteOrder(t *testing.T) {
	root := os.Getenv("ARDENTS_INSTALLATION_NATIVE_ROOT")
	if _, err := rootDirectoryAncestors(root); err != nil || os.Geteuid() != 0 {
		t.Fatal("invalid trusted temporary parent or missing root", err)
	}
	request, files, selection := inventoryFixture(t)
	const gid = 65534
	frozen, _, err := freezeGenerationInventory(request, "/installation", files, selection, gid)
	if err != nil {
		t.Fatal(err)
	}
	order := generationWriteOrder(frozen)
	digest := selection.GenerationDigest
	// Stop immediately before each birth, write and Seal, then run to completion.
	for stop := 0; stop <= 2*len(order)+1; stop++ {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			dir, err := os.MkdirTemp(root, "generation-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(dir); err != nil {
					t.Error(err)
				}
			})
			parent := filepath.Join(dir, "generations")
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(parent)
			if err != nil {
				t.Fatal(err)
			}
			owner, err := generation.Create(t.Context(), parent, info, digest, gid)
			if owner != nil {
				defer owner.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			for i, name := range order {
				if stop == 2*i {
					break
				}
				if _, err := owner.CreateFile(t.Context(), name); err != nil {
					t.Fatal(err)
				}
				if stop == 2*i+1 {
					break
				}
				if err := owner.Write(t.Context(), name, frozen[name]); err != nil {
					t.Fatal(err)
				}
			}
			if stop < 2*len(order) {
				if !errors.Is(owner.Seal(t.Context()), generation.ErrBinding) || !errors.Is(owner.Close(), generation.ErrBinding) {
					t.Fatal("incomplete generation lost terminal refusal")
				}
			} else {
				if stop > 2*len(order) {
					if err := owner.Seal(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				if err := owner.Close(); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(parent, digest)
			current, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if stop <= 2*len(order) {
				if current.Mode().Perm() != 0700 {
					t.Fatal("unsealed generation exposed")
				}
				info, err = os.Stat(parent)
				if err != nil {
					t.Fatal(err)
				}
				retry, err := generation.Create(t.Context(), parent, info, digest, gid)
				if retry != nil {
					defer retry.Close()
				}
				if retry != nil || !errors.Is(err, os.ErrExist) {
					t.Fatal("existing attempt was not refused", err)
				}
				return
			}
			if err := os.Chown(parent, 0, gid); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(parent, 0750); err != nil {
				t.Fatal(err)
			}
			info, err = os.Stat(parent)
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := generation.OpenSnapshot(t.Context(), parent, info, current, digest, gid)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := snapshot.Close(); err != nil {
					t.Error(err)
				}
			}()
			for name, want := range files {
				if !bytes.Equal(snapshot.Bytes(name), want) {
					t.Fatalf("changed canonical bytes for %s", name)
				}
			}
			if digestHex(snapshot.Bytes("protected-endpoint.json")) != digest || digestHex(snapshot.Bytes("binding.json")) != selection.BindingDigest {
				t.Fatal("selection digests changed")
			}
		})
	}
}
