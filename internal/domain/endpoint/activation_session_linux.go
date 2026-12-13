//go:build linux

package endpoint

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/authorization"
	"github.com/dianabuilds/ardents-network/internal/domain/endpoint/funding"
	"github.com/dianabuilds/ardents-network/internal/host/artifacts"
	"github.com/dianabuilds/ardents-network/internal/host/durablefile"
)

var errActivation = errors.New("protected Admission activation unavailable")

// Each role has its own exclusive lease and volatile session. Replacing the
// original unopened seed with the staged successor consumes that input locally
// before the first request. Only the replacement seed survives process loss.
type activationSession struct {
	mu        sync.Mutex
	directory *artifacts.DirectoryChain
	root      *os.Root
	lease     *os.File
	name      string
	scope     admission.PermissionSignerScope
	key       ed25519.PrivateKey
	sequence  uint64
}

func openActivationSession(ctx context.Context, path, name string) (s *activationSession, result error) {
	if name != "reader" && name != "publisher" {
		return nil, errActivation
	}
	a := &activationSession{name: name}
	defer func() {
		if result != nil {
			result = errors.Join(result, a.close())
		}
	}()
	uid := uint32(os.Geteuid())
	var err error
	a.directory, err = artifacts.OpenDirectoryChain(ctx, path, &uid)
	if err != nil {
		return nil, err
	}
	a.root, err = os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	a.lease, err = durablefile.AcquireOwnerLease(filepath.Join(path, name+".lock"), os.O_RDWR)
	if err != nil {
		return nil, err
	}
	if err := a.check(ctx); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *activationSession) check(ctx context.Context) error {
	if err := errors.Join(ctx.Err(), a.directory.CheckOriginalAccess()); err != nil {
		return err
	}
	linked, err := a.root.Stat(".")
	if err != nil {
		return err
	}
	original, err := a.directory.Descriptor().Stat()
	if err != nil {
		return err
	}
	stat, ok := original.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || original.Mode().Perm() != 0700 || !os.SameFile(linked, original) {
		return errActivation
	}
	linked, err = a.root.Lstat(a.name + ".lock")
	if err != nil {
		return err
	}
	original, err = a.lease.Stat()
	if err != nil || !os.SameFile(linked, original) || !privateActivationFile(original) {
		return errActivation
	}
	return nil
}

func privateActivationFile(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && st.Nlink == 1 && st.Uid == uint32(os.Geteuid())
}

func (a *activationSession) readSlot(ctx context.Context, name string) ([]byte, error) {
	if err := a.check(ctx); err != nil {
		return nil, err
	}
	f, err := a.directory.OpenFile(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !privateActivationFile(info) {
		return nil, errors.Join(errActivation, err, f.Close())
	}
	raw, err := io.ReadAll(io.LimitReader(f, 105))
	after, lookErr := a.root.Lstat(name)
	if err = errors.Join(err, lookErr, f.Close(), a.check(ctx)); err != nil || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) || info.Size() != int64(len(raw)) || len(raw) != 32 && (len(raw) != 104 || string(raw[:8]) != "ARDAPS01") {
		clear(raw)
		return nil, errors.Join(errActivation, err)
	}
	return raw, nil
}

func (a *activationSession) replaceSlot(ctx context.Context, name string, expected, raw []byte) error {
	prev, err := a.readSlot(ctx, name)
	defer clear(prev)
	if err != nil || !bytes.Equal(prev, expected) {
		return errors.Join(errActivation, err)
	}
	stage := name + ".next"
	// The lease excludes another writer. A staging name precedes rename and
	// can never have authorized network I/O.
	if err := a.root.Remove(stage); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeActivationFile(a.root, stage, raw); err != nil {
		return err
	}
	if err := a.check(ctx); err != nil {
		return err
	}
	if err := a.root.Rename(stage, name); err != nil {
		return err
	}
	return errors.Join(a.directory.Descriptor().Sync(), a.check(ctx))
}

func (a *activationSession) activate(ctx context.Context, scope admission.PermissionSignerScope, exchange funding.PermissionExchange) error {
	for _, slot := range []string{"first", "spare"} {
		name := a.name + "-" + slot + ".seed"
		raw, err := a.readSlot(ctx, name)
		if err != nil {
			return err
		}
		defer clear(raw)
		var seed []byte
		if len(raw) == 104 {
			seed = raw[8:40]
			key := ed25519.NewKeyFromSeed(seed)
			defer clear(key)
			pub := [32]byte(key[32:])
			commitment, session := [32]byte(raw[40:72]), [32]byte(raw[72:104])
			intent, err := authorization.NewStatus(scope, pub, commitment)
			if err != nil {
				return err
			}
			result, err := exchange(ctx, func(binding [32]byte) ([]byte, error) { return intent.Prove(key, binding) })
			if err != nil || authorization.VerifyActivation(result, scope, commitment, pub, session) != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				continue
			}
			if err := a.replaceSlot(ctx, name, raw, seed); err != nil {
				return err
			}
		} else {
			seed = raw
		}
		return a.consume(ctx, scope, exchange, name, seed)
	}
	return errActivation
}

func (a *activationSession) consume(ctx context.Context, scope admission.PermissionSignerScope, exchange funding.PermissionExchange, name string, seed []byte) error {
	old := ed25519.NewKeyFromSeed(seed)
	defer clear(old)
	pub, session, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	defer clear(session)
	replacement, next, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	defer clear(next)
	intent, err := authorization.NewActivation(scope, [32]byte(old[32:]), [32]byte(pub), [32]byte(replacement))
	if err != nil {
		return err
	}
	commitment := intent.Commitment()
	staged := make([]byte, 0, 104)
	staged = append(staged, "ARDAPS01"...)
	staged = append(staged, next[:32]...)
	staged = append(staged, commitment[:]...)
	staged = append(staged, pub...)
	defer clear(staged)
	if err := a.replaceSlot(ctx, name, seed, staged); err != nil {
		return err
	}
	response, err := exchange(ctx, func(binding [32]byte) ([]byte, error) { return intent.Prove(old, binding) })
	if err != nil {
		return err
	}
	if err := authorization.VerifyActivation(response, scope, commitment, [32]byte(replacement), [32]byte(pub)); err != nil {
		return err
	}
	if err := a.replaceSlot(ctx, name, staged, next[:32]); err != nil {
		return err
	}
	a.scope, a.key, a.sequence = scope, append(ed25519.PrivateKey(nil), session...), 0
	return nil
}

func (a *activationSession) obtain(ctx context.Context, facts admission.AuthorityFacts, holder [32]byte, maxima [3]uint32, cold bool, exchange funding.PermissionExchange) (admission.Permission, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var empty admission.Permission
	if err := a.check(ctx); err != nil {
		return empty, err
	}
	scope := admission.PermissionSignerScope{Network: facts.NetworkID, Issuer: facts.IssuerNodeID, Duty: facts.IssuerDutyGeneration, Signer: facts.PermissionSignerKey}
	if err := scope.VerifyDelegation(facts.PermissionDelegation[:], facts.IssuanceAuthorityKey[:]); err != nil {
		return empty, err
	}
	if a.key == nil {
		if err := a.activate(ctx, scope, exchange); err != nil {
			return empty, err
		}
	}
	if a.scope != scope {
		return empty, errActivation
	}
	intent, err := authorization.NewGrant(scope, [32]byte(a.key[32:]), holder, a.sequence+1, maxima, cold)
	if err != nil {
		return empty, err
	}
	prove := func(binding [32]byte) ([]byte, error) { return intent.Prove(a.key, binding) }
	response, err := exchange(ctx, prove)
	if err != nil && a.check(ctx) == nil {
		// The signer may have committed before the reply was lost. Retain the
		// same holder, sequence and nonce, re-proving only the new TLS binding.
		clear(response)
		firstErr := err
		response, err = exchange(ctx, prove)
		if err != nil {
			err = errors.Join(firstErr, err)
		}
	}
	defer clear(response)
	if err != nil {
		// The remote decision may be durable. A new local holder cannot reuse
		// this sequence. Its next operation must rotate with the remaining budget.
		clear(a.key)
		a.key = nil
		return empty, err
	}
	grant, err := intent.CheckGrant(response, scope, facts.IssuanceAuthorityKey[:], facts.PermissionDelegation[:], time.Now())
	if err != nil {
		clear(a.key)
		a.key = nil
		return empty, err
	}
	a.sequence++
	return grant, a.check(ctx)
}

func (a *activationSession) close() (result error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	clear(a.key)
	a.key = nil
	if a.lease != nil {
		result = durablefile.ReleaseLease(a.lease)
	}
	if a.root != nil {
		result = errors.Join(result, a.root.Close())
	}
	if a.directory != nil {
		result = errors.Join(result, a.directory.Close())
	}
	return result
}
