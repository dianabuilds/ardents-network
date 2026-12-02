//go:build linux || darwin

package runtime

import (
	"bytes"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
	"github.com/dianabuilds/ardents-network/internal/pathcheck"
)

// joinCredential retains original file custody as well as the exact in-memory
// TLS key. A changed path never authorizes reloading or replacing that key.
type joinCredential struct {
	mu             sync.Mutex
	material       *credentialMaterial
	files          [2]*os.File
	identity       [2]os.FileInfo
	contents       [2][]byte
	failed, result error
	closed         bool
	protectedKey   bool
}

// openJoinCredential loads the original material and retains its files for reobservation.
func openJoinCredential(certPath, keyPath string) (_ *joinCredential, result error) {
	if !pathcheck.IsCleanAbsolute(certPath) || !pathcheck.IsCleanAbsolute(keyPath) {
		return nil, errors.New("invalid original JOIN credential paths")
	}
	c := &joinCredential{}
	defer func() {
		if result != nil {
			result = errors.Join(result, c.Close())
		}
	}()
	for i, path := range []string{certPath, keyPath} {
		// The ordinary credential reader validates canonical paths, ownership,
		// permissions and bounded regular input before original pins are acquired.
		raw, err := readCredentialFile(path, i == 1)
		if err != nil {
			return nil, err
		}
		c.contents[i] = raw
		c.files[i], err = os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return nil, err
		}
		c.identity[i], err = c.files[i].Stat()
		if err != nil {
			return nil, err
		}
		info := c.identity[i]
		if !info.Mode().IsRegular() || info.Size() > 8192 || i == 1 && !joinPrivateCredentialAccess(info, uint32(os.Geteuid()), uint32(os.Getegid())) {
			return nil, errors.New("original JOIN credential pin unavailable")
		}
	}
	c.protectedKey = protectedCredentialAccess(c.identity[1], uint32(os.Geteuid()), uint32(os.Getegid()))
	material, err := decodeCredential(c.contents[0], c.contents[1])
	if err == errInvalidRuntimeKey {
		return nil, errors.New("original JOIN TLS key unavailable")
	}
	if err != nil {
		return nil, err
	}
	c.material = material
	if err := c.Check(); err != nil {
		return nil, err
	}
	return c, nil
}

// Check reobserves the original files and retains the first custody failure.
func (c *joinCredential) Check() error {
	if c == nil {
		return errors.New("original JOIN credential absent")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failed != nil {
		return c.failed
	}
	if c.closed {
		return errors.New("original JOIN credential closed")
	}
	if c.protectedKey {
		if err := protectedCredentialAncestors(c.files[1].Name()); err != nil {
			c.failed = err
			return err
		}
	}
	for i, f := range c.files {
		info, err := f.Stat()
		if err == nil {
			var pathInfo os.FileInfo
			pathInfo, err = os.Lstat(f.Name())
			if err == nil && (!info.Mode().IsRegular() || !durablefile.SameFileIdentity(c.identity[i], info) || !durablefile.SameFileIdentity(info, pathInfo) || info.Size() != int64(len(c.contents[i]))) {
				err = errors.New("original JOIN credential custody changed")
			}
		}
		if err == nil {
			original, originalOK := c.identity[i].Sys().(*syscall.Stat_t)
			current, currentOK := info.Sys().(*syscall.Stat_t)
			oc, ocOK := durablefile.InodeChangeTime(c.identity[i])
			cc, ccOK := durablefile.InodeChangeTime(info)
			if !originalOK || !currentOK || !ocOK || !ccOK || original.Uid != current.Uid || original.Gid != current.Gid || oc != cc {
				err = errors.New("original JOIN credential metadata changed")
			}
		}
		if err == nil {
			raw := make([]byte, len(c.contents[i])+1)
			n, readErr := f.ReadAt(raw, 0)
			if readErr != nil && readErr != io.EOF {
				err = readErr
			}
			if err == nil && !bytes.Equal(raw[:n], c.contents[i]) {
				err = errors.New("original JOIN credential bytes changed")
			}
			clear(raw)
		}
		if err != nil {
			c.failed = err
			return err
		}
	}
	return nil
}

// Close releases original file pins and erases the key after TLS join.
func (c *joinCredential) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		for i, f := range c.files {
			if f != nil {
				c.result = errors.Join(c.result, f.Close())
			}
			clear(c.contents[i])
		}
		c.result = errors.Join(c.result, c.material.Close())
	}
	return c.result
}

// The original reader already admits this exact protected root:system-group
// delivery. Retaining JOIN file custody must preserve that same policy rather
// than reject it using the separate runtime-owned development-file policy.
func joinPrivateCredentialAccess(info os.FileInfo, uid, gid uint32) bool {
	if protectedCredentialAccess(info, uid, gid) {
		return true
	}
	if info == nil || !info.Mode().IsRegular() {
		return false
	}
	native, ok := info.Sys().(*syscall.Stat_t)
	return ok && native.Uid == uid && info.Mode().Perm()&0077 == 0
}

// PublicKey returns the original key identity for membership comparison.
func (c *joinCredential) PublicKey() [ed25519.PublicKeySize]byte {
	return c.material.PublicKey()
}

// TLSCertificate lends the original material until its borrowers join.
func (c *joinCredential) TLSCertificate() tls.Certificate {
	return c.material.TLSCertificate()
}
