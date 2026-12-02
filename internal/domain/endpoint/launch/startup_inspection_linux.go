package launch

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/generation"
	"github.com/dianabuilds/ardents-network/internal/host/process"
	"github.com/dianabuilds/ardents-network/internal/host/systemd"
)

// startupInspection owns independent service-account observations. It retains
// the original caller, process and sealed snapshot until physical close.
type startupInspection struct {
	ctx        context.Context
	root       *os.Root
	identity   os.FileInfo
	files      *installedFiles
	checked    inspectedGeneration
	snapshot   *generation.Snapshot
	invocation *process.Invocation
	id         [16]byte
}

// ReadStartupPlans verifies the installed generation and the running service once
// at startup. Inspection handles are released before returning either plan.
func ReadStartupPlans(ctx context.Context, directory string) (headless, source []byte, result error) {
	if err := observeStartupPlatform(ctx); err != nil {
		return nil, nil, err
	}
	if !canonicalPath(directory) || directory == "/" {
		return nil, nil, ErrInput
	}
	ancestors, err := rootDirectoryAncestors(filepath.Dir(directory))
	if err != nil {
		return nil, nil, err
	}
	info, err := os.Lstat(directory)
	if err != nil || info == nil {
		return nil, nil, errors.Join(ErrBinding, err)
	}
	native, ok := info.Sys().(*syscall.Stat_t)
	if !ok || native.Uid != 0 || native.Gid == 0 || native.Gid != uint32(os.Getegid()) || info.Mode() != os.ModeDir|0750 {
		return nil, nil, ErrBinding
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, nil, err
	}
	ancestors[directory] = info
	s := &startupInspection{ctx: ctx, root: root, identity: info, files: &installedFiles{
		directory: directory, gid: native.Gid, files: make(map[string]fileObservation),
		directories: ancestors, mutableDirectories: make(map[string]os.FileInfo),
	}}
	defer func() {
		result = errors.Join(result, s.close(), ctx.Err())
		if result != nil {
			headless, source = nil, nil
		}
	}()
	s.checked, s.snapshot, err = openSelectedGeneration(ctx, s.files)
	if err != nil || s.checked.binding.UID != uint32(os.Geteuid()) || s.checked.binding.GID != native.Gid {
		return nil, nil, errors.Join(ErrBinding, err)
	}
	if err := s.files.observeAccountAndRoots(s.checked); err != nil {
		return nil, nil, err
	}
	if err := s.files.inspectFixedResources(ctx, s.checked); err != nil {
		return nil, nil, err
	}
	program, err := os.Lstat(filepath.Join(directory, "generations", s.checked.selected.GenerationDigest, "ardents-linux-amd64"))
	if err != nil || !s.snapshot.Matches("ardents-linux-amd64", program) {
		return nil, nil, errors.Join(ErrBinding, err)
	}
	invocation, err := hex.DecodeString(os.Getenv("INVOCATION_ID"))
	if err != nil || len(invocation) != len(s.id) || hex.EncodeToString(invocation) != os.Getenv("INVOCATION_ID") {
		return nil, nil, ErrBinding
	}
	copy(s.id[:], invocation)
	s.invocation, err = process.RetainSelf(ctx, process.Expected{
		PID: uint32(os.Getpid()), UID: s.checked.binding.UID, GID: s.checked.binding.GID,
		Invocation: s.id, InstallationRoot: directory, Generation: s.checked.selected.GenerationDigest,
		ProgramIdentity: program,
	})
	if err != nil {
		return nil, nil, err
	}
	if err := s.observe(); err != nil {
		return nil, nil, err
	}
	return s.checked.files["headless.json"], s.checked.files["source.json"], nil
}

func (s *startupInspection) observe() error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	current, err := s.root.Stat(".")
	if err != nil || !sameObservedDirectory(s.identity, current) {
		return errors.Join(ErrBinding, err)
	}
	if err := s.files.observe(s.ctx); err != nil {
		return err
	}
	if err := s.snapshot.Observe(); err != nil {
		return err
	}
	if err := s.files.observeAccountAndRoots(s.checked); err != nil {
		return err
	}
	if err := s.invocation.Observe(s.ctx); err != nil {
		return err
	}
	if err := s.observeManager(); err != nil {
		return err
	}
	if err := s.invocation.Observe(s.ctx); err != nil {
		return err
	}
	if err := s.snapshot.Observe(); err != nil {
		return err
	}
	if err := s.files.observe(s.ctx); err != nil {
		return err
	}
	if err := s.files.observeAccountAndRoots(s.checked); err != nil {
		return err
	}
	return s.ctx.Err()
}

func (s *startupInspection) observeManager() error {
	observation, err := systemd.ObserveStartup(s.ctx)
	if err != nil {
		return err
	}
	checkProgram, manifest, pin, err := platformCheckBinding(observation.EndpointService)
	if err != nil {
		return err
	}
	if err := verifyPlatformRunningEndpointProperties(observation.Version, observation.EndpointUnit, observation.EndpointService, s.checked.request, s.checked.selected.GenerationDigest, uint32(os.Getpid()), s.id, checkProgram, manifest, pin); err != nil {
		return err
	}
	if err := verifyBoundActivationSocket(observation.ReaderUnit, observation.ReaderSocket, "reader"); err != nil {
		return err
	}
	if err := verifyBoundActivationSocket(observation.PublisherUnit, observation.PublisherSocket, "publisher"); err != nil {
		return err
	}
	return s.ctx.Err()
}

func (s *startupInspection) close() error {
	var result error
	if s.invocation != nil {
		result = s.invocation.Close()
	}
	if s.snapshot != nil {
		result = errors.Join(result, s.snapshot.Close())
	}
	return errors.Join(result, s.root.Close())
}
