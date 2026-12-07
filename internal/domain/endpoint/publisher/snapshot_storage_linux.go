package publisher

import (
	"context"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/publication/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/instance"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
	"github.com/dianabuilds/ardents-network/internal/host/snapshot"
)

var errSnapshotStage = errors.New("private snapshot storage is unavailable")

// snapshotCleanupFailure carries the joined stage result through the original
// request error, independently of setup and Publication failures.
type snapshotCleanupFailure struct{ error }

func (failure snapshotCleanupFailure) Unwrap() error                { return failure.error }
func (failure snapshotCleanupFailure) JoinedSnapshotCleanup() error { return failure.error }

// SnapshotStorage retains the installed Endpoint's checked private directory.
type SnapshotStorage struct {
	root  *artifacts.DirectoryChain
	quota int64
	busy  atomic.Bool
}

// OpenSnapshotStorage borrows the original Endpoint lifetime. Close after
// Administration has stopped accepting work and joined its requests.
func OpenSnapshotStorage(ctx context.Context, path string, quota int64) (*SnapshotStorage, error) {
	if ctx == nil || quota <= 0 || path == "/" {
		return nil, errSnapshotStage
	}
	uid := uint32(os.Geteuid())
	root, err := artifacts.OpenDirectoryChain(ctx, path, &uid)
	if err != nil {
		return nil, err
	}
	info, err := root.Descriptor().Stat()
	if err != nil {
		return nil, errors.Join(err, root.Close())
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uid || info.Mode().Perm() != 0o700 {
		return nil, errors.Join(errSnapshotStage, root.Close())
	}
	return &SnapshotStorage{root: root, quota: quota}, nil
}

func (storage *SnapshotStorage) Close() error { return storage.root.Close() }

// StageSnapshot reserves the declared size before opening the provisional
// input. A committed Publication owns the reservation through worker and
// stream retirement. An aborted receive releases it after cleanup.
func (owner *Publisher) StageSnapshot(ctx context.Context, storage *SnapshotStorage, size int64, receive func(context.Context, io.Writer) error) (result error) {
	if owner == nil || owner.check == nil || ctx == nil || storage == nil || receive == nil || size < 0 || size > storage.quota {
		return errSnapshotStage
	}
	if err := errors.Join(ctx.Err(), owner.ctx.Err(), owner.check()); err != nil {
		return err
	}
	request, err := owner.local.AdmitAdministration(ctx, owner.principal)
	if err != nil {
		return err
	}
	setup := newPublicationSetup(request.Context())
	ctx = setup.ctx
	defer setup.cancel(context.Canceled)
	var staging *publicationSetup
	defer func() {
		result = withSetupCleanup(result, request.Close())
		if staging != nil {
			owner.mu.Lock()
			owner.staging = nil
			staging.finish(result)
			owner.mu.Unlock()
			owner.flights.Done()
		}
	}()
	stopOwner := context.AfterFunc(owner.ctx, func() { setup.cancel(context.Canceled) })
	defer stopOwner()
	if err := errors.Join(request.Check(), ctx.Err()); err != nil {
		return err
	}
	owner.mu.Lock()
	if owner.closed || owner.busy || owner.withdrawing || owner.active != nil || owner.staging != nil {
		owner.mu.Unlock()
		return errSnapshotStage
	}
	staging = setup
	owner.staging = staging
	owner.flights.Add(1)
	owner.mu.Unlock()
	if !storage.busy.CompareAndSwap(false, true) {
		return errSnapshotStage
	}
	var cleanupErr error
	handedOff := false
	defer func() {
		if !handedOff && cleanupErr == nil {
			storage.busy.Store(false)
		}
		result = withSetupCleanup(result, cleanupErr)
	}()
	if err := storage.root.CheckOriginalAccess(); err != nil {
		return setupFailure{errSnapshotStage, err}
	}
	private, err := instance.Open(ctx, owner.plan.InstanceRoot)
	if err != nil {
		return setupFailure{errPublicationInstance, err}
	}
	defer func() { result = withSetupCleanup(result, private.Close()) }()
	credential, err := private.Credential(ctx)
	if err != nil {
		return setupFailure{errPublicationInstance, err}
	}
	value := credential.Delegation()
	now := time.Now()
	if now.Before(value.NotBefore) || !now.Before(value.NotAfter) {
		return errPublicationInstance
	}
	history, err := durable.Open(ctx, durable.Config{Root: owner.plan.Root, Target: value.Target, Network: value.Network})
	if err != nil {
		return setupFailure{errPublicationInstance, err}
	}
	if err := withSetupCleanup(private.CheckGeneration(ctx, history), history.Close()); err != nil {
		return setupFailure{errPublicationInstance, err}
	}
	if err := errors.Join(ctx.Err(), request.Check()); err != nil {
		return err
	}
	stage, err := snapshot.OpenStage(storage.root.Descriptor(), size)
	if err != nil {
		return setupFailure{errSnapshotStage, err}
	}
	defer func() {
		if err := stage.Close(); err != nil {
			cleanupErr = snapshotCleanupFailure{err}
		}
	}()
	if err := receive(ctx, stage); err != nil {
		return err
	}
	if err := errors.Join(ctx.Err(), request.Check(), storage.root.CheckOriginalAccess()); err != nil {
		return err
	}
	source, err := stage.Finish()
	if err != nil {
		return setupFailure{errSnapshotStage, err}
	}
	// publish consumes the finished source even when handoff fails.
	handedOff = true
	owned := &snapshotSource{file: source, size: size, staging: staging, release: func() { storage.busy.Store(false) }}
	prepared := private
	private = nil
	return owner.publish(ctx, nil, owned, prepared)
}

// SnapshotFailureStage projects only bounded local diagnostic categories.
func SnapshotFailureStage(err error) string {
	switch {
	case errors.Is(err, instance.ErrSuccessorRequired):
		return "publication-instance-successor-required"
	case errors.Is(err, instance.ErrPending):
		return "publication-instance-response-pending"
	case errors.Is(err, errPublicationInstance):
		return "publication-instance"
	case errors.Is(err, errSnapshotStage):
		return "publication-snapshot-storage"
	case errors.Is(err, errPublicationAcknowledgement):
		return "publication-acknowledgement"
	default:
		return "publication-setup"
	}
}
