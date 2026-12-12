//go:build linux

package authorization

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
)

// Observation is supplied by the original State owner for the selected
// authorization duty. Compare it before and after native effects.
type Observation struct {
	Scope   admission.PermissionSignerScope
	At, End time.Time
}

type Store struct {
	mu              sync.Mutex
	directory       *artifacts.DirectoryChain
	journalParent   *artifacts.DirectoryChain
	root            *os.Root
	lease           *os.File
	seed, scopeFile *artifacts.ProtectedInput
	scope           admission.PermissionSignerScope
	scopeDigest     [32]byte
	registrations   [2][32]byte
	runtimeInputs   *artifacts.PlatformInputs
	signingSeed     []byte
	ownerUID        uint32
	bound           checkpoint
	current         journal
	failure         error
	closed          bool
	denied          bool
}

func snapshotName(revision uint64) string { return fmt.Sprintf("snapshot-%d", revision%2) }

func Open(ctx context.Context, path string, scope admission.PermissionSignerScope) (_ *Store, result error) {
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errRequest
	}
	s := &Store{scope: scope}
	defer func() {
		if result != nil {
			result = errors.Join(result, s.Close())
		}
	}()
	var err error
	s.scopeFile, err = artifacts.OpenProtectedInput(ctx, filepath.Join(path, "delegation-request.bin"), 512, false)
	if err != nil {
		return nil, err
	}
	expected, err := scope.Encode()
	if err != nil || !bytes.Equal(s.scopeFile.Bytes(), expected) {
		return nil, errConflict
	}
	s.scopeDigest = sha256.Sum256(expected)
	s.seed, err = artifacts.OpenProtectedInput(ctx, filepath.Join(path, "permission-signer.seed"), ed25519.SeedSize, true)
	if err != nil {
		return nil, err
	}
	if len(s.seed.Bytes()) != ed25519.SeedSize {
		return nil, errConflict
	}
	key := ed25519.NewKeyFromSeed(s.seed.Bytes())
	match := [32]byte(key[ed25519.SeedSize:]) == scope.Signer
	clear(key)
	if !match {
		return nil, errConflict
	}
	s.signingSeed = s.seed.Bytes()
	return s.openJournal(ctx, filepath.Join(path, "enrollments"))
}

// OpenInstalled opens a provisioned, existing enrollment as the dedicated
// service account. Release configuration pins the immutable inputs separately
// from the only writable journal directory. No missing floor is initialized.
func OpenInstalled(ctx context.Context, inventory, journalRoot string, scope admission.PermissionSignerScope) (_ *Store, result error) {
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	if ctx == nil || ctx.Err() != nil || uid == 0 || gid == 0 {
		return nil, errRequest
	}
	inputs := new(artifacts.PlatformInputs)
	s := &Store{scope: scope, ownerUID: uid, runtimeInputs: inputs}
	defer func() {
		if result != nil {
			result = errors.Join(result, s.Close())
		}
	}()
	expected, err := scope.Encode()
	if err != nil {
		return nil, err
	}
	raw, err := inputs.ReadRuntime(filepath.Join(inventory, "delegation-request.bin"), 512, false, "ardents-authorization")
	if err != nil || !bytes.Equal(raw, expected) {
		return nil, errors.Join(errConflict, err)
	}
	s.scopeDigest = sha256.Sum256(expected)
	s.signingSeed, err = inputs.ReadNodeRuntimeKey(filepath.Join(inventory, "permission-signer.seed"), ed25519.SeedSize, "ardents-authorization", uid, gid, false)
	if err != nil || len(s.signingSeed) != ed25519.SeedSize {
		return nil, errors.Join(errConflict, err)
	}
	key := ed25519.NewKeyFromSeed(s.signingSeed)
	match := [32]byte(key[ed25519.SeedSize:]) == scope.Signer
	clear(key)
	if !match {
		return nil, errConflict
	}
	return s.openJournal(ctx, journalRoot)
}

func (s *Store) openJournal(ctx context.Context, path string) (*Store, error) {
	var err error
	if s.ownerUID != 0 {
		s.journalParent, err = artifacts.OpenDirectoryChain(ctx, filepath.Dir(path), nil)
		if err != nil {
			return nil, err
		}
	}
	s.directory, err = artifacts.OpenDirectoryChain(ctx, path, &s.ownerUID)
	if err != nil {
		return nil, err
	}
	if err = s.checkDirectory(); err != nil {
		return nil, err
	}
	s.root, err = os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	s.lease, err = durablefile.AcquireOwnerLease(filepath.Join(path, "lock"), os.O_RDWR)
	if err != nil {
		return nil, err
	}
	if err = s.check(ctx); err != nil {
		return nil, err
	}
	reader, err := s.read("reader-registration.json", 1024)
	if err != nil {
		return nil, err
	}
	publisher, err := s.read("publisher-registration.json", 1024)
	if err != nil {
		return nil, err
	}
	registered, err := admission.RegisteredInputs(reader, publisher, s.scope.Signer)
	if err != nil || registered != s.scope {
		return nil, errConflict
	}
	s.registrations = [2][32]byte{sha256.Sum256(reader), sha256.Sum256(publisher)}
	if err = s.recover(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) read(name string, limit int64) ([]byte, error) {
	linked, err := s.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !s.journalFile(linked, false) || linked.Size() > limit {
		return nil, errConflict
	}
	f, err := s.root.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(linked, info) {
		return nil, errors.Join(errConflict, f.Close())
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	after, checkErr := s.root.Lstat(name)
	err = errors.Join(err, checkErr, f.Close())
	if err != nil || !os.SameFile(info, after) || info.Size() != int64(len(raw)) || int64(len(raw)) > limit || !info.ModTime().Equal(after.ModTime()) {
		return nil, errors.Join(err, errConflict)
	}
	return raw, nil
}

func (s *Store) journalFile(info os.FileInfo, private bool) bool {
	if s.ownerUID == 0 {
		return artifacts.ProtectedFileMode(info, private)
	}
	return artifacts.PrivateJournalEntry(info, s.ownerUID, false)
}

func (s *Store) checkDirectory() error {
	if s.ownerUID == 0 {
		return s.directory.CheckRootAccess()
	}
	// The journal root is private to the original service. Its ancestors
	// must stay root-controlled, outside the service's writable set.
	if err := s.directory.CheckOriginalAccess(); err != nil {
		return err
	}
	dir := s.directory.Descriptor()
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	if !artifacts.PrivateJournalEntry(info, s.ownerUID, true) {
		return errConflict
	}
	return s.journalParent.CheckRootAccess()
}

func (s *Store) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var err error
	if s.runtimeInputs != nil {
		err = s.runtimeInputs.Check(ctx)
	} else {
		err = errors.Join(s.seed.Check(ctx), s.scopeFile.Check(ctx))
	}
	if err := errors.Join(err, s.checkDirectory()); err != nil {
		return err
	}
	a, err := s.root.Stat(".")
	if err != nil {
		return err
	}
	b, err := s.directory.Descriptor().Stat()
	if err != nil || !os.SameFile(a, b) {
		return errConflict
	}
	a, err = s.root.Lstat("lock")
	if err != nil {
		return err
	}
	b, err = s.lease.Stat()
	if err != nil || !os.SameFile(a, b) || !s.journalFile(a, true) {
		return errConflict
	}
	return nil
}

func (s *Store) loadSnapshot(name string) (journal, checkpoint, error) {
	raw, err := s.read(name, maxHistoryBytes)
	var j journal
	if err != nil {
		return j, checkpoint{}, err
	}
	if decodeCanonical(raw, &j) != nil || j.Scope != s.scopeDigest || j.Registrations != s.registrations {
		return j, checkpoint{}, errConflict
	}
	return j, checkpoint{Revision: j.Revision, Digest: sha256.Sum256(raw)}, nil
}

func (s *Store) checkpoint() (checkpoint, error) {
	raw, err := s.read("current", 1024)
	var ck checkpoint
	if err != nil {
		return ck, err
	}
	err = decodeCheckpoint(raw, &ck)
	return ck, err
}

func decodeCheckpoint(raw []byte, ck *checkpoint) error {
	if decodeCanonical(raw, ck) != nil || ck.Digest == [32]byte{} {
		return errConflict
	}
	return nil
}

// A fully published successor snapshot may survive a lost checkpoint update.
// It is charged before new work. A previous snapshot cannot replace current.
func (s *Store) recover(ctx context.Context) error {
	ck, err := s.checkpoint()
	if err != nil {
		return err
	}
	j, actual, err := s.loadSnapshot(snapshotName(ck.Revision))
	if err != nil || actual != ck {
		return errors.Join(err, errConflict)
	}
	// Only a renamed complete snapshot or checkpoint can have been published.
	if err := s.root.Remove("next.pending"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	other, successor, err := s.loadSnapshot(snapshotName(ck.Revision ^ 1))
	switch {
	case errors.Is(err, os.ErrNotExist) && ck.Revision == 0:
	case err != nil:
		return err
	case ck.Revision != ^uint64(0) && successor.Revision == ck.Revision+1 && other.Previous == ck.Digest && other.Floor >= j.Floor:
		if err := s.saveCheckpoint(successor); err != nil {
			return err
		}
		j, ck = other, successor
	case ck.Revision > 0 && successor.Revision == ck.Revision-1 && j.Previous == successor.Digest:
	default:
		return errConflict
	}
	if err := s.syncCurrent(ck); err != nil {
		return err
	}
	if j.RetiredKeys == nil && j.Revision != 0 {
		// Earlier experimental snapshots did not retain all consumed keys.
		// Only untouched registrations can establish an empty history.
		return errConflict
	}
	if j.RetiredKeys != nil && *j.RetiredKeys != [32]byte{} {
		if _, err := s.readRetiredNode(*j.RetiredKeys); err != nil {
			return err
		}
	}
	s.bound, s.current = ck, j
	return s.check(ctx)
}
func (s *Store) syncCurrent(ck checkpoint) error {
	for _, name := range []string{snapshotName(ck.Revision), "current"} {
		f, err := s.root.Open(name)
		if err != nil {
			return err
		}
		if err := errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	return s.directory.Descriptor().Sync()
}
func (s *Store) replace(name string, raw []byte) error {
	f, err := s.root.OpenFile("next.pending", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := f.Write(raw)
	if err == nil && n != len(raw) {
		err = io.ErrShortWrite
	}
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = s.root.Rename("next.pending", name); err != nil {
		return err
	}
	return s.directory.Descriptor().Sync()
}
func (s *Store) saveCheckpoint(ck checkpoint) error {
	raw, err := json.Marshal(ck)
	if err != nil {
		return err
	}
	return s.replace("current", raw)
}

// Apply serializes an authenticated request and commits its complete decision
// before publishing a response. The callback observes State outside the
// transaction lock. Node joins the request before retiring its duty.
func (s *Store) Apply(ctx context.Context, raw []byte, exporter [32]byte, observe func() (Observation, error)) ([]byte, error) {
	if s == nil || ctx == nil || observe == nil {
		return nil, errRequest
	}
	first, err := observe()
	if err != nil || first.Scope != s.scope || !first.At.Before(first.End) {
		return nil, errors.Join(err, errConflict)
	}
	r, commit, err := decodeRequest(raw, exporter, s.scopeDigest)
	if err != nil {
		return nil, err
	}
	response, err := s.commit(ctx, r, commit, first)
	if err != nil {
		return nil, err
	}
	fresh, err := observe()
	if err != nil || ctx.Err() != nil || fresh.Scope != first.Scope || fresh.At.Before(first.At) || !fresh.At.Before(first.End) || !fresh.End.Equal(first.End) {
		return nil, errors.Join(err, ctx.Err(), errConflict)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkBound(ctx); err != nil {
		return nil, err
	}
	// The response still has to be an exact replay in the current committed
	// enrollment. A rotation or a later grant during observation retires it.
	if !s.current.eligibleResponse(r, commit, response, fresh.At) {
		return nil, errConflict
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return response, nil
}

func (s *Store) commit(ctx context.Context, r request, commit [32]byte, obs Observation) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkBound(ctx); err != nil {
		return nil, err
	}
	next := s.current
	if next.RetiredKeys == nil {
		next.RetiredKeys = new([32]byte)
	}
	var retiringSession [32]byte
	if r.operation == activate {
		for _, role := range next.Roles {
			if role.Withdrawn || (r.key != role.Slots[0].Public && r.key != role.Slots[1].Public) {
				continue
			}
			for _, candidate := range [][32]byte{r.replacement, r.session} {
				found, err := s.retiredContains(ctx, *next.RetiredKeys, candidate)
				if err != nil {
					return nil, err
				}
				if found {
					return nil, errConflict
				}
			}
			retiringSession = role.Session
			break
		}
	}
	key := ed25519.NewKeyFromSeed(s.signingSeed)
	response, changed, err := next.decide(r, commit, s.scope, key, obs.At, obs.End)
	clear(key)
	if err != nil {
		return nil, err
	}
	if changed {
		if r.operation == activate {
			root := *next.RetiredKeys
			for _, consumed := range [][32]byte{r.key, retiringSession} {
				if consumed == [32]byte{} {
					continue
				}
				root, err = s.recordRetired(ctx, root, consumed)
				if err != nil {
					if err == ctx.Err() {
						return nil, err
					}
					return nil, s.fail(err)
				}
			}
			next.RetiredKeys = &root
		}
		if err := s.publish(next); err != nil {
			return nil, err
		}
	}
	return response, nil
}

// Withdraw commits one installed enrollment's withdrawal. The independently
// approved registration digest still names that role after its input rotates.
// On the original exclusive owner this serializes with issuance and its
// post-commit response check. Retried withdrawal changes no journal counters.
func (s *Store) Withdraw(ctx context.Context, registration [32]byte) error {
	if s == nil || ctx == nil || registration == [32]byte{} {
		return errRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkBound(ctx); err != nil {
		return err
	}
	for i, digest := range s.registrations {
		if digest == registration {
			next := s.current
			if next.Roles[i].Withdrawn {
				return nil
			}
			if next.RetiredKeys == nil {
				next.RetiredKeys = new([32]byte)
			}
			next.Roles[i].Withdrawn = true
			return s.publish(next)
		}
	}
	return errConflict
}

// publish runs under mu and commits the checkpoint only after its snapshot.
func (s *Store) publish(next journal) error {
	ck := s.bound
	raw, successor, err := nextHistory(ck, next)
	if err != nil {
		return err
	}
	if err = s.replace(snapshotName(successor.Revision), raw); err != nil {
		return s.fail(err)
	}
	if err = s.saveCheckpoint(successor); err != nil {
		return s.fail(err)
	}
	next.Revision, next.Previous = successor.Revision, ck.Digest
	s.bound, s.current = successor, next
	return nil
}

// checkBound runs under the role lock. Local persistence failure seals this
// owner; cancellation of an individual requester does not seal enrollment.
func (s *Store) checkBound(ctx context.Context) error {
	if s.closed || s.denied || s.failure != nil {
		return errors.Join(errConflict, s.failure)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.check(ctx); err != nil {
		return err
	}
	ck, err := s.checkpoint()
	if err != nil || ck != s.bound {
		return s.fail(errors.Join(err, errConflict))
	}
	_, held, err := s.loadSnapshot(snapshotName(ck.Revision))
	if err != nil || held != ck {
		return s.fail(errors.Join(err, errConflict))
	}
	for i, name := range []string{"reader-registration.json", "publisher-registration.json"} {
		raw, err := s.read(name, 1024)
		if err != nil || sha256.Sum256(raw) != s.registrations[i] {
			return s.fail(errors.Join(err, errConflict))
		}
	}
	return ctx.Err()
}

// Deny stops future decisions and committed response releases on this owner.
func (s *Store) Deny() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.denied = true
}

// Check reobserves the original native inputs and the retained checkpoint.
func (s *Store) Check(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkBound(ctx)
}

func (s *Store) fail(err error) error { s.failure = err; return err }
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		if s.lease != nil {
			s.failure = errors.Join(s.failure, durablefile.ReleaseLease(s.lease))
		}
		if s.root != nil {
			s.failure = errors.Join(s.failure, s.root.Close())
		}
		if s.directory != nil {
			s.failure = errors.Join(s.failure, s.directory.Close())
		}
		if s.journalParent != nil {
			s.failure = errors.Join(s.failure, s.journalParent.Close())
		}
		if s.runtimeInputs != nil {
			s.failure = errors.Join(s.failure, s.runtimeInputs.Close())
		}
		if s.seed != nil {
			s.failure = errors.Join(s.failure, s.seed.Close())
		}
		if s.scopeFile != nil {
			s.failure = errors.Join(s.failure, s.scopeFile.Close())
		}
	}
	return s.failure
}
