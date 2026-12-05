package release

import (
	"errors"
	"fmt"
	"io"
	"os"
)

func (s *floorStore) readBoundedFloorFile(path string, bound int64) ([]byte, error) {
	before, err := s.lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("release: %s is not a regular file", path)
	}
	if before.Size() > bound {
		return nil, fmt.Errorf("release: %s exceeds the bound", path)
	}
	file, err := s.open(path)
	if err != nil {
		return nil, err
	}
	after, statErr := file.Stat()
	securityErr := checkHistoryObject(file, false)
	if statErr != nil || securityErr != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return nil, errors.Join(errors.New("release: state file changed while it was opened"), statErr, securityErr, file.Close())
	}
	limited := &io.LimitedReader{R: file, N: bound + 1}
	buffer, readErr := io.ReadAll(limited)
	finished, finishErr := file.Stat()
	pathAfter, pathErr := s.lstat(path)
	if finishErr != nil || pathErr != nil || !os.SameFile(before, finished) || !os.SameFile(before, pathAfter) || before.Size() != finished.Size() || !before.ModTime().Equal(finished.ModTime()) {
		readErr = errors.Join(readErr, finishErr, pathErr, errors.New("release: history file changed during read"))
	}
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		return nil, errors.Join(readErr, closeErr)
	}
	if int64(len(buffer)) > bound {
		return nil, fmt.Errorf("release: %s exceeds the bound", path)
	}
	return buffer, nil
}

func (s *floorStore) readFloorStoreDirectory(path string, bound int) (result []os.DirEntry, resultErr error) {
	before, err := s.lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("release: state directory is not a directory")
	}
	directory, err := s.open(path)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	after, statErr := directory.Stat()
	securityErr := checkHistoryObject(directory, true)
	if statErr != nil || securityErr != nil || !after.IsDir() || !os.SameFile(before, after) {
		return nil, errors.Join(errors.New("release: state directory changed while it was opened"), statErr, securityErr)
	}
	entries := make([]os.DirEntry, 0, bound)
	for {
		batch, readErr := directory.ReadDir(8)
		entries = append(entries, batch...)
		if len(entries) > bound {
			return nil, fmt.Errorf("release: %s exceeds the entry bound", path)
		}
		if errors.Is(readErr, io.EOF) {
			return entries, nil
		}
		if readErr != nil {
			return nil, readErr
		}
	}
}
