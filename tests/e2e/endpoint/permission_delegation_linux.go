//go:build linux && document_worker_installed

package endpoint

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// DelegateJourneyPermissionSigner drives the separately pinned offline Custody
// executable through its protected terminal. Only the public scope and receipt
// cross the boundary between signer preparation and offline authority.
func DelegateJourneyPermissionSigner(t *testing.T, network [32]byte, request []byte, approvedDigest string) ([32]byte, []byte) {
	t.Helper()
	custody := RecoveryPinnedCommand(t, "ardents-custody", "ARDENTS_RECOVERY_CUSTODY_SHA256")
	directory := t.TempDir()
	requestPath := filepath.Join(directory, "delegation-request.bin")
	if err := os.WriteFile(requestPath, request, 0600); err != nil {
		t.Fatal(err)
	}
	encoded := func(v [32]byte) string { return hex.EncodeToString(v[:]) }
	if encoded(sha256.Sum256(request)) != approvedDigest {
		t.Fatal("transferred delegation request differs from signer receipt")
	}
	bindings := []string{"--vault-root", filepath.Join(directory, "vault"), "--environment-commitment", encoded([32]byte{81}), "--network-commitment", encoded(network), "--root-commitment", encoded([32]byte{83})}
	raw, err := recoveryCustodyCommand(t, custody, []recoveryCustodyInput{
		{prompt: "vault-create password:", value: recoveryCustodyPassword, secret: true},
		{prompt: "vault-create-confirm password:", value: recoveryCustodyPassword, secret: true},
	}, append([]string{"create-admission-authority"}, bindings...)...)
	if err != nil {
		t.Fatal("create offline Admission authority", err)
	}
	var created struct {
		Schema   string
		Record   string `json:"record_id"`
		Identity string `json:"id_commitment"`
		Public   string `json:"authority_public"`
	}
	recoveryCustodyJSON(t, raw, "create-admission-authority", &created)
	public, err := hex.DecodeString(created.Public)
	if err != nil || len(public) != 32 || created.Schema != "ardents-admission-authority-v1" || created.Record == "" || created.Identity == "" {
		t.Fatal("invalid offline Admission authority receipt")
	}
	args := append([]string{"delegate-admission-signer"}, bindings...)
	args = append(args, "--record", created.Record, "--kind", "admission", "--id-commitment", created.Identity, "--request", requestPath)
	raw, err = recoveryCustodyCommand(t, custody, []recoveryCustodyInput{
		{prompt: "admission-request SHA-256", value: approvedDigest},
		{prompt: "vault-unlock password:", value: recoveryCustodyPassword, secret: true},
	}, args...)
	if err != nil {
		t.Fatal("offline Permission delegation", err)
	}
	var delegated struct{ Schema, Certificate string }
	recoveryCustodyJSON(t, raw, "delegate-admission-signer", &delegated)
	certificate, err := hex.DecodeString(delegated.Certificate)
	if err != nil || delegated.Schema != "ardents-permission-signer-delegation-v1" {
		t.Fatal("invalid offline Permission delegation receipt")
	}
	return [32]byte(public), certificate
}
