package durablefile

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
)

// ReadDirectory returns up to limit entries in name order. Callers checking
// a fixed inventory request one more than they accept, then reject overflow
// before using any entry. A full prefix is not a sorted view of the whole root.
func ReadDirectory(path string, limit int) ([]os.DirEntry, error) {
	if limit <= 0 {
		return nil, os.ErrInvalid
	}
	directory, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return readDirectory(directory, limit)
}

type directoryReader interface {
	ReadDir(int) ([]os.DirEntry, error)
	Close() error
}

func readDirectory(directory directoryReader, limit int) ([]os.DirEntry, error) {
	entries, err := directory.ReadDir(limit)
	for err == nil && len(entries) < limit {
		var more []os.DirEntry
		more, err = directory.ReadDir(limit - len(entries))
		entries = append(entries, more...)
	}
	if err == io.EOF {
		err = nil
	}
	if err = errors.Join(err, directory.Close()); err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}
