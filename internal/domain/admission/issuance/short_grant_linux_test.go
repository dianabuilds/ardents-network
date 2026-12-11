//go:build linux

package issuance

import (
	"bytes"
	"crypto/ed25519"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/quota"
)

func TestShortPermissionChargesBeforeBlindSigningAndReplaysAfterReopen(t *testing.T) {
	keyBinding := testBinding(1)
	keyBinding.Start = keyBinding.Start.Add(17*time.Minute + 11*time.Second)
	keyBinding.End = keyBinding.Start.Add(30 * time.Minute)
	keyBinding.ShortCohorts = true
	root := t.TempDir()
	keyRoot, quotaRoot, resultRoot := filepath.Join(root, "keys"), filepath.Join(root, "quota"), filepath.Join(root, "results")
	ctx := t.Context()
	if err := Initialize(ctx, keyRoot, keyBinding); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, keyRoot, keyBinding)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	inv, err := store.Inventory()
	if err != nil {
		t.Fatal(err)
	}
	// Reuse the independent RSA-PSS blinding and final signature verifier.
	legacy, f, b, verify := resultFixture(t, inv, 2, 2, 3)
	holderSeed := [32]byte{1}
	holder := ed25519.NewKeyFromSeed(holderSeed[:])
	offline := ed25519.NewKeyFromSeed(make([]byte, 32))
	signerSeed := [32]byte{54}
	signer := ed25519.NewKeyFromSeed(signerSeed[:])
	b.PermissionSigner = [32]byte(signer.Public().(ed25519.PublicKey))
	scope := admission.PermissionSignerScope{Network: b.Network, Issuer: b.Issuer, Duty: b.Duty, Signer: b.PermissionSigner}
	cert, err := admission.DelegatePermissionSigner(scope, offline)
	if err != nil {
		t.Fatal(err)
	}
	copy(b.SignerCertificate[:], cert)
	f.PermissionSigner, f.SignerCertificate = b.PermissionSigner, b.SignerCertificate
	f.Now = b.Start.Add(83 * time.Second)
	grant := admission.Permission{NetworkID: b.Network, IssuerNodeID: b.Issuer, DutyGeneration: b.Duty, HolderKey: f.Holder, PermissionID: [32]byte{29}, NotBefore: f.Now, NotAfter: f.Now.Add(120 * time.Second), Delegated: true, BootstrapBatches: 2, Maxima: [3]uint32{1, 2, 0}}
	copy(grant.Signature[:], ed25519.Sign(signer, admission.PermissionTranscript(grant)))
	req := admission.ClosedTokenBatchRequest{Permission: grant, Class: f.Class, RequestID: [32]byte{3}, WindowStart: b.Start}
	copy(req.SPKI[:], inv.Keys[f.Class-1].SPKI)
	for i := range int(f.Count) {
		start := admission.TokenBatchBaseSize() - ed25519.SignatureSize + i*admission.TokenBatchElementSize
		req.BlindedRequests = append(req.BlindedRequests, bytes.Clone(legacy[start:start+admission.TokenBatchElementSize]))
	}
	copy(req.Signature[:], ed25519.Sign(holder, admission.TokenBatchTranscript(req)))
	raw, err := admission.EncodeClosedTokenBatch(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := quota.Initialize(quotaRoot, b); err != nil {
		t.Fatal(err)
	}
	if err := InitializeResults(ctx, resultRoot, store, b); err != nil {
		t.Fatal(err)
	}
	var original []byte
	for i := range 2 {
		l, err := quota.Open(quotaRoot, b)
		if err != nil {
			t.Fatal(err)
		}
		r, err := OpenResults(ctx, resultRoot, store, b)
		if err != nil {
			t.Fatal(err)
		}
		outcome, c := l.DebitObserved(ctx, raw, f, quota.Bootstrap, func() (time.Time, error) { return f.Now, nil })
		if outcome != []admission.Outcome{quota.Debited, quota.AlreadyDebited}[i] {
			t.Fatal(outcome)
		}
		response, replay, err := r.Issue(ctx, c, f.Now)
		if err != nil || replay != (i == 1) {
			t.Fatal("sign", err, replay)
		}
		verify(response)
		if i == 1 && !bytes.Equal(original, response) {
			t.Fatal("retry changed blind signatures")
		}
		original = response
		if _, _, err := r.Issue(ctx, c, grant.NotAfter); err != ErrValidity {
			t.Fatal("released after expiry", err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
