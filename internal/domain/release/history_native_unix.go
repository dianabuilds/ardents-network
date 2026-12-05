//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package release

import (
	"errors"
	"os"
	"syscall"
)

const historyPlatformSupported = true

type historyRoot struct{}

func openHistoryRoot(path string, retained bool) (*historyRoot, error) {
	if !retained {
		if err := os.MkdirAll(path, 0700); err != nil {
			return nil, err
		}
	}
	return &historyRoot{}, nil
}

func (*historyRoot) check(info os.FileInfo) error { return checkHistoryRoot(info) }
func (*historyRoot) release() error               { return nil }
func checkHistoryObject(*os.File, bool) error     { return nil }

type historyLease struct {
	file      *os.File
	directory *os.File
	original  os.FileInfo
}

func checkHistoryRoot(info os.FileInfo) error {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0077 != 0 {
		return errors.New("release: history root ownership unavailable")
	}
	return nil
}
func acquireHistoryLease(root string, files *os.Root) (historyLease, error) {
	d, err := files.OpenFile(".", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return historyLease{}, err
	}
	original, err := d.Stat()
	if err == nil {
		err = checkHistoryRoot(original)
	}
	if err != nil {
		return historyLease{}, errors.Join(err, d.Close())
	}
	f, err := files.OpenFile(floorStoreLockName, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return historyLease{}, errors.Join(err, d.Close())
	}
	info, err := f.Stat()
	if err == nil {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 || info.Mode().Perm()&0077 != 0 || !info.Mode().IsRegular() {
			err = errors.New("release: invalid lease ownership")
		}
	}
	if err == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err == nil {
		named, e := os.Lstat(root)
		if e != nil || !os.SameFile(original, named) {
			err = errors.Join(ErrTrustUnavailable, e)
		}
	}
	if err != nil {
		return historyLease{}, errors.Join(err, f.Close(), d.Close())
	}
	return historyLease{file: f, directory: d, original: original}, nil
}
func (l *historyLease) release() error {
	if l.file == nil {
		return nil
	}
	err := errors.Join(syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN), l.file.Close(), l.directory.Close())
	l.file = nil
	l.directory = nil
	return err
}

func (l *historyLease) checkIdentity(root *os.Root) error {
	if l.file == nil || l.directory == nil {
		return ErrTrustUnavailable
	}
	dir, dirErr := l.directory.Stat()
	held, heldErr := root.Stat(".")
	file, fileErr := l.file.Stat()
	named, namedErr := root.Lstat(floorStoreLockName)
	if dirErr != nil || heldErr != nil || fileErr != nil || namedErr != nil ||
		!os.SameFile(l.original, dir) || !os.SameFile(dir, held) || !os.SameFile(file, named) ||
		!file.Mode().IsRegular() || file.Mode() != named.Mode() || file.Mode().Perm()&0077 != 0 {
		return errors.Join(ErrTrustUnavailable, dirErr, heldErr, fileErr, namedErr)
	}
	stat, ok := file.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return ErrTrustUnavailable
	}
	before, originalOK := l.original.Sys().(*syscall.Stat_t)
	after, currentOK := held.Sys().(*syscall.Stat_t)
	if !originalOK || !currentOK || before.Uid != after.Uid || before.Gid != after.Gid {
		return ErrTrustUnavailable
	}
	return nil
}

func (s *floorStore) createFile(path string) (*os.File, error) {
	return s.openFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}
func (s *floorStore) createDirectory(path string) error {
	name, err := s.relative(path)
	if err != nil {
		return err
	}
	return s.files.Mkdir(name, 0700)
}
func (s *floorStore) rename(from, to string) error {
	a, err := s.relative(from)
	if err != nil {
		return err
	}
	b, err := s.relative(to)
	if err != nil {
		return err
	}
	return s.files.Rename(a, b)
}
func (s *floorStore) syncDirectory(path string) error {
	file, err := s.open(path)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
