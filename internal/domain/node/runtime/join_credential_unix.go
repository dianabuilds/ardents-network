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

	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

// joinCredential retains original file custody as well as the exact in-memory
// TLS key. A changed path never authorizes reloading or replacing that key.
type joinCredential struct {
	mu             sync.Mutex
	material       *credentialMaterial
	files          [2]*credentialFile
	failed, result error
	closed         bool
}

// openJoinCredential loads the original material and retains its files for reobservation.
func openJoinCredential(certPath, keyPath string) (_ *joinCredential, result error) {
	if !pathsyntax.IsCleanAbsolute(certPath) || !pathsyntax.IsCleanAbsolute(keyPath) {
		return nil, errors.New("invalid original JOIN credential paths")
	}
	c := &joinCredential{}
	defer func() {
		if result != nil {
			result = errors.Join(result, c.Close())
		}
	}()
	for i, path := range []string{certPath, keyPath} {
		original, err := openCredentialFile(path, i == 1)
		if err != nil {
			return nil, err
		}
		c.files[i] = original
	}
	material, err := decodeCredential(c.files[0].raw, c.files[1].raw)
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
	if c.files[1].protected {
		if err := protectedCredentialAncestors(c.files[1].file.Name()); err != nil {
			c.failed = err
			return err
		}
	}
	for _, originalFile := range c.files {
		f := originalFile.file
		info, err := f.Stat()
		if err == nil {
			var pathInfo os.FileInfo
			pathInfo, err = os.Lstat(f.Name())
			if err == nil && (!info.Mode().IsRegular() || !durablefile.SameFileIdentity(originalFile.info, info) || !durablefile.SameFileIdentity(info, pathInfo) || info.Size() != int64(len(originalFile.raw))) {
				err = errors.New("original JOIN credential custody changed")
			}
		}
		if err == nil {
			raw := make([]byte, len(originalFile.raw)+1)
			n, readErr := f.ReadAt(raw, 0)
			if readErr != nil && readErr != io.EOF {
				err = readErr
			}
			if err == nil && !bytes.Equal(raw[:n], originalFile.raw) {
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
		for _, f := range c.files {
			c.result = errors.Join(c.result, f.close())
		}
		c.result = errors.Join(c.result, c.material.Close())
	}
	return c.result
}

// PublicKey returns the original key identity for membership comparison.
func (c *joinCredential) PublicKey() [ed25519.PublicKeySize]byte {
	return c.material.PublicKey()
}

// TLSCertificate lends the original material until its borrowers join.
func (c *joinCredential) TLSCertificate() tls.Certificate {
	return c.material.TLSCertificate()
}
