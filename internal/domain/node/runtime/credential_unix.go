//go:build linux || darwin

package runtime

import (
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

// loadCredential reads the original runtime certificate and key using the Node file policy.
func loadCredential(certPath, keyPath string) (_ *credentialMaterial, result error) {
	if !pathsyntax.IsCleanAbsolute(certPath) || !pathsyntax.IsCleanAbsolute(keyPath) {
		return nil, errors.New("invalid Node credential paths")
	}
	cert, err := readCredentialFile(certPath, false)
	if err != nil {
		return nil, err
	}
	key, err := readCredentialFile(keyPath, true)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return decodeCredential(cert, key)
}

type credentialFile struct {
	file      *os.File
	info      os.FileInfo
	raw       []byte
	protected bool
}

func (c *credentialFile) close() error {
	if c == nil {
		return nil
	}
	clear(c.raw)
	return c.file.Close()
}

func readCredentialFile(path string, private bool) ([]byte, error) {
	c, err := openCredentialFile(path, private)
	if err != nil {
		return nil, err
	}
	if err := c.file.Close(); err != nil {
		clear(c.raw)
		return nil, err
	}
	return c.raw, nil
}

// The caller owns the descriptor that supplied the validated bytes.
func openCredentialFile(path string, private bool) (_ *credentialFile, result error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	c := &credentialFile{file: f}
	defer func() {
		if result != nil {
			result = errors.Join(result, c.close())
		}
	}()
	c.info, err = f.Stat()
	if err != nil || !c.info.Mode().IsRegular() {
		return nil, errors.Join(errors.New("invalid Node credential file"), err)
	}
	if private {
		uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
		stat, ok := c.info.Sys().(*syscall.Stat_t)
		c.protected = protectedCredentialAccess(c.info, uid, gid)
		if c.protected {
			account, err := user.Lookup("ardents-node")
			group, groupErr := user.LookupGroup("ardents-node")
			if err != nil || groupErr != nil || account.Uid != strconv.FormatUint(uint64(uid), 10) || account.Gid != strconv.FormatUint(uint64(gid), 10) || group.Gid != account.Gid {
				return nil, errors.New("invalid Node TLS key group")
			}
			if err := protectedCredentialAncestors(path); err != nil {
				return nil, err
			}
		} else if !ok || stat.Uid != uid || c.info.Mode().Perm()&0077 != 0 {
			return nil, errors.New("invalid Node TLS key ownership")
		}
	}
	c.raw, err = io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(c.raw) > 8192 {
		return nil, errors.Join(errors.New("runtime Node credential unavailable"), err)
	}
	if c.protected {
		after, statErr := f.Stat()
		named, nameErr := os.Lstat(path)
		if statErr != nil || nameErr != nil || !durablefile.SameFileIdentity(c.info, after) || !durablefile.SameFileIdentity(c.info, named) {
			return nil, errors.Join(errors.New("original protected Node key changed"), statErr, nameErr)
		}
		if err := protectedCredentialAncestors(path); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// This finite native file layout grants no installed Startup or Node duty. The
// actual system principal can read root's non-writable group key. Installation
// independently admits its fixed account and exclusive group before effects;
// this physical reader grants neither that proof nor any installed permission.
// The ordinary runtime-owned private-file policy remains independently checked.
func protectedCredentialAccess(info os.FileInfo, uid, gid uint32) bool {
	if info == nil || uid == 0 || gid == 0 || info.Mode() != 0640 {
		return false
	}
	native, ok := info.Sys().(*syscall.Stat_t)
	return ok && native.Uid == 0 && native.Gid == gid && native.Nlink == 1
}

func protectedCredentialAncestors(path string) error {
	if !pathsyntax.IsCleanAbsolute(path) || path == "/" {
		return errors.New("protected Node credential path unavailable")
	}
	for directory := filepath.Dir(path); ; directory = filepath.Dir(directory) {
		info, err := os.Lstat(directory)
		if err != nil {
			return err
		}
		native, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || info.Mode().Perm()&0022 != 0 || native.Uid != 0 || native.Gid != 0 {
			return errors.New("protected Node credential ancestor unavailable")
		}
		if directory == "/" {
			return nil
		}
	}
}

// PublicKey returns the key identity for the caller's membership comparison.
func (m *credentialMaterial) PublicKey() [ed25519.PublicKeySize]byte {
	return [ed25519.PublicKeySize]byte(m.key.Public().(ed25519.PublicKey))
}

// TLSCertificate lends the original material to the caller's TLS lifetime.
// The caller must join all TLS users before Close.
func (m *credentialMaterial) TLSCertificate() tls.Certificate {
	return m.certificate
}
