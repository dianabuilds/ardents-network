//go:build linux || darwin

package runtime

import (
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
	"github.com/dianabuilds/ardents-network/internal/pathcheck"
)

// loadCredential reads the original runtime certificate and key using the Node file policy.
func loadCredential(certPath, keyPath string) (_ *credentialMaterial, result error) {
	if !pathcheck.IsCleanAbsolute(certPath) || !pathcheck.IsCleanAbsolute(keyPath) {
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

func readCredentialFile(path string, private bool) (raw []byte, result error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		result = errors.Join(result, f.Close())
		if result != nil {
			clear(raw)
			raw = nil
		}
	}()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.Join(errors.New("invalid Node credential file"), err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	protected := private && protectedCredentialAccess(info, uint32(os.Geteuid()), uint32(os.Getegid()))
	if private && (!ok || !protected && (stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0077 != 0)) {
		return nil, errors.New("invalid Node TLS key ownership")
	}
	if protected {
		if err := protectedCredentialAncestors(path); err != nil {
			return nil, err
		}
	}
	raw, err = io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(raw) > 8192 {
		clear(raw)
		return nil, errors.Join(errors.New("runtime Node credential unavailable"), err)
	}
	if protected {
		after, statErr := f.Stat()
		named, nameErr := os.Lstat(path)
		if statErr != nil || nameErr != nil || !durablefile.SameFileIdentity(info, after) || !durablefile.SameFileIdentity(info, named) {
			clear(raw)
			return nil, errors.Join(errors.New("original protected Node key changed"), statErr, nameErr)
		}
		if err := protectedCredentialAncestors(path); err != nil {
			clear(raw)
			return nil, err
		}
	}
	return raw, nil
}

// This finite native file layout grants no installed Startup or Node duty. The
// actual system principal can read root's non-writable group key. Installation
// independently admits its fixed account and exclusive group before effects;
// this physical reader grants neither that proof nor any installed permission.
// The ordinary runtime-owned private-file policy remains independently checked.
func protectedCredentialAccess(info os.FileInfo, uid, gid uint32) bool {
	if info == nil || uid < 100 || uid > 999 || gid != uid || !info.Mode().IsRegular() || info.Mode()&os.ModeType != 0 || info.Mode().Perm() != 0640 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	native, ok := info.Sys().(*syscall.Stat_t)
	return ok && native.Uid == 0 && native.Gid == gid && native.Nlink == 1
}

func protectedCredentialAncestors(path string) error {
	if !pathcheck.IsCleanAbsolute(path) || path == "/" {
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
