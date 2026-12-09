//go:build linux

package endpoint

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/stock"
	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

// This exact result denotes an absent response under the still-linked private
// parent. Other missing paths and cleanup errors must never become retries.
var errPermissionResponsePending = errors.New("permission response is not yet present")

type permissionParent struct {
	path string
	root *os.Root
	info os.FileInfo
}

func openPermissionParent(path string) (*permissionParent, error) {
	if !pathsyntax.IsCleanAbsolute(path) {
		return nil, errors.New("invalid permission path")
	}
	parent := filepath.Dir(path)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent {
		return nil, errors.Join(errors.New("permission parent unavailable"), err)
	}
	before, err := os.Lstat(parent)
	if err != nil || !ownsPrivatePermissionPath(before, true) {
		return nil, errors.Join(errors.New("permission parent unavailable"), err)
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	p := &permissionParent{path: parent, root: root, info: before}
	if err := p.current(); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	return p, nil
}

func (p *permissionParent) current() error {
	resolved, resolveErr := filepath.EvalSymlinks(p.path)
	opened, a := p.root.Stat(".")
	linked, b := os.Lstat(p.path)
	if resolveErr != nil || resolved != p.path || a != nil || b != nil || !os.SameFile(p.info, opened) || !os.SameFile(p.info, linked) || !ownsPrivatePermissionPath(linked, true) {
		return errors.Join(errors.New("permission parent changed"), resolveErr, a, b)
	}
	return nil
}

// publishPermissionRequest publishes once or resynchronizes an exact retry. A partial or foreign request
// is retained as a refusal; it is never replaced with a new holder's request.
func publishPermissionRequestAnchored(path string, raw []byte, check func() error, parent *permissionParent) (err error) {
	if check == nil || len(raw) == 0 || len(raw) > 4096 || !pathsyntax.IsCleanAbsolute(path) {
		return errors.New("invalid installed permission handover")
	}
	if err := check(); err != nil {
		return err
	}
	if parent == nil {
		parent, err = openPermissionParent(path)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, parent.root.Close()) }()
	}
	if parent.path != filepath.Dir(path) {
		return errors.New("invalid installed permission handover")
	}
	root := parent.root
	current := func() error {
		if err := check(); err != nil {
			return err
		}
		return parent.current()
	}
	if err := current(); err != nil {
		return err
	}
	name := filepath.Base(path)
	file, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	fresh := err == nil
	if !fresh {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		before, err := root.Lstat(name)
		if err != nil || !ownsPrivatePermissionPath(before, false) || before.Size() != int64(len(raw)) {
			return errors.Join(errors.New("permission request changed"), err)
		}
		file, err = root.OpenFile(name, os.O_RDWR|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		opened, err := file.Stat()
		if err != nil || !os.SameFile(before, opened) || !ownsPrivatePermissionPath(opened, false) {
			return errors.Join(errors.New("permission request changed"), err, file.Close())
		}
		retained, err := io.ReadAll(io.LimitReader(file, int64(len(raw))+1))
		if err != nil || !bytes.Equal(retained, raw) {
			return errors.Join(errors.New("permission request differs"), err, file.Close())
		}
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err := current(); err != nil {
		return err
	}
	if fresh {
		count, err := file.Write(raw)
		if err != nil {
			return err
		}
		if count != len(raw) {
			return io.ErrShortWrite
		}
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	retained, err := io.ReadAll(io.LimitReader(file, int64(len(raw))+1))
	if err != nil || !bytes.Equal(retained, raw) {
		return errors.Join(errors.New("permission request changed during durability"), err)
	}
	opened, a := file.Stat()
	linked, b := root.Lstat(name)
	if a != nil || b != nil || !os.SameFile(opened, linked) || !ownsPrivatePermissionPath(linked, false) || linked.Size() != int64(len(raw)) {
		return errors.Join(errors.New("permission request changed"), a, b)
	}
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	if err := errors.Join(directory.Sync(), directory.Close()); err != nil {
		return err
	}
	return current()
}

// retirePermissionHandover removes a prior invocation's permission handover so a
// fresh platform-led invocation can publish its own fresh holder request. The
// volatile holder is erased at shutdown, so a restart requires a fresh holder and a
// fresh external authority approval, never a revival of the preceding allocation.
// Retirement removes only endpoint-owned regular handover files under the original
// private parent, response before request so a stale grant can never pair with a
// fresh request. A foreign, partial or substituted handover is retained as a
// refusal and never removed. Retirement grants no authority: the external permission
// authority must still sign the fresh request, and the durable presentation journal
// retains every prior spend. The within-invocation publish rule
// (publishPermissionRequest) is unchanged; this is a distinct bootstrap-phase
// lifecycle step, and at bootstrap any existing handover necessarily belongs to a
// prior invocation because this process has not published yet.
func retirePermissionHandover(requestPath, responsePath string, check func() error) (err error) {
	if check == nil || !pathsyntax.IsCleanAbsolute(requestPath) ||
		!pathsyntax.IsCleanAbsolute(responsePath) {
		return errors.New("invalid installed permission handover")
	}
	parent := filepath.Dir(requestPath)
	if filepath.Dir(responsePath) != parent {
		return errors.New("invalid installed permission handover")
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent {
		return errors.Join(errors.New("permission parent unavailable"), err)
	}
	before, err := os.Lstat(parent)
	if err != nil || !ownsPrivatePermissionPath(before, true) {
		return errors.Join(errors.New("permission parent unavailable"), err)
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	current := func() error {
		if err := check(); err != nil {
			return err
		}
		opened, a := root.Stat(".")
		linked, b := os.Lstat(parent)
		if a != nil || b != nil || !os.SameFile(before, opened) || !os.SameFile(before, linked) || !ownsPrivatePermissionPath(linked, true) {
			return errors.Join(errors.New("permission parent changed"), a, b)
		}
		return nil
	}
	if err := current(); err != nil {
		return err
	}
	for _, name := range []string{filepath.Base(responsePath), filepath.Base(requestPath)} {
		linked, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !ownsPrivatePermissionPath(linked, false) {
			return errors.Join(errors.New("permission handover changed"), err)
		}
		if err := root.Remove(name); err != nil {
			return errors.Join(errors.New("permission handover retirement failed"), err)
		}
		if err := current(); err != nil {
			return err
		}
	}
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	if err := errors.Join(directory.Sync(), directory.Close()); err != nil {
		return err
	}
	return current()
}

func readPermissionResponseAnchored(path string, parent *permissionParent) (raw []byte, err error) {
	if !pathsyntax.IsCleanAbsolute(path) {
		return nil, errors.New("invalid permission response path")
	}
	owned := parent == nil
	if owned {
		parent, err = openPermissionParent(path)
		if err != nil {
			return nil, err
		}
	}
	defer func() {
		if owned {
			if closeErr := parent.root.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
		if err != nil {
			clear(raw)
			raw = nil
		}
	}()
	if parent.path != filepath.Dir(path) {
		return nil, errors.New("invalid permission response path")
	}
	if err := parent.current(); err != nil {
		return nil, err
	}
	root := parent.root
	name := filepath.Base(path)
	linked, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		if err := parent.current(); err != nil {
			return nil, err
		}
		return nil, errPermissionResponsePending
	}
	if err != nil {
		return nil, err
	}
	if !ownsPrivatePermissionPath(linked, false) || linked.Size() != admission.PermissionSize {
		return nil, errors.New("permission response unavailable")
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(linked, opened) || !ownsPrivatePermissionPath(opened, false) {
		return nil, errors.Join(errors.New("permission response changed"), err)
	}
	raw, err = io.ReadAll(io.LimitReader(file, admission.PermissionSize+1))
	if err != nil || len(raw) != admission.PermissionSize {
		return nil, errors.Join(errors.New("permission response incomplete"), err)
	}
	after, a := root.Lstat(name)
	parentErr := parent.current()
	if a != nil || parentErr != nil || !os.SameFile(opened, after) || !ownsPrivatePermissionPath(after, false) {
		return nil, errors.Join(errors.New("permission handover changed"), a, parentErr)
	}
	return raw, nil
}

func ownsPrivatePermissionPath(info os.FileInfo, directory bool) bool {
	if info == nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	if directory {
		return info.Mode() == os.ModeDir|0700
	}
	return info.Mode() == 0600 && stat.Nlink == 1
}

// awaitPermissionResponse reads the original response and asks Stock to admit it for
// the exact request digest. The participant checks preparation and Network authority around that handoff.
func awaitPermissionResponseAnchored(ctx context.Context, path string, digest [32]byte, deadline time.Time, holder *stock.Owner, check func() error, parent *permissionParent) (result error) {
	if parent == nil {
		var err error
		parent, err = openPermissionParent(path)
		if err != nil {
			return err
		}
		defer func() {
			if closeErr := parent.root.Close(); closeErr != nil {
				result = errors.Join(result, closeErr)
			}
		}()
	}
	bounded, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := bounded.Err(); err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		raw, err := readPermissionResponseAnchored(path, parent)
		if err == nil {
			if err := errors.Join(bounded.Err(), check(), parent.current()); err != nil {
				clear(raw)
				return err
			}
			err = holder.Import(digest, raw)
			clear(raw)
			return errors.Join(err, check(), parent.current())
		}
		if err != errPermissionResponsePending {
			return err
		}
		select {
		case <-bounded.Done():
			return bounded.Err()
		case <-tick.C:
		}
	}
}
