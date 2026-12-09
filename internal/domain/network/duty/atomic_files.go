package duty

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
	generationstore "github.com/dianabuilds/ardents-network/internal/storage/generation"
)

func writeGeneration(root, name string, raw []byte) error {
	final := filepath.Join(root, "state-"+name)
	if existing, err := readBounded(final, maximumStateBytes); err == nil {
		if bytes.Equal(existing, raw) {
			return nil
		}
		return errors.New("immutable local role generation disagrees")
	} else if !os.IsNotExist(err) {
		return err
	}
	return durablefile.ReplaceFile(root, ".stage-", "state-"+name, raw)
}

func replaceFile(root, prefix, name, content string) error {
	return durablefile.ReplaceFile(root, "."+prefix+"-", name, []byte(content))
}

func cleanupGenerations(root, current, previous string) error {
	return generationstore.CleanupGenerations(root, current, previous)
}

func readBounded(path string, maximum int64) ([]byte, error) {
	return durablefile.ReadBounded(path, maximum, fmt.Sprintf("bounded local role file exceeds %d bytes", maximum))
}
