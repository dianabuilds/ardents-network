//go:build linux && admission_authorization_native

package authorization

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

func pair(t *testing.T) ([32]byte, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return [32]byte(pub), priv
}

func TestRetainedAuthorizationAfter48Hours(t *testing.T) {
	if os.Getuid() != 0 {
		t.Fatal("root-owned Ubuntu guest required")
	}
	root, err := os.MkdirTemp("/root", "permission-auth-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	pub, signer := pair(t)
	scope := admission.PermissionSignerScope{Network: [32]byte{1}, Issuer: [32]byte{2}, Duty: 3, Signer: pub}
	request, err := scope.Encode()
	if err != nil {
		t.Fatal(err)
	}
	offline, private := pair(t)
	cert, err := admission.DelegatePermissionSigner(scope, private)
	if err != nil {
		t.Fatal(err)
	}
	put := func(name string, raw []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("permission-signer.seed", signer.Seed())
	put("delegation-request.bin", request)
	old, oldKey := pair(t)
	registrations := [2][]byte{}
	for i, role := range []string{"reader", "publisher"} {
		first, _ := pair(t)
		spare, _ := pair(t)
		if i == 0 {
			first = old
		}
		reg := admission.ActivationRegistration{Schema: "ardents-admission-registration-v1", Network: hex.EncodeToString(scope.Network[:]), Issuer: hex.EncodeToString(scope.Issuer[:]), DutyGeneration: 3, Role: role, PublicKeys: [2]string{hex.EncodeToString(first[:]), hex.EncodeToString(spare[:])}}
		raw, err := json.Marshal(reg)
		if err != nil {
			t.Fatal(err)
		}
		registrations[i] = append(raw, '\n')
	}
	if err := os.Mkdir(filepath.Join(root, "enrollments"), 0700); err != nil {
		t.Fatal(err)
	}
	initial, guard, err := InitialHistory(scope, registrations[0], registrations[1])
	if err != nil {
		t.Fatal(err)
	}
	put("enrollments/reader-registration.json", registrations[0])
	put("enrollments/publisher-registration.json", registrations[1])
	put("enrollments/snapshot-0", initial)
	put("enrollments/current", guard)
	put("enrollments/lock", []byte("lock"))
	var s *Store
	reopen := func() {
		t.Helper()
		if s != nil {
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
		}
		s, err = Open(t.Context(), root, scope)
		if err != nil {
			t.Fatal(err)
		}
	}
	reopen()
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	now := time.Unix(1839007901, 0).UTC()
	end := now.Add(time.Hour)
	observer := func() (Observation, error) { return Observation{Scope: scope, At: now, End: end}, nil }
	apply := func(i Intent, key ed25519.PrivateKey) ([]byte, error) {
		t.Helper()
		var exporter [32]byte
		if _, err := rand.Read(exporter[:]); err != nil {
			t.Fatal(err)
		}
		proof, err := i.Prove(key, exporter)
		if err != nil {
			t.Fatal(err)
		}
		other := exporter
		other[0] ^= 1
		if _, err := s.Apply(t.Context(), proof, other, observer); err == nil {
			t.Fatal("accepted a proof from another channel")
		}
		return s.Apply(t.Context(), proof, exporter, observer)
	}
	// Establish and use this enrollment before idle. On return, only its
	// protected replacement input and committed signer history survive.
	previousSession, previousKey := pair(t)
	retainedInput, retainedKey := pair(t)
	first, err := NewActivation(scope, old, previousSession, retainedInput)
	if err != nil {
		t.Fatal(err)
	}
	initialReceipt, err := apply(first, oldKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyActivation(initialReceipt, scope, first.Commitment(), retainedInput, previousSession); err != nil {
		t.Fatal(err)
	}
	previousHolder, _ := pair(t)
	previousGrant, err := NewGrant(scope, previousSession, previousHolder, 1, [3]uint32{32, 32, 0}, true)
	if err != nil {
		t.Fatal(err)
	}
	previousSigned, err := apply(previousGrant, previousKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := previousGrant.CheckGrant(previousSigned, scope, offline[:], cert, now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(48 * time.Hour)
	end = now.Add(time.Hour)
	reopen()
	if _, err := apply(previousGrant, previousKey); err == nil {
		t.Fatal("replayed expired pre-idle Permission")
	}
	clear(previousKey)
	clear(oldKey)
	old, oldKey = retainedInput, retainedKey
	session, sk := pair(t)
	replacement, rk := pair(t)
	activation, err := NewActivation(scope, old, session, replacement)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := apply(activation, oldKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyActivation(receipt, scope, activation.Commitment(), replacement, session); err != nil {
		t.Fatal(err)
	}
	reopen()
	status, err := NewStatus(scope, replacement, activation.Commitment())
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := apply(status, rk)
	if err != nil || !bytes.Equal(receipt, recovered) {
		t.Fatal("staged replacement status", err)
	}
	changed, _ := NewActivation(scope, old, session, replacement)
	if _, err := apply(changed, oldKey); err == nil {
		t.Fatal("accepted changed activation")
	}
	repeated, err := apply(activation, oldKey)
	if err != nil || !bytes.Equal(receipt, repeated) {
		t.Fatal("original activation receipt", err)
	}
	holder, _ := pair(t)
	intent, err := NewGrant(scope, session, holder, 1, [3]uint32{32, 32, 0}, true)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := apply(intent, sk)
	if err != nil {
		t.Fatal(err)
	}
	permission, err := intent.CheckGrant(signed, scope, offline[:], cert, now)
	if err != nil || !permission.NotAfter.Equal(now.Add(120*time.Second)) {
		t.Fatal("short Permission", err)
	}
	reopen()
	repeated, err = apply(intent, sk)
	if err != nil || !bytes.Equal(repeated, signed) {
		t.Fatal("committed replay after restart", err)
	}
	nextSession, nextKey := pair(t)
	nextInput, _ := pair(t)
	rotation, err := NewActivation(scope, replacement, nextSession, nextInput)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apply(rotation, rk); err != nil {
		t.Fatal(err)
	}
	if _, err := apply(intent, sk); err == nil {
		t.Fatal("retired session still active")
	}
	nextHolder, _ := pair(t)
	next, err := NewGrant(scope, nextSession, nextHolder, 1, [3]uint32{1, 1, 0}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apply(next, nextKey); !errors.Is(err, errExhausted) {
		t.Fatal("rotation reset quota", err)
	}
	now = now.Add(2 * time.Second)
	if _, err := apply(next, nextKey); !errors.Is(err, errExhausted) {
		t.Fatal("fractional forward credit rounded up", err)
	}
	now = now.Add(time.Second)
	stored, err := apply(next, nextKey)
	if err != nil {
		t.Fatal(err)
	}
	p, err := next.CheckGrant(stored, scope, offline[:], cert, now)
	if err != nil || p.BootstrapBatches != 0 {
		t.Fatal("paid grant", err)
	}
	now = p.NotAfter
	if _, err := apply(next, nextKey); err == nil {
		t.Fatal("expired grant released")
	}
	// A lost guard update leaves a fully written, chained successor. Reopen
	// conservatively adopts it rather than restoring the old budget.
	previousGuard, err := os.ReadFile(filepath.Join(root, "enrollments", "current"))
	if err != nil {
		t.Fatal(err)
	}
	h, _ := pair(t)
	last, err := NewGrant(scope, nextSession, h, 2, [3]uint32{3, 3, 0}, false)
	if err != nil {
		t.Fatal(err)
	}
	lastResponse, err := apply(last, nextKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	put("enrollments/current", previousGuard)
	put("enrollments/next.pending", []byte("{"))
	reopen()
	again, err := apply(last, nextKey)
	if err != nil || !bytes.Equal(lastResponse, again) {
		t.Fatal("uncertain checkpoint recovered a different grant", err)
	}
}
