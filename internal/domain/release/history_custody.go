package release

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

// The native lease and this descriptor belong to the same original root.
// A failed observation permanently retires the owner; restoring a name cannot
// restore its right to read floors or publish an authorization.
func (s *floorStore) checkHistoryIdentity() error {
	if s.closed {
		return ErrClosed
	}
	if s.failure != nil {
		return s.failure
	}
	if err := errors.Join(s.checkRootIdentity(), s.lease.checkIdentity(s.files)); err != nil {
		s.failure = err
		return err
	}
	return nil
}

func (s *floorStore) checkRootIdentity() error {
	if s.files == nil || s.identity == nil {
		return ErrTrustUnavailable
	}
	held, heldErr := s.files.Stat(".")
	named, namedErr := os.Lstat(s.path)
	if heldErr != nil || namedErr != nil || !os.SameFile(s.identity, held) || !os.SameFile(held, named) ||
		!held.IsDir() || held.Mode() != s.identity.Mode() || named.Mode() != held.Mode() {
		return errors.Join(ErrTrustUnavailable, heldErr, namedErr)
	}
	return s.root.check(held)
}

func (s *floorStore) relative(path string) (string, error) {
	name, err := filepath.Rel(s.path, path)
	if err != nil || !filepath.IsLocal(name) {
		return "", errors.Join(ErrTrustUnavailable, err)
	}
	return name, nil
}

func (s *floorStore) lstat(path string) (os.FileInfo, error) {
	name, err := s.relative(path)
	if err != nil {
		return nil, err
	}
	return s.files.Lstat(name)
}

func (s *floorStore) open(path string) (*os.File, error) { return s.openFile(path, os.O_RDONLY, 0) }

func (s *floorStore) openFile(path string, flags int, mode os.FileMode) (*os.File, error) {
	name, err := s.relative(path)
	if err != nil {
		return nil, err
	}
	return s.files.OpenFile(name, flags, mode)
}

func (s *floorStore) remove(path string) error {
	name, err := s.relative(path)
	if err != nil {
		return err
	}
	return s.files.Remove(name)
}

func (s *floorStore) removeAll(path string) error {
	name, err := s.relative(path)
	if err != nil || name == "." {
		return errors.Join(ErrTrustUnavailable, err)
	}
	return s.files.RemoveAll(name)
}

// Match the retained recovery grammar on every platform; random hexadecimal
// names would become foreign residue after an interrupted publication.
func (s *floorStore) tempName(parent, prefix string) (string, error) {
	var random [4]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return filepath.Join(parent, prefix+strconv.FormatUint(uint64(binary.BigEndian.Uint32(random[:])), 10)), nil
}

func (s *floorStore) createTempDirectory(parent, prefix string) (string, error) {
	for range 100 {
		path, err := s.tempName(parent, prefix)
		if err != nil {
			return "", err
		}
		if err = s.createDirectory(path); err == nil {
			return path, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("release: cannot create unique staging directory")
}

func (s *floorStore) createTempFile(parent, prefix string) (*os.File, error) {
	for range 100 {
		path, err := s.tempName(parent, prefix)
		if err != nil {
			return nil, err
		}
		file, err := s.createFile(path)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	return nil, errors.New("release: cannot create unique staged pointer")
}
