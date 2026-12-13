package durable

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dianabuilds/ardents-network/internal/encoding/hex32"
	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
)

const (
	maximumStateGenerations = 64
)

// ErrStateGenerationCapacity indicates that no new immutable generation fits.
var ErrStateGenerationCapacity = errors.New("state generation capacity exhausted")

// Generation is one opaque immutable State generation. Its meaning is
// verified by the State acceptance path before it becomes current.
type Generation struct {
	Name     string
	Epoch    []byte
	Inputs   [][]byte
	Activate bool
}

// ReadGeneration reads only the immutable generation selected by a verified digest.
func (root *Root) ReadGeneration(digest [32]byte) (Generation, error) {
	root.mu.Lock()
	defer root.mu.Unlock()
	if err := root.available(); err != nil {
		return Generation{}, err
	}
	return loadStateGeneration(filepath.Join(root.path, "generations"), fmt.Sprintf("%x", digest), root.limits)
}

func (root *Root) LoadState() (string, []Generation, error) {
	root.mu.Lock()
	defer root.mu.Unlock()
	if err := root.available(); err != nil {
		return "", nil, err
	}
	generationsRoot := filepath.Join(root.path, "generations")
	bound := maximumStateGenerations
	if root.stagingRetained {
		// No writable opening removed the interrupted staging yet.
		bound += maximumOwnedStagingEntries
	}
	entries, err := readBoundedDirectory(generationsRoot, bound)
	if err != nil {
		return "", nil, fmt.Errorf("scan state generations: %w", err)
	}
	generations := make([]Generation, 0, len(entries))
	known := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if root.stagingRetained && retainedStagingEntry(filepath.Join("generations", entry.Name()), entry.Type()) {
			continue
		}
		if !entry.IsDir() || !hex32.Valid(entry.Name()) {
			return "", nil, errors.New("state generation directory is invalid")
		}
		generation, loadErr := loadStateGeneration(generationsRoot, entry.Name(), root.limits)
		if loadErr != nil {
			return "", nil, loadErr
		}
		known[entry.Name()] = true
		generations = append(generations, generation)
	}
	if len(generations) > maximumStateGenerations {
		return "", nil, fmt.Errorf("scan state generations: %w", errDirectoryBound)
	}
	pointer, err := readBoundedFile(filepath.Join(root.path, "current"), 65)
	if os.IsNotExist(err) {
		return "", generations, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("read current state pointer: %w", err)
	}
	current := strings.TrimSuffix(string(pointer), "\n")
	if string(pointer) != current+"\n" || !hex32.Valid(current) || !known[current] {
		return "", nil, errors.New("current state pointer is invalid")
	}
	return current, generations, nil
}

func (root *Root) CommitState(generation Generation) error {
	root.mu.Lock()
	defer root.mu.Unlock()
	if err := root.available(); err != nil {
		return err
	}
	if !hex32.Valid(generation.Name) || len(generation.Epoch) == 0 ||
		int64(len(generation.Epoch)) > root.limits.EpochBytes || len(generation.Inputs) > 64 {
		return errors.New("state generation exceeds its bounds")
	}
	for _, input := range generation.Inputs {
		if len(input) == 0 || int64(len(input)) > root.limits.RecordBytes {
			return errors.New("state generation input exceeds its bound")
		}
	}
	generationsRoot := filepath.Join(root.path, "generations")
	final := filepath.Join(generationsRoot, generation.Name)
	if _, err := os.Stat(final); os.IsNotExist(err) {
		_, committed, scanErr := scanGenerationStaging(generationsRoot)
		if scanErr != nil {
			return fmt.Errorf("scan state generations: %w", scanErr)
		}
		if committed >= maximumStateGenerations {
			return ErrStateGenerationCapacity
		}
	} else if err != nil {
		return err
	}
	staging, err := os.MkdirTemp(generationsRoot, generationStagingPrefix)
	if err != nil {
		return fmt.Errorf("create state generation staging: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(staging)
		}
	}()
	if err := writeStateGeneration(staging, generation); err != nil {
		return err
	}
	if info, statErr := os.Stat(final); statErr == nil {
		if !info.IsDir() || !stateGenerationMatches(final, generation, root.limits) {
			return errors.New("existing immutable state generation disagrees with supplied bytes")
		}
		if err := os.RemoveAll(staging); err != nil {
			return err
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	} else if err := os.Rename(staging, final); err != nil {
		return fmt.Errorf("publish state generation: %w", err)
	}
	committed = true
	if err := durablefile.SyncDirectory(generationsRoot); err != nil {
		return err
	}
	if generation.Activate {
		return replacePointer(root.path, "current", generation.Name)
	}
	return nil
}

func loadStateGeneration(root, name string, limits Limits) (Generation, error) {
	directory := filepath.Join(root, name)
	epoch, err := readBoundedFile(filepath.Join(directory, "epoch.bin"), limits.EpochBytes)
	if err != nil {
		return Generation{}, fmt.Errorf("read state generation Epoch: %w", err)
	}
	inputsRoot := filepath.Join(directory, "inputs")
	entries, err := readBoundedDirectory(inputsRoot, 64)
	if err != nil {
		return Generation{}, fmt.Errorf("scan state generation inputs: %w", err)
	}
	inputs := make([][]byte, len(entries))
	for index, entry := range entries {
		if entry.IsDir() || entry.Name() != fmt.Sprintf("%04d.bin", index) {
			return Generation{}, errors.New("state generation input name is not canonical")
		}
		inputs[index], err = readBoundedFile(filepath.Join(inputsRoot, entry.Name()), limits.RecordBytes)
		if err != nil {
			return Generation{}, fmt.Errorf("read state generation input: %w", err)
		}
	}
	return Generation{Name: name, Epoch: epoch, Inputs: inputs}, nil
}

func writeStateGeneration(directory string, generation Generation) error {
	inputsRoot := filepath.Join(directory, "inputs")
	if err := os.Mkdir(inputsRoot, 0o700); err != nil {
		return err
	}
	if err := writeSynced(filepath.Join(directory, "epoch.bin"), generation.Epoch); err != nil {
		return err
	}
	for index, input := range generation.Inputs {
		if err := writeSynced(filepath.Join(inputsRoot, fmt.Sprintf("%04d.bin", index)), input); err != nil {
			return err
		}
	}
	if err := durablefile.SyncDirectory(inputsRoot); err != nil {
		return err
	}
	return durablefile.SyncDirectory(directory)
}

func stateGenerationMatches(directory string, generation Generation, limits Limits) bool {
	actual, err := loadStateGeneration(filepath.Dir(directory), filepath.Base(directory), limits)
	if err != nil || !bytes.Equal(actual.Epoch, generation.Epoch) || len(actual.Inputs) != len(generation.Inputs) {
		return false
	}
	for index := range actual.Inputs {
		if !bytes.Equal(actual.Inputs[index], generation.Inputs[index]) {
			return false
		}
	}
	return true
}
