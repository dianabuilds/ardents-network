//go:build linux || darwin

package artifacts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

var ErrObservedInput = errors.New("original observed input unavailable")

// ObservedInputs retains files for a single synchronous startup or recovery
// operation. The caller checks them before handing off decoded data or
// changing retained history, then closes them on the same call path.
type ObservedInputs struct {
	ctx      context.Context
	files    []*ObservedInput
	observe  func(string, *os.File)
	failed   error
	closed   bool
	closeErr error
}

type ObservedInput struct {
	parent  *DirectoryChain
	file    *os.File
	info    os.FileInfo
	raw     []byte
	observe func(string, *os.File)
}

func NewObservedInputs(ctx context.Context, observe func(string, *os.File)) *ObservedInputs {
	return &ObservedInputs{ctx: ctx, observe: observe}
}

// Bytes lends the exact admitted bytes until Close.
func (f *ObservedInput) Bytes() []byte { return f.raw }

// Files returns the admitted handles in acquisition order. The caller borrows
// their content while it retains the original inputs.
func (inputs *ObservedInputs) Files() []*ObservedInput {
	return append([]*ObservedInput(nil), inputs.files...)
}

// Info returns the original native file observation.
func (f *ObservedInput) Info() os.FileInfo { return f.info }

// Acquire opens a single-link original. A runtime key must be private to the
// invoking user. Public input access is retained for the final check.
func (in *ObservedInputs) Acquire(path string, maximum int64, private bool) (*ObservedInput, error) {
	if err := in.status(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		in.failed = ErrObservedInput
		return nil, in.failed
	}
	uid := uint32(os.Geteuid())
	p, err := OpenDirectoryChain(in.ctx, filepath.Dir(path), nil)
	if err != nil {
		return nil, in.record(errors.Join(ErrObservedInput, err))
	}
	f := &ObservedInput{parent: p, observe: in.observe}
	in.files = append(in.files, f)
	f.file, err = p.OpenFile(filepath.Base(path))
	if err != nil {
		return nil, in.record(errors.Join(ErrObservedInput, err))
	}
	var afterRead func(*os.File)
	if in.observe != nil {
		afterRead = func(file *os.File) { in.observe("read", file) }
	}
	f.info, f.raw, err = ReadRetainedFile(f.file, maximum, func(mode os.FileMode, owner uint32) bool {
		return !private || owner == uid && mode.Perm()&0077 == 0
	}, afterRead)
	if err != nil {
		return nil, in.record(observedInputError(err))
	}
	if err := f.check(); err != nil {
		return nil, in.record(err)
	}
	if err := in.ctx.Err(); err != nil {
		return nil, err
	}
	return f, nil
}

func (in *ObservedInputs) record(err error) error {
	in.failed = errors.Join(err, in.ctx.Err())
	return in.failed
}

func (in *ObservedInputs) status() error {
	if in == nil || in.closed || in.ctx == nil {
		return ErrObservedInput
	}
	if in.failed != nil {
		return in.failed
	}
	return in.ctx.Err()
}

func (in *ObservedInputs) Check() error {
	if err := in.status(); err != nil {
		return err
	}
	for _, file := range in.files {
		if err := file.check(); err != nil {
			return in.record(err)
		}
		if err := in.ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

func (f *ObservedInput) check() error {
	var observe func(*os.File)
	if f.observe != nil {
		observe = func(file *os.File) { f.observe("check", file) }
	}
	return observedInputError(f.parent.CheckRetainedFile(f.file, f.info, f.raw, observe))
}

func observedInputError(err error) error {
	if err == ErrInput {
		return ErrObservedInput
	}
	if err != nil {
		return errors.Join(ErrObservedInput, err)
	}
	return nil
}

func (in *ObservedInputs) Close() error {
	if in == nil {
		return nil
	}
	if in.closed {
		return in.closeErr
	}
	in.closed = true
	for _, f := range in.files {
		if f.file != nil {
			if in.observe != nil {
				in.observe("close", f.file)
			}
			in.closeErr = errors.Join(in.closeErr, f.file.Close())
		}
		in.closeErr = errors.Join(in.closeErr, f.parent.Close())
		clear(f.raw)
	}
	in.files = nil
	return in.closeErr
}
