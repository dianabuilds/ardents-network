package launch

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/generation"
	"github.com/dianabuilds/ardents-network/internal/encoding/hex32"
)

// Each startup or replacement retains its own original snapshot until it
// finishes. Selection and externally installed resources stay in the file reader.
func openSelectedGeneration(ctx context.Context, reader *installedFiles) (inspectedGeneration, *generation.Snapshot, error) {
	if err := refusePlatformTransitionRecords(reader.directory); err != nil {
		return inspectedGeneration{}, nil, err
	}
	raw, err := reader.read(ctx, filepath.Join(reader.directory, "selection.json"), 4<<10, 0640, reader.gid)
	if err != nil {
		return inspectedGeneration{}, nil, err
	}
	var selected generationSelection
	if decodeCanonical(raw, 4<<10, &selected) != nil || !hex32.Valid(selected.GenerationDigest) {
		return inspectedGeneration{}, nil, ErrBinding
	}
	parent := filepath.Join(reader.directory, "generations")
	sealed := filepath.Join(parent, selected.GenerationDigest)
	for _, path := range []string{parent, sealed} {
		if err := reader.pinGenerationDirectory(path); err != nil {
			return inspectedGeneration{}, nil, err
		}
	}
	snapshot, err := generation.OpenSnapshot(ctx, parent, reader.directories[parent], reader.directories[sealed], selected.GenerationDigest, reader.gid)
	if err != nil {
		return inspectedGeneration{}, nil, errors.Join(ErrBinding, err)
	}
	files := make(map[string][]byte)
	for _, name := range generation.Names() {
		if name != "binding.json" {
			files[name] = snapshot.Bytes(name)
		}
	}
	checked, err := inspectGeneration(reader.directory, raw, snapshot.Bytes("binding.json"), files)
	if err = errors.Join(err, ctx.Err()); err != nil {
		return inspectedGeneration{}, nil, errors.Join(err, snapshot.Close())
	}
	return checked, snapshot, nil
}

// Shared installed-integrity policy consumes each caller's independent read
// observations. Account and bound resource checks grant no lease or authority.
func (reader *installedFiles) observeAccountAndRoots(checked inspectedGeneration) error {
	uid, gid, err := observeEndpointAccount()
	if err != nil || uid != checked.binding.UID || gid != checked.binding.GID {
		return errors.Join(ErrBinding, err)
	}
	for _, root := range checked.binding.MutableRoots {
		info, err := os.Lstat(root.Path)
		if err != nil || !matchesMutableDirectory(info, uid, gid) {
			return errors.Join(ErrBinding, err)
		}
		native := info.Sys().(*syscall.Stat_t)
		if uint64(native.Dev) != root.Device || native.Ino != root.Inode {
			return ErrBinding
		}
		if err := reader.retainMutableDirectory(root.Path, info); err != nil {
			return err
		}
		for parent := filepath.Dir(root.Path); ; parent = filepath.Dir(parent) {
			info, err := os.Lstat(parent)
			if err != nil || info == nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
				return errors.Join(ErrBinding, err)
			}
			native, ok := info.Sys().(*syscall.Stat_t)
			if !ok || (native.Uid != 0 && native.Uid != uid) {
				return ErrBinding
			}
			if err := reader.retainMutableDirectory(parent, info); err != nil {
				return err
			}
			if filepath.Dir(parent) == parent {
				break
			}
		}
	}
	return nil
}

func (reader *installedFiles) inspectFixedResources(ctx context.Context, checked inspectedGeneration) error {
	digests := make(map[string]string)
	for filename, name := range fixedResourceNames() {
		mode := os.FileMode(0644)
		if name == "ardents-text-linux-amd64" || name == "ardents-worker-lifetime-linux-amd64" {
			mode = 0555
		}
		if name == "ardents-endpoint.service" {
			continue
		}
		body, err := reader.read(ctx, filename, 64<<20, mode, 0)
		if err != nil || !bytes.Equal(body, checked.files[name]) {
			return errors.Join(ErrBinding, err)
		}
		if name != "ardents-text.conf" && name != "ardents-worker-lifetime.conf" {
			digests[filename] = digestHex(body)
		}
	}
	manifest, err := canonicalJSON(struct {
		Schema string            `json:"schema"`
		Files  map[string]string `json:"files"`
	}{"ardents-text-worker-artifact-v2", digests})
	if err != nil {
		return err
	}
	actual, err := reader.read(ctx, "/etc/ardents/text-worker-artifact.json", 64<<10, 0644, 0)
	if err != nil || !bytes.Equal(actual, manifest) {
		return errors.Join(ErrBinding, err)
	}
	return ctx.Err()
}
