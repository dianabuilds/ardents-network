//go:build linux

package artifacts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/host/pathsyntax"
)

// PlatformInputs retains native observations for one stopped or pre-start
// configuration operation. The caller owns the lifetime and must close it.
type PlatformInputs struct {
	inputs      []*ProtectedInput
	directories []*DirectoryChain
	resources   []*platformInputFile
}

type platformInputFile struct {
	parent           *DirectoryChain
	file             *os.File
	info             os.FileInfo
	raw              []byte
	nodeKeyAccount   string
	nodeUID, nodeGID uint32
	nodeKeyBootstrap bool
}

// ReadRuntime pins the role's configuration input under /etc/ardents.
// Public trust inputs are root-owned. Private service material excludes other
// users and retains its original owner/inode/bytes. All ancestors are root-only
// writable, and all these paths are outside the unit's runtime write grants.
func (f *PlatformInputs) ReadRuntime(path string, maximum int64, private bool, account string) ([]byte, error) {
	input, err := f.readRuntime(path, maximum, func(mode os.FileMode, owner uint32) bool {
		if mode != mode.Perm() || mode.Perm()&0022 != 0 {
			return false
		}
		if !private {
			return owner == 0
		}
		return originalPrivateRuntimeMode(mode, owner, account)
	})
	if err != nil {
		return nil, err
	}
	return input.raw, nil
}

// originalPrivateRuntimeMode is the existing offline ownership policy shared
// with Source and Endpoint; it does not prove a non-root runtime can read.
func originalPrivateRuntimeMode(mode os.FileMode, owner uint32, account string) bool {
	if mode != mode.Perm() || mode.Perm()&0077 != 0 {
		return false
	}
	if owner == 0 {
		return true
	}
	principal, err := user.Lookup(account)
	return err == nil && principal.Uid == strconv.FormatUint(uint64(owner), 10)
}

// ReadNodeRuntimeKey pins the key under the independently admitted Node
// account. Offline preparation may also retain its original root-only
// bootstrap input; that layout never admits a Node start.
func (f *PlatformInputs) ReadNodeRuntimeKey(path string, maximum int64, account string, uid, gid uint32, allowBootstrap bool) ([]byte, error) {
	if account == "" || (uid == 0 || gid == 0) && !allowBootstrap {
		return nil, ErrInput
	}
	input, err := f.readRuntime(path, maximum, func(mode os.FileMode, owner uint32) bool {
		return allowBootstrap && originalPrivateRuntimeMode(mode, owner, account) ||
			uid != 0 && owner == uid && mode == mode.Perm() && mode.Perm()&0077 == 0 && mode.Perm()&0400 != 0 ||
			owner == 0 && mode == 0640
	})
	if err != nil {
		return nil, err
	}
	input.nodeKeyAccount, input.nodeUID, input.nodeGID = account, uid, gid
	native, ok := input.info.Sys().(*syscall.Stat_t)
	input.nodeKeyBootstrap = ok && allowBootstrap && originalPrivateRuntimeMode(input.info.Mode(), native.Uid, account)
	if allowBootstrap && !input.nodeKeyBootstrap && (uid == 0 || gid == 0) {
		principal, err := user.Lookup(account)
		if err != nil {
			return nil, ErrInput
		}
		uidValue, uidErr := strconv.ParseUint(principal.Uid, 10, 32)
		gidValue, gidErr := strconv.ParseUint(principal.Gid, 10, 32)
		if uidErr != nil || gidErr != nil || uidValue == 0 || gidValue == 0 {
			return nil, ErrInput
		}
		input.nodeUID, input.nodeGID = uint32(uidValue), uint32(gidValue)
	}
	if err := input.checkNodeKeyAccess(); err != nil {
		return nil, err
	}
	return input.raw, nil
}

func (f *PlatformInputs) readRuntime(path string, maximum int64, admit func(os.FileMode, uint32) bool) (*platformInputFile, error) {
	if !pathsyntax.LiteralPOSIXPath(path) || !strings.HasPrefix(path, "/etc/ardents/") {
		return nil, ErrInput
	}
	p, err := OpenDirectoryChain(context.Background(), filepath.Dir(path), nil)
	if err != nil {
		return nil, err
	}
	input := &platformInputFile{parent: p}
	f.resources = append(f.resources, input)
	if err := p.CheckRootAccess(); err != nil {
		return nil, err
	}
	input.file, err = p.OpenFile(filepath.Base(path))
	if err != nil {
		return nil, err
	}
	input.info, input.raw, err = ReadRetainedFile(input.file, maximum, admit, nil)
	if err != nil || input.parent.CheckRetainedFile(input.file, input.info, input.raw, nil) != nil {
		return nil, ErrInput
	}
	return input, nil
}

// Check the retained descriptors, not a re-resolved pathname. Extended POSIX
// ACLs can override mode-bit access for the service principal, so the Node
// key path refuses them rather than treating mode bits as proof of access.
func (input *platformInputFile) checkNodeKeyAccess() error {
	info, err := input.file.Stat()
	if err != nil {
		return ErrInput
	}
	native, ok := info.Sys().(*syscall.Stat_t)
	if !ok || native.Nlink != 1 {
		return ErrInput
	}
	if input.nodeKeyBootstrap {
		return nil
	}
	if input.nodeUID == 0 || input.nodeGID == 0 {
		return ErrInput
	}
	principal, err := user.Lookup(input.nodeKeyAccount)
	group, groupErr := user.LookupGroup(input.nodeKeyAccount)
	if err != nil || groupErr != nil || principal.Uid != strconv.FormatUint(uint64(input.nodeUID), 10) ||
		principal.Gid != strconv.FormatUint(uint64(input.nodeGID), 10) || group.Gid != principal.Gid {
		return ErrInput
	}
	protected := native.Uid == 0 && native.Gid == input.nodeGID && info.Mode() == 0640
	owned := native.Uid == input.nodeUID && info.Mode() == info.Mode().Perm() && info.Mode().Perm()&0077 == 0 && info.Mode().Perm()&0400 != 0
	if !protected && !owned || noExtendedACL(input.file) != nil {
		return ErrInput
	}
	for _, directory := range input.parent.directories {
		info, err := directory.file.Stat()
		if err != nil {
			return ErrInput
		}
		native, ok := info.Sys().(*syscall.Stat_t)
		if !ok || native.Uid != 0 || info.Mode()&(os.ModeSymlink|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 ||
			info.Mode().Perm()&0022 != 0 || protected && native.Gid != 0 || noExtendedACL(directory.file) != nil {
			return ErrInput
		}
		search := os.FileMode(0001)
		if native.Gid == input.nodeGID {
			search = 0010
		}
		if info.Mode().Perm()&search == 0 {
			return ErrInput
		}
	}
	return nil
}

func noExtendedACL(file *os.File) error {
	path := "/proc/self/fd/" + strconv.FormatUint(uint64(file.Fd()), 10)
	_, err := syscall.Getxattr(path, "system.posix_acl_access", nil)
	if errors.Is(err, syscall.ENODATA) || errors.Is(err, syscall.EOPNOTSUPP) {
		return nil
	}
	return ErrInput
}

func (f *PlatformInputs) RetainDirectory(path string) error {
	if !pathsyntax.LiteralPOSIXPath(path) {
		return ErrInput
	}
	p, err := OpenDirectoryChain(context.Background(), path, nil)
	if err != nil {
		return err
	}
	f.directories = append(f.directories, p)
	return p.CheckRootAccess()
}

func (f *PlatformInputs) Read(path string, maximum int64, executable bool) ([]byte, error) {
	if !pathsyntax.LiteralPOSIXPath(path) {
		return nil, ErrInput
	}
	input, err := OpenProtectedInput(context.Background(), path, maximum, false)
	if err != nil {
		return nil, err
	}
	f.inputs = append(f.inputs, input)
	if executable && input.Info().Mode().Perm() != 0555 {
		return nil, ErrInput
	}
	return input.Bytes(), nil
}

// ReadAccountFiles retains the original passwd and group files for the
// process owner to interpret.
func (f *PlatformInputs) ReadAccountFiles() ([]byte, []byte, error) {
	passwd, err := f.Read("/etc/passwd", 1<<20, false)
	if err != nil {
		return nil, nil, err
	}
	group, err := f.Read("/etc/group", 1<<20, false)
	if err != nil {
		return nil, nil, ErrInput
	}
	return passwd, group, nil
}

func (f *PlatformInputs) Check(ctx context.Context) error {
	var result error
	for _, input := range f.inputs {
		result = errors.Join(result, input.Check(ctx))
	}
	for _, p := range f.directories {
		result = errors.Join(result, p.CheckRootAccess())
	}
	for _, input := range f.resources {
		result = errors.Join(result, input.parent.CheckRootAccess(), input.parent.CheckRetainedFile(input.file, input.info, input.raw, nil))
		if input.nodeKeyAccount != "" {
			result = errors.Join(result, input.checkNodeKeyAccess())
		}
	}
	return errors.Join(result, ctx.Err())
}

func (f *PlatformInputs) Close() error {
	var result error
	for i := len(f.resources) - 1; i >= 0; i-- {
		input := f.resources[i]
		clear(input.raw)
		if input.file != nil {
			result = errors.Join(result, input.file.Close())
		}
		result = errors.Join(result, input.parent.Close())
	}
	f.resources = nil
	for i := len(f.inputs) - 1; i >= 0; i-- {
		result = errors.Join(result, f.inputs[i].Close())
	}
	f.inputs = nil
	for i := len(f.directories) - 1; i >= 0; i-- {
		result = errors.Join(result, f.directories[i].Close())
	}
	f.directories = nil
	return result
}

// CheckRunningExecutable compares the actual mapped executable identity and
// bytes with the original root-controlled enrolled artifact.
func CheckRunningExecutable(path string, wanted []byte) error {
	if !pathsyntax.LiteralPOSIXPath(path) {
		return ErrInput
	}
	self, err := os.Open("/proc/self/exe")
	if err != nil {
		return err
	}
	return checkExecutableFile(self, path, wanted)
}

func checkExecutableFile(self fs.File, path string, wanted []byte) (result error) {
	defer func() { result = errors.Join(result, self.Close()) }()
	actual, err := self.Stat()
	if err != nil {
		return err
	}
	original, err := os.Lstat(path)
	if err != nil || !os.SameFile(actual, original) || !ProtectedFileMode(original, false) {
		return ErrInput
	}
	return compareExecutable(self, wanted)
}

func compareExecutable(r io.Reader, wanted []byte) error {
	if len(wanted) > 64<<20 {
		return ErrInput
	}
	var block [32 << 10]byte
	for {
		// Include one extra byte on the final read to detect a longer file.
		n, err := r.Read(block[:min(len(block), len(wanted)+1)])
		if n > len(wanted) || !bytes.Equal(block[:n], wanted[:n]) {
			return ErrInput
		}
		wanted = wanted[n:]
		if err == io.EOF && len(wanted) == 0 {
			return nil
		}
		if err != nil {
			return ErrInput
		}
	}
}
