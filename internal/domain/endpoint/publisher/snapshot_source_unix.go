//go:build linux || darwin

package publisher

import (
	"io"
	"os"
)

// snapshotCleanupFailure carries the joined physical result for Administration
// through the original request, independently of its setup result.
type snapshotCleanupFailure struct{ error }

func (failure snapshotCleanupFailure) Unwrap() error                { return failure.error }
func (failure snapshotCleanupFailure) JoinedSnapshotCleanup() error { return failure.error }

type snapshotSource struct {
	file    *os.File
	size    int64
	staging *publicationSetup
	release func()
}

// openReader borrows the original source while the Publication owns it.
// Each reader starts at offset zero without sharing the descriptor cursor.
func (source *snapshotSource) openReader() *io.SectionReader {
	return io.NewSectionReader(source.file, 0, source.size)
}

func (source *snapshotSource) close() error {
	if err := source.file.Close(); err != nil {
		return err
	}
	source.release()
	return nil
}
