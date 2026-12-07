package publisher

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/execution"
	executionruntime "github.com/dianabuilds/ardents-network/internal/domain/execution/runtime"
	"github.com/dianabuilds/ardents-network/internal/domain/publication"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/durable"
	"github.com/dianabuilds/ardents-network/internal/domain/publication/instance"
)

func TestSnapshotStorageReservesBeforeReceiveAndReleasesOnAbort(t *testing.T) {
	owner, storage := newSnapshotPublisher(t)
	principal := owner.principal
	owner.principal = [32]byte{3}
	refusedReceive := func(context.Context, io.Writer) error {
		t.Error("refused reservation called receive")
		return nil
	}
	if err := owner.StageSnapshot(t.Context(), storage, 2, refusedReceive); err == nil || storage.busy.Load() {
		t.Fatalf("foreign Principal reserved storage: %v", err)
	}
	owner.principal = principal
	if err := owner.StageSnapshot(t.Context(), storage, 3, refusedReceive); !errors.Is(err, errSnapshotStage) {
		t.Fatalf("over-quota staging = %v", err)
	}
	if err := owner.StageSnapshot(t.Context(), storage, 2, refusedReceive); !errors.Is(err, instance.ErrPending) || storage.busy.Load() || SnapshotFailureStage(err) != "publication-instance-response-pending" {
		t.Fatal("pending Instance reached staging or lost its refusal cause", err)
	}
	acceptSnapshotInstance(t, owner.plan)

	aborted := errors.New("client aborted after sending input")
	err := owner.StageSnapshot(t.Context(), storage, 2, func(_ context.Context, output io.Writer) error {
		if err := owner.StageSnapshot(t.Context(), storage, 1, refusedReceive); !errors.Is(err, errSnapshotStage) {
			t.Errorf("overlapping reservation = %v", err)
		}
		if _, err := output.Write([]byte{0x00, 0xff}); err != nil {
			return err
		}
		return aborted
	})
	if !errors.Is(err, aborted) {
		t.Fatalf("staging after abort = %v", err)
	}
	if err := owner.StageSnapshot(t.Context(), storage, 2, func(context.Context, io.Writer) error { return aborted }); !errors.Is(err, aborted) {
		t.Fatalf("reservation was not reusable after joined abort: %v", err)
	}
	if err := owner.StageSnapshot(t.Context(), storage, 2, func(_ context.Context, output io.Writer) error {
		_, err := output.Write([]byte{0x00, 0xff})
		return err
	}); err == nil {
		t.Fatal("unqualified Publisher accepted a confirmed snapshot")
	}
	if err := owner.StageSnapshot(t.Context(), storage, 2, func(context.Context, io.Writer) error { return aborted }); !errors.Is(err, aborted) {
		t.Fatalf("failed Publisher handoff retained the reservation: %v", err)
	}

	private, err := instance.Open(t.Context(), owner.plan.InstanceRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer private.Close()
	credential, err := private.Credential(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	value := credential.Delegation()
	history, err := durable.Open(t.Context(), durable.Config{Root: owner.plan.Root, Network: value.Network, Target: value.Target})
	if err != nil {
		t.Fatal(err)
	}
	binding, err := private.Bind(t.Context(), history)
	if err != nil {
		t.Fatal(errors.Join(err, history.Close()))
	}
	if err := errors.Join(binding.Consume(t.Context()), private.Close(), history.Close()); err != nil {
		t.Fatal(err)
	}
	if err := owner.StageSnapshot(t.Context(), storage, 2, refusedReceive); !errors.Is(err, instance.ErrSuccessorRequired) || storage.busy.Load() || SnapshotFailureStage(err) != "publication-instance-successor-required" {
		t.Fatal("consumed Instance reached staging or lost its refusal cause", err)
	}
}

func TestStageSnapshotReconcilesSpentAcceptedInstanceBeforeReceive(t *testing.T) {
	owner, storage := newSnapshotPublisher(t)
	credential := acceptSnapshotInstance(t, owner.plan)
	value := credential.Delegation()
	config := durable.Config{Root: owner.plan.Root, Network: value.Network, Target: value.Target}
	history, err := durable.Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	generation, err := history.Reserve(t.Context(), credential)
	if err != nil {
		t.Fatal(errors.Join(err, history.Close()))
	}
	// Stop after the durable write, before Binding.Consume persists redaction.
	if err := errors.Join(generation.Advance(t.Context()), generation.Close(), history.Close()); err != nil {
		t.Fatal(err)
	}

	err = owner.StageSnapshot(t.Context(), storage, 2, func(context.Context, io.Writer) error {
		t.Error("spent generation reached file receive")
		return errors.New("unexpected file receive")
	})
	if !errors.Is(err, instance.ErrSuccessorRequired) || SnapshotFailureStage(err) != "publication-instance-successor-required" {
		t.Fatalf("staging spent generation = %v", err)
	}
	if storage.busy.Load() || owner.staging != nil {
		t.Fatal("refused publication retained snapshot staging")
	}
	private, err := instance.Open(t.Context(), owner.plan.InstanceRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer private.Close()
	if _, err := private.Credential(t.Context()); !errors.Is(err, instance.ErrSuccessorRequired) {
		t.Fatalf("reopened Instance after reconciliation = %v", err)
	}
	if floor, err := durable.PrepareRoot(t.Context(), config); err != nil || floor != value.Generation {
		t.Fatalf("reopened publication floor = %d, %v", floor, err)
	}
}

func TestSnapshotStorageReusesSlotAfterIncompleteStage(t *testing.T) {
	owner, storage := newSnapshotPublisher(t)
	acceptSnapshotInstance(t, owner.plan)

	err := owner.StageSnapshot(t.Context(), storage, 2, func(_ context.Context, output io.Writer) error {
		_, err := output.Write([]byte{0x01})
		return err
	})
	if !errors.Is(err, errSnapshotStage) {
		t.Fatalf("incomplete stage = %v, want snapshot refusal", err)
	}

	reachedReceive := errors.New("second receive reached")
	err = owner.StageSnapshot(t.Context(), storage, 2, func(context.Context, io.Writer) error { return reachedReceive })
	if !errors.Is(err, reachedReceive) {
		t.Fatalf("staging slot not reusable after joined refusal: %v", err)
	}
}

func TestStageSnapshotReportsOriginalStageCloseFailure(t *testing.T) {
	owner, storage := newSnapshotPublisher(t)
	acceptSnapshotInstance(t, owner.plan)
	logical := errors.New("receive refused the provisional snapshot")
	root, err := os.Readlink(filepath.Join("/proc/self/fd", strconv.FormatUint(uint64(storage.root.Descriptor().Fd()), 10)))
	if err != nil {
		t.Fatal(err)
	}

	// Invalidate only the real stage writer immediately before StageSnapshot
	// closes it. The private directory identifies this test's anonymous inode.
	err = owner.StageSnapshot(t.Context(), storage, 2, func(_ context.Context, stage io.Writer) error {
		if _, err := io.WriteString(stage, "ab"); err != nil {
			t.Fatal(err)
		}
		if !storage.busy.Load() {
			t.Fatal("original staging slot was not reserved")
		}
		staged := snapshotDescriptors(t, root)
		if len(staged) != 1 {
			t.Fatalf("staging descriptors = %v, want exactly one writer", staged)
		}
		path := filepath.Join("/proc/self/fd", staged[0])
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 0 {
			t.Fatalf("stage descriptor does not own an anonymous regular file: %v", info)
		}
		if body, err := os.ReadFile(path); err != nil || string(body) != "ab" {
			t.Fatalf("original staging bytes = %q, %v", body, err)
		}
		fd, err := strconv.Atoi(staged[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Close(fd); err != nil {
			t.Fatal(err)
		}
		return logical
	})
	var original interface{ JoinedSnapshotCleanup() error }
	if !errors.Is(err, logical) || !errors.Is(err, syscall.EBADF) || !errors.As(err, &original) {
		t.Fatalf("StageSnapshot = %v, want logical refusal and typed stage close failure", err)
	}
	cleanup := original.JoinedSnapshotCleanup()
	var physical *os.PathError
	if !errors.As(cleanup, &physical) || physical.Op != "close" || physical.Path != "private snapshot stage" || physical.Err != syscall.EBADF || errors.Is(cleanup, logical) {
		t.Fatalf("joined staging failure = %v, want original writer close error", cleanup)
	}
	if staged := snapshotDescriptors(t, root); len(staged) != 0 || owner.active != nil || owner.staging != nil || !storage.busy.Load() {
		t.Fatal("failed physical close changed publication or staging ownership", staged, storage.busy.Load())
	}
	if err := owner.StageSnapshot(t.Context(), storage, 2, func(context.Context, io.Writer) error {
		t.Fatal("snapshot reused the slot after failed physical cleanup")
		return nil
	}); !errors.Is(err, errSnapshotStage) {
		t.Fatal("later snapshot did not refuse the retained slot", err)
	}
}

func snapshotDescriptors(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if err == nil && filepath.Dir(target) == root {
			found = append(found, entry.Name())
		}
	}
	return found
}

func newSnapshotPublisher(t *testing.T) (*Publisher, *SnapshotStorage) {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	storage, err := OpenSnapshotStorage(t.Context(), root, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { storage.Close() })
	principal := [32]byte{2}
	local, err := executionruntime.New(execution.Config{ID: [32]byte{1}, Grants: []execution.Grant{{Principal: principal, Surface: execution.Administration}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { local.Close() })
	owner := &Publisher{ctx: t.Context(), check: func() error { return nil }, local: local, principal: principal}
	owner.plan = Plan{InstanceRoot: filepath.Join(t.TempDir(), "instance"), Root: filepath.Join(t.TempDir(), "publication")}
	before := time.Now().UTC().Truncate(time.Second)
	private, err := instance.Initialize(t.Context(), instance.Config{Root: owner.plan.InstanceRoot, NetworkID: [32]byte{4}, NotBefore: before, NotAfter: before.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := private.Close(); err != nil {
		t.Fatal(err)
	}
	return owner, storage
}

func acceptSnapshotInstance(t *testing.T, plan Plan) publication.Credential {
	t.Helper()
	private, err := instance.Open(t.Context(), plan.InstanceRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer private.Close()
	raw, err := private.Request(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request, err := publication.ParseServiceRequest(raw)
	if err != nil {
		t.Fatal(err)
	}
	public, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(signer)
	transcript, err := publication.ServiceCredentialTranscript(request, [32]byte(public), 1)
	if err != nil {
		t.Fatal(err)
	}
	response, err := publication.BuildServiceResponse(raw, append(transcript, ed25519.Sign(signer, transcript)...))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := private.Accept(t.Context(), response); err != nil {
		t.Fatal(err)
	}
	credential, err := private.Credential(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := private.Close(); err != nil {
		t.Fatal(err)
	}
	return credential
}

func TestWithdrawJoinsOriginalSnapshotReceive(t *testing.T) {
	for _, tc := range []struct {
		name           string
		failClose      bool
		cancelWithdraw bool
	}{
		{name: "clean"},
		{name: "cleanup-error", failClose: true},
		{name: "clean-after-cancellation", cancelWithdraw: true},
		{name: "cleanup-error-after-cancellation", failClose: true, cancelWithdraw: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner, storage := newSnapshotPublisher(t)
			acceptSnapshotInstance(t, owner.plan)
			entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			releaseCleanup := sync.OnceFunc(func() { close(release) })
			defer releaseCleanup()
			staged, withdrawn := make(chan error, 1), make(chan error, 1)
			input, err := os.CreateTemp(t.TempDir(), "input")
			if err != nil {
				t.Fatal(err)
			}
			if tc.failClose {
				// Original input is already closed when receive goes to release it.
				if err := input.Close(); err != nil {
					t.Fatal(err)
				}
			}
			go func() {
				staged <- owner.StageSnapshot(t.Context(), storage, 1, func(ctx context.Context, sink io.Writer) error {
					close(entered)
					<-ctx.Done()
					close(canceled)
					<-release
					return errors.Join(ctx.Err(), input.Close())
				})
			}()
			select {
			case <-entered:
			case err := <-staged:
				t.Fatal("staging did not reach receive", err)
			}
			caller, cancel := context.WithCancel(t.Context())
			defer cancel()
			go func() { withdrawn <- owner.Withdraw(caller) }()
			select {
			case <-canceled:
			case err := <-withdrawn:
				t.Fatal("withdraw did not cancel receive", err)
			}
			if tc.cancelWithdraw {
				cancel()
			}
			if !storage.busy.Load() {
				t.Error("quota returned before receive joined")
			}
			select {
			case err := <-withdrawn:
				t.Fatal("withdraw preceded cleanup", err)
			default:
			}
			releaseCleanup()
			original, result := <-staged, <-withdrawn
			if tc.cancelWithdraw && !errors.Is(result, context.Canceled) {
				t.Fatal("withdraw lost caller cancellation", result)
			}
			if !errors.Is(original, context.Canceled) || errors.Is(original, os.ErrClosed) != tc.failClose {
				t.Fatal("staging result after physical join", original)
			}
			wantFailure := tc.failClose || tc.cancelWithdraw
			if (result != nil) != wantFailure || errors.Is(result, os.ErrClosed) != tc.failClose || storage.busy.Load() {
				t.Fatal("withdrawal result or storage reservation after physical join", result, storage.busy.Load())
			}
		})
	}
}

type snapshotWithdrawal struct {
	Control
	entered chan struct{}
	release <-chan struct{}
}

func (fixture snapshotWithdrawal) Withdraw(context.Context) error {
	close(fixture.entered)
	<-fixture.release
	return nil
}

func TestPublisherCloseRetainsWithdrawnSnapshotCleanup(t *testing.T) {
	for _, test := range []struct {
		name       string
		failClose  bool
		concurrent bool
	}{
		{name: "subsequent failure", failClose: true},
		{name: "concurrent failure", failClose: true, concurrent: true},
		{name: "subsequent success"},
		{name: "concurrent success", concurrent: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			file, err := os.CreateTemp(t.TempDir(), "snapshot")
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if test.failClose {
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
			}
			synctest.Test(t, func(t *testing.T) {
				owner, storage := newSnapshotPublisher(t)
				owner.ctx, owner.cancel = context.WithCancel(t.Context())
				storage.busy.Store(true)
				var releases int
				entered, release := make(chan struct{}), make(chan struct{})
				join := sync.OnceFunc(func() { close(release) })
				defer join()
				original := &published{
					cancel: func() {},
					handle: Publication{owner: snapshotWithdrawal{entered: entered, release: release}},
					snapshot: &snapshotSource{file: file, release: func() {
						releases++
						storage.busy.Store(false)
					}},
				}
				owner.active = original
				withdrawn := make(chan error, 1)
				go func() { withdrawn <- owner.Withdraw(t.Context()) }()
				<-entered
				owner.mu.Lock()
				active := owner.active
				owner.mu.Unlock()
				if active != nil || !storage.busy.Load() {
					t.Fatal("Withdraw failed to remove the Publication and retain its storage slot")
				}
				closed := make(chan error, 1)
				if test.concurrent {
					go func() { closed <- owner.Close() }()
					<-owner.ctx.Done()
					synctest.Wait()
					select {
					case err := <-closed:
						t.Fatal("Publisher.Close returned before original physical cleanup", err)
					default:
					}
				}
				join()
				withdrawErr := <-withdrawn
				if errors.Is(withdrawErr, os.ErrClosed) != test.failClose ||
					errors.Is(withdrawErr, context.Canceled) != test.concurrent ||
					(withdrawErr != nil) != (test.failClose || test.concurrent) {
					t.Errorf("Withdraw = %v, want file cause %t and cancellation %t", withdrawErr, test.failClose, test.concurrent)
				}

				var first error
				if test.concurrent {
					first = <-closed
				} else {
					first = owner.Close()
				}
				if repeated := owner.Close(); repeated != first {
					t.Errorf("Close replaced its retained result: %v then %v", first, repeated)
				}
				if errors.Is(first, os.ErrClosed) != test.failClose || (first != nil) != test.failClose {
					t.Errorf("Publisher.Close = %v, want file cause %t", first, test.failClose)
				}
				wantReleases := 1
				if test.failClose {
					wantReleases = 0
				}
				if storage.busy.Load() != test.failClose || releases != wantReleases {
					t.Errorf("storage busy = %t, release count = %d", storage.busy.Load(), releases)
				}
				if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
					t.Errorf("original snapshot file still accessible after join: %v", err)
				}
			})
		})
	}
}
