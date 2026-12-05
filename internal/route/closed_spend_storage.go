package route

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

func openClosedSpendRoot(path string) (*os.Root, os.FileInfo, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, nil, errors.New("closed spend root is invalid")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, nil, errors.New("closed spend root is unavailable")
	}
	if err := validateClosedSpendRootAccess(path, info); err != nil {
		return nil, nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return nil, nil, errors.Join(errors.New("closed spend root changed"), root.Close())
	}
	return root, opened, nil
}

func verifyClosedSpendRoot(path string, identity os.FileInfo, root *os.Root) error {
	current, err := os.Lstat(path)
	if err != nil || !current.IsDir() || current.Mode()&os.ModeSymlink != 0 || !os.SameFile(identity, current) {
		return errors.Join(errors.New("closed spend root identity changed"), err)
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(identity, opened) {
		return errors.Join(errors.New("closed spend retained root changed"), err)
	}
	return nil
}

func openClosedSpendFile(root *os.Root, name string, flag int, create bool) (*os.File, bool, error) {
	before, err := root.Lstat(name)
	if err != nil {
		if !create || !errors.Is(err, os.ErrNotExist) {
			return nil, false, err
		}
		file, createErr := root.OpenFile(name, flag|os.O_CREATE|os.O_EXCL, 0o600)
		if createErr != nil {
			return nil, false, createErr
		}
		if _, inspectErr := verifyClosedSpendFile(root, name, file, 0); inspectErr != nil {
			return nil, false, errors.Join(inspectErr, file.Close())
		}
		return file, true, nil
	}
	if !before.Mode().IsRegular() || before.Mode()&os.ModeSymlink != 0 {
		return nil, false, errors.New("closed spend file is not regular")
	}
	file, err := root.OpenFile(name, flag, 0)
	if err != nil {
		return nil, false, err
	}
	opened, err := verifyClosedSpendFile(root, name, file, -1)
	if err != nil || !os.SameFile(before, opened) {
		return nil, false, errors.Join(errors.New("closed spend file changed"), err, file.Close())
	}
	return file, false, nil
}

func verifyClosedSpendFile(root *os.Root, name string, file *os.File, expectedSize int64) (os.FileInfo, error) {
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || opened.Mode()&os.ModeSymlink != 0 {
		return nil, errors.Join(errors.New("closed spend file is unavailable"), err)
	}
	if err := validateClosedSpendFileAccess(file, opened); err != nil {
		return nil, err
	}
	current, err := root.Lstat(name)
	if err != nil || !current.Mode().IsRegular() || current.Mode()&os.ModeSymlink != 0 || !os.SameFile(opened, current) {
		return nil, errors.Join(errors.New("closed spend file identity changed"), err)
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(opened, after) || expectedSize >= 0 && after.Size() != expectedSize {
		return nil, errors.Join(errors.New("closed spend file state changed"), err)
	}
	if err := validateClosedSpendFileAccess(file, after); err != nil {
		return nil, err
	}
	return after, nil
}

func initializeClosedSpendFile(root *os.Root, name string, file *os.File, raw []byte) error {
	if _, err := verifyClosedSpendFile(root, name, file, 0); err != nil {
		return err
	}
	written, err := file.Write(raw)
	if err == nil && written != len(raw) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = file.Sync()
	}
	if err == nil {
		_, err = verifyClosedSpendFile(root, name, file, int64(len(raw)))
	}
	if err == nil {
		err = syncClosedSpendDirectory(root)
	}
	return err
}

func readClosedSpendFile(root *os.Root, name string, file *os.File, maximum int) ([]byte, error) {
	before, err := verifyClosedSpendFile(root, name, file, -1)
	if err != nil {
		return nil, err
	}
	if before.Size() < 0 || before.Size() > int64(maximum) {
		return nil, errors.New("closed spend file exceeds bound")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(file, int64(maximum)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maximum {
		return nil, errors.New("closed spend file exceeds bound")
	}
	if _, err := verifyClosedSpendFile(root, name, file, int64(len(raw))); err != nil {
		return nil, err
	}
	return raw, nil
}

func truncateClosedSpendFile(root *os.Root, name string, file *os.File, before, size int64) error {
	if _, err := verifyClosedSpendFile(root, name, file, before); err != nil {
		return err
	}
	if err := file.Truncate(size); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	_, err := verifyClosedSpendFile(root, name, file, size)
	return err
}

func replaceClosedSpendFile(root *os.Root, name string, current *os.File, expectedSize int64, raw []byte) (*os.File, error) {
	if _, err := verifyClosedSpendFile(root, name, current, expectedSize); err != nil {
		return nil, err
	}
	temporary, temporaryName, err := createClosedSpendTemporary(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Remove(temporaryName) }()
	written, err := temporary.Write(raw)
	if err == nil && written != len(raw) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = temporary.Sync()
	}
	var temporaryInfo os.FileInfo
	if err == nil {
		temporaryInfo, err = verifyClosedSpendFile(root, temporaryName, temporary, int64(len(raw)))
	}
	err = errors.Join(err, temporary.Close())
	if err != nil {
		return nil, err
	}
	if err := root.Rename(temporaryName, name); err != nil {
		return nil, err
	}
	if err := syncClosedSpendDirectory(root); err != nil {
		return nil, err
	}
	next, _, err := openClosedSpendFile(root, name, os.O_RDWR, false)
	if err != nil {
		return nil, err
	}
	nextInfo, err := verifyClosedSpendFile(root, name, next, int64(len(raw)))
	if err != nil || !os.SameFile(temporaryInfo, nextInfo) {
		return nil, errors.Join(errors.New("closed spend replacement changed"), err, next.Close())
	}
	if err := current.Close(); err != nil {
		return nil, errors.Join(err, next.Close())
	}
	return next, nil
}

func createClosedSpendTemporary(root *os.Root) (*os.File, string, error) {
	for range 8 {
		var suffix [16]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return nil, "", err
		}
		name := ".closed-spend-" + hex.EncodeToString(suffix[:])
		file, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		if _, err := verifyClosedSpendFile(root, name, file, 0); err != nil {
			return nil, "", errors.Join(err, file.Close())
		}
		return file, name, nil
	}
	return nil, "", errors.New("closed spend temporary name is unavailable")
}
