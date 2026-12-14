//go:build unix

package quota

import (
	"crypto/ed25519"
	"crypto/sha256"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/issuerprofile"
)

func TestShortGrantQuotaAcrossCohortsAndReopen(t *testing.T) {
	// A grant issued 30 seconds before the first cohort ends can name both keys.
	_, facts, binding := batchFixture(t, 2, 1, 2, 1)
	binding.Start = time.Unix(4907, 0).UTC()
	binding.End = binding.Start.Add(time.Hour)
	for i := range 6 {
		k := issuerprofile.Key{Class: uint8(i%3 + 1), Window: uint64(binding.Start.Add(time.Duration(i/3) * 30 * time.Minute).Unix()), SPKI: fixtureSPKI(t, byte(i+1))}
		if i < len(binding.Keys) {
			binding.Keys[i] = k
		} else {
			binding.Keys = append(binding.Keys, k)
		}
	}
	signer := ed25519.NewKeyFromSeed(make([]byte, 32))
	signerSeed := [32]byte{21}
	online := ed25519.NewKeyFromSeed(signerSeed[:])
	holderSeed := [32]byte{1}
	holder := ed25519.NewKeyFromSeed(holderSeed[:])
	binding.PermissionSigner = [32]byte(online.Public().(ed25519.PublicKey))
	scope := admission.PermissionSignerScope{Network: facts.Network, Issuer: facts.Issuer, Duty: facts.Duty, Signer: binding.PermissionSigner}
	certificate, err := admission.DelegatePermissionSigner(scope, signer)
	if err != nil {
		t.Fatal(err)
	}
	copy(binding.SignerCertificate[:], certificate)
	facts.DutyNotBefore, facts.DutyNotAfter = binding.Start, binding.End
	facts.PermissionSigner, facts.SignerCertificate = binding.PermissionSigner, binding.SignerCertificate
	facts.Now = binding.Start.Add(29*time.Minute + 30*time.Second)
	grant := admission.Permission{NetworkID: facts.Network, IssuerNodeID: facts.Issuer, DutyGeneration: facts.Duty, HolderKey: facts.Holder, PermissionID: [32]byte{15}, NotBefore: facts.Now, NotAfter: facts.Now.Add(120 * time.Second), Delegated: true, BootstrapBatches: 2, Maxima: [3]uint32{1, 2, 0}}
	batch := func(p admission.Permission, key int, id byte) []byte {
		t.Helper()
		copy(p.Signature[:], ed25519.Sign(online, admission.PermissionTranscript(p)))
		k := binding.Keys[key]
		req := admission.ClosedTokenBatchRequest{Permission: p, Class: k.Class, RequestID: [32]byte{id}, WindowStart: time.Unix(int64(k.Window), 0).UTC()}
		copy(req.SPKI[:], k.SPKI)
		blinded := make([]byte, admission.TokenBatchElementSize)
		hash := sha256.Sum256(k.SPKI)
		blinded[1], blinded[2], blinded[len(blinded)-1] = 2, hash[31], 1
		req.BlindedRequests = [][]byte{blinded}
		copy(req.Signature[:], ed25519.Sign(holder, admission.TokenBatchTranscript(req)))
		raw, err := admission.EncodeClosedTokenBatch(req)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	root := filepath.Join(t.TempDir(), "quota")
	if err := Initialize(root, binding); err != nil {
		t.Fatal(err)
	}
	ledger := reopenWriter(t, root, binding)
	seal := func() (time.Time, error) { return facts.Now, nil }
	debit := func(raw []byte, kind Kind, want admission.Outcome) {
		t.Helper()
		out, c := ledger.DebitObserved(t.Context(), raw, facts, kind, seal)
		_, _, _, _, ok := c.Snapshot()
		if out != want || ok != (want == Debited || want == AlreadyDebited) {
			t.Fatalf("debit %v confirmation %v, want %v", out, ok, want)
		}
	}
	first := batch(grant, 1, 1)
	debit(first, Bootstrap, Debited)
	debit(first, Bootstrap, AlreadyDebited)
	second := batch(grant, 4, 2)
	debit(second, Admitted, admission.Validity)
	facts.Now = facts.Now.Add(31 * time.Second)
	debit(second, Admitted, Debited)
	if err := ledger.Close(); err != nil {
		t.Fatal(err)
	}
	ledger = reopenWriter(t, root, binding)
	debit(second, Admitted, AlreadyDebited)
	debit(batch(grant, 4, 3), Admitted, Exhausted)
	successor := grant
	successor.PermissionID = [32]byte{16}
	successor.BootstrapBatches = 0
	raw := batch(successor, 4, 4)
	debit(raw, Bootstrap, Exhausted)
	debit(raw, Admitted, Debited)
	facts.Now = grant.NotAfter
	debit(raw, Admitted, admission.Validity)
	v, err := NewBatchVerifier(binding)
	if err != nil {
		t.Fatal(err)
	}
	if id, count, outcome := v.ValidateBatch(t.Context(), second, grant.NotBefore.Add(31*time.Second)); outcome != admission.Accepted || id != [32]byte{2} || count != 1 {
		t.Fatal("retained short batch")
	}
}
