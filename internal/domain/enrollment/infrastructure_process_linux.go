//go:build linux

package enrollment

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"runtime"
)

func infrastructurePlatform() error {
	if runtime.GOARCH != "amd64" {
		return ErrInput
	}
	return nil
}

func verifyInfrastructureProcess(ctx context.Context, enrolled os.FileInfo, raw []byte) error {
	// /proc/self/exe identifies the actual mapped executable even if its
	// pathname was renamed or replaced after launch. A same-named copy fails.
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		return err
	}
	return checkInfrastructureProcess(ctx, f, enrolled, raw)
}

func checkInfrastructureProcess(ctx context.Context, f fs.File, enrolled os.FileInfo, raw []byte) (err error) {
	defer func() { err = errors.Join(err, f.Close(), ctx.Err()) }()
	before, err := f.Stat()
	if err != nil {
		return err
	}
	if !sameFileState(enrolled, before) {
		return ErrBinding
	}
	matches, err := matchesInfrastructureProgram(f, raw)
	if err != nil {
		return err
	}
	after, err := f.Stat()
	if err != nil {
		return err
	}
	if !sameFileState(before, after) || !matches {
		return ErrBinding
	}
	return nil
}

// Keep reading after a mismatch so a later read failure still precedes
// the final state and binding checks.
func matchesInfrastructureProgram(r io.Reader, raw []byte) (bool, error) {
	var block [32 << 10]byte
	input := io.LimitReader(r, maximumFileLen+1)
	matches := len(raw) <= maximumFileLen
	for {
		n, err := input.Read(block[:])
		if n > len(raw) || !bytes.Equal(block[:n], raw[:n]) {
			matches = false
		}
		raw = raw[min(n, len(raw)):]
		if err == io.EOF {
			return matches && len(raw) == 0, nil
		}
		if err != nil {
			return false, err
		}
	}
}
