package quota

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
)

// Construct the new signer and holder transcripts independently from the
// implementation. No signing oracle from the decoder builds the batch.
func TestShortGrantBindsSignerAndHolderAtNonAlignedStart(t *testing.T) {
	base, f, oldLedger := batchFixture(t, 2, 1, 1, 29)
	old, err := admission.DecodeClosedTokenBatch(base)
	if err != nil {
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{41}, 32))
	offline := ed25519.NewKeyFromSeed(make([]byte, 32))
	holderSeed := [32]byte{1}
	holder := ed25519.NewKeyFromSeed(holderSeed[:])
	scope := admission.PermissionSignerScope{Network: f.Network, Issuer: f.Issuer, Duty: f.Duty, Signer: [32]byte(key.Public().(ed25519.PublicKey))}
	cert, err := admission.DelegatePermissionSigner(scope, offline)
	if err != nil {
		t.Fatal(err)
	}
	f.PermissionSigner = scope.Signer
	copy(f.SignerCertificate[:], cert)
	start := f.Now.Add(17*time.Minute + 19*time.Second)
	f.Now = start
	unsigned := append([]byte("ARDSPM01"), 2)
	unsigned = append(unsigned, base[8:8+164]...)
	binary.BigEndian.PutUint64(unsigned[9+136:], uint64(start.Unix()))
	binary.BigEndian.PutUint64(unsigned[9+144:], uint64(start.Add(120*time.Second).Unix()))
	grant := append(bytes.Clone(unsigned), ed25519.Sign(key, append([]byte("ardents-short-permission-v1\x00"), unsigned...))...)
	p, err := admission.DecodePermission(grant)
	if err != nil || !p.Delegated || p.BootstrapBatches != 2 {
		t.Fatal("short grant", err)
	}
	encoded, err := admission.EncodePermission(p)
	if err != nil || !bytes.Equal(encoded, grant) {
		t.Fatal("short grant canonical bytes")
	}
	if err := admission.VerifyPermission(p, scope.Signer[:], f.Network, f.Issuer, f.Duty, f.Now); err == nil {
		t.Fatal("hourly authority accepted short grant")
	}
	raw := append([]byte("ARDIBR02"), grant...)
	raw = append(raw, base[8+228:len(base)-64]...)
	hash := sha256.Sum256(grant)
	transcript := append([]byte("ardents-short-permission-batch-v1\x00"), hash[:]...)
	keyDigest := sha256.Sum256(old.SPKI[:])
	transcript = append(transcript, keyDigest[:]...)
	transcript = append(transcript, p.PermissionID[:]...)
	transcript = append(transcript, old.RequestID[:]...)
	transcript = append(transcript, f.Class)
	transcript = binary.BigEndian.AppendUint64(transcript, uint64(old.WindowStart.Unix()))
	transcript = binary.BigEndian.AppendUint16(transcript, 1)
	hash = sha256.Sum256(old.BlindedRequests[0])
	transcript = append(transcript, hash[:]...)
	raw = append(raw, ed25519.Sign(holder, transcript)...)
	verified, status := admission.InspectClosedTokenBatch(t.Context(), raw, f)
	if status != admission.Accepted {
		t.Fatal(status)
	}
	encoded, err = admission.EncodeClosedTokenBatch(verified)
	if err != nil || !bytes.Equal(encoded, raw) {
		t.Fatal("short batch canonical bytes", err)
	}
	padded := append(bytes.Clone(raw), make([]byte, 8192-len(raw))...)
	if got, err := admission.UnpadClosedTokenBatch(padded); err != nil || !bytes.Equal(got, raw) {
		t.Fatal("padded short batch", err)
	}
	if _, out := verifyBatch(t.Context(), raw, f, oldLedger); out != admission.Binding {
		t.Fatal("old hourly ledger admitted short grant", out)
	}
	for _, name := range []string{"expiry", "wrong-offline", "different-signer", "no-delegation", "tampered-cold", "long-grant", "excess-class", "old-batch", "substituted-holder-proof"} {
		t.Run(name, func(t *testing.T) {
			facts := f
			data := bytes.Clone(raw)
			switch name {
			case "expiry":
				facts.Now = start.Add(120 * time.Second)
			case "wrong-offline":
				facts.Authority = facts.PermissionSigner
			case "different-signer":
				facts.PermissionSigner[0]++
			case "no-delegation":
				clear(facts.SignerCertificate[:])
			case "tampered-cold":
				data[16] = 0
			case "long-grant":
				binary.BigEndian.PutUint64(data[8+9+144:], uint64(start.Add(121*time.Second).Unix()))
				copy(data[8+len(unsigned):], ed25519.Sign(key, append([]byte("ardents-short-permission-v1\x00"), data[8:8+len(unsigned)]...)))
			case "excess-class":
				binary.BigEndian.PutUint32(data[8+9+152:], 33)
			case "old-batch":
				copy(data, []byte("ARDIBR01"))
			case "substituted-holder-proof":
				copy(data[len(data)-64:], base[len(base)-64:])
			}
			if _, out := admission.InspectClosedTokenBatch(t.Context(), data, facts); out == admission.Accepted {
				t.Fatalf("accepted %s", name)
			}
		})
	}
}

func TestBlindSignatureReleaseEndsAtOriginalKeyOverlap(t *testing.T) {
	window := time.Unix(4971, 0).UTC()
	end := window.Add(31 * time.Minute)
	req := admission.ClosedTokenBatchRequest{WindowStart: window, Permission: admission.Permission{Delegated: true, NotBefore: end.Add(-time.Minute), NotAfter: end.Add(time.Minute)}}
	if !req.IssuableAt(end.Add(-time.Nanosecond)) || req.IssuableAt(end) {
		t.Fatal("release outside cohort issue overlap")
	}
}
