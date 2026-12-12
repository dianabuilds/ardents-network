//go:build linux && document_worker_installed

package endpoint

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/publication"
)

// InstallRecoveryInstance provisions a pinned native Credential for the recovery scenarios.
func InstallRecoveryInstance(t *testing.T, network [32]byte) (instanceRoot, publicationRoot string, target [32]byte) {
	t.Helper()
	next := RecoveryPinnedCommand(t, "ardents-next", "ARDENTS_RECOVERY_INSTANCE_SHA256")
	return issueRecoveryInstance(t, next, network)
}

// The same accepted native Instance is consumed by the recovered Publisher.
// Both artifact-driven commands must finish successfully before Route starts.
func issueRecoveryInstance(t *testing.T, next string, network [32]byte) (instanceRoot, publicationRoot string, target [32]byte) {
	t.Helper()
	directory := t.TempDir()
	instanceRoot = filepath.Join(directory, "instance")
	publicationRoot = filepath.Join(directory, "publication")
	now := time.Now().UTC().Truncate(time.Second)
	encoded := func(value [32]byte) string { return hex.EncodeToString(value[:]) }
	prepared := recoveryInstanceCommand(t, next, "publication", "instance-initialize", instanceRoot, encoded(network), now.Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339))
	observed := recoveryInstanceCommand(t, next, "publication", "instance-request", instanceRoot)
	var request struct {
		Outcome string `json:"outcome"`
		Request []byte `json:"request"`
	}
	if err := json.Unmarshal(observed, &request); err != nil || request.Outcome != "instance-request-prepared" || !bytes.Equal(prepared, observed) {
		t.Fatal("Instance request is unavailable or changed after process reopen", err)
	}
	authority := NewJourneyServiceAuthority(t, network)
	response := authority.Issue(t, request.Request, fmt.Sprintf("%x", sha256.Sum256(request.Request)))
	responsePath := filepath.Join(directory, "response.bin")
	WriteStartupFile(t, responsePath, response, 0600)
	accepted := recoveryInstanceCommand(t, next, "publication", "instance-accept", instanceRoot, responsePath)
	checkInstanceAcceptance(t, accepted, authority.previous)
	return instanceRoot, publicationRoot, authority.previous.Delegation().Target
}

// JourneyServiceAuthority belongs to the offline controller. Only a fresh
// approved public request can advance its encrypted Custody record.
type JourneyServiceAuthority struct {
	custody                          string
	bindings                         []string
	network                          [32]byte
	record, identity, public, target string
	previous                         publication.Credential
}

// NewJourneyServiceAuthority creates one offline Service Authority per journey.
func NewJourneyServiceAuthority(t *testing.T, network [32]byte) *JourneyServiceAuthority {
	t.Helper()
	custody := RecoveryPinnedCommand(t, "ardents-custody", "ARDENTS_RECOVERY_CUSTODY_SHA256")
	directory := t.TempDir()
	encoded := func(value [32]byte) string { return hex.EncodeToString(value[:]) }
	bindings := []string{"--vault-root", filepath.Join(directory, "vault"), "--environment-commitment", encoded([32]byte{81}),
		"--network-commitment", encoded(network), "--root-commitment", encoded([32]byte{83})}
	created, err := recoveryCustodyCommand(t, custody, []recoveryCustodyInput{
		{prompt: "vault-create password:", value: recoveryCustodyPassword, secret: true},
		{prompt: "vault-create-confirm password:", value: recoveryCustodyPassword, secret: true},
	}, append([]string{"create-service-authority"}, bindings...)...)
	if err != nil {
		t.Fatal("Credential authority command failed", err)
	}
	var authority struct {
		Schema   string `json:"schema"`
		RecordID string `json:"record_id"`
		Identity string `json:"id_commitment"`
		Public   string `json:"authority_public"`
		Target   string `json:"target"`
	}
	recoveryCustodyJSON(t, created, "create-service-authority", &authority)
	if authority.Schema != "ardents-service-authority-v1" || authority.RecordID == "" || authority.Identity == "" {
		t.Fatal("Credential authority receipt is incomplete")
	}
	return &JourneyServiceAuthority{
		custody: custody, bindings: bindings, network: network, record: authority.RecordID,
		identity: authority.Identity, public: authority.Public, target: authority.Target,
	}
}

// Issue requires an independently observed commitment on each invocation.
func (a *JourneyServiceAuthority) Issue(t *testing.T, request []byte, approvedDigest string) []byte {
	t.Helper()
	view, err := publication.ParseServiceRequest(request)
	if err != nil || view.NetworkID != a.network || fmt.Sprintf("%x", sha256.Sum256(request)) != approvedDigest {
		t.Fatal("unconfirmed Service Instance request")
	}
	prior := a.previous.Delegation()
	if prior.Generation != 0 && (view.InstancePublic == prior.Instance || view.NotBefore < prior.NotAfter.Unix() || time.Now().Before(prior.NotAfter)) {
		t.Fatal("Service Instance successor is not eligible")
	}
	directory := t.TempDir()
	requestPath, responsePath := filepath.Join(directory, "request.bin"), filepath.Join(directory, "response.bin")
	WriteStartupFile(t, requestPath, request, 0600)
	arguments := append([]string{"issue-service-credential"}, a.bindings...)
	arguments = append(arguments, "--record", a.record, "--kind", "service", "--id-commitment", a.identity, "--request", requestPath, "--response", responsePath)
	issued, err := recoveryCustodyCommand(t, a.custody, []recoveryCustodyInput{
		{prompt: "service-request SHA-256", value: approvedDigest},
		{prompt: "vault-unlock password:", value: recoveryCustodyPassword, secret: true},
	}, arguments...)
	if err != nil {
		t.Fatal("Credential issuance command failed", err)
	}
	var response struct {
		Schema     string `json:"schema"`
		Response   []byte `json:"response"`
		Generation uint64 `json:"generation"`
		RecordID   string `json:"record_id"`
		Digest     string `json:"response_sha256"`
	}
	recoveryCustodyJSON(t, issued, "issue-service-credential", &response)
	raw, err := os.ReadFile(responsePath)
	if err != nil || response.Schema != "ardents-service-credential-response-v1" ||
		response.RecordID == "" || response.RecordID == a.record || response.Generation != prior.Generation+1 ||
		response.Digest != fmt.Sprintf("%x", sha256.Sum256(raw)) || !bytes.Equal(raw, response.Response) {
		t.Fatal("Credential command/file evidence differs", err)
	}
	credential, err := publication.VerifyServiceResponse(raw, view)
	if err != nil {
		t.Fatal("Credential could not be verified against the original request", err)
	}
	delegation := credential.Delegation()
	if delegation.Generation != response.Generation || hex.EncodeToString(delegation.Authority[:]) != a.public || hex.EncodeToString(delegation.Target[:]) != a.target {
		t.Fatal("Credential does not belong to the original Authority and expected generation")
	}
	a.previous, a.record = credential, response.RecordID
	return raw
}

// CheckLink binds the installed publication to the exact issued public evidence.
func (a *JourneyServiceAuthority) CheckLink(t *testing.T, link string, generation uint64) {
	t.Helper()
	network, target, err := publication.ParseTargetLink(link)
	issued := a.previous.Delegation()
	if err != nil || network != a.network || target != issued.Target || generation != issued.Generation {
		t.Fatal("published Link differs from issued Service Credential")
	}
}

func recoveryCustodyJSON(t *testing.T, transcript []byte, operation string, result any) {
	t.Helper()
	start := bytes.IndexByte(transcript, '{')
	if start < 0 {
		t.Fatal("Custody receipt is absent")
	}
	decoder := json.NewDecoder(bytes.NewReader(transcript[start:]))
	if err := decoder.Decode(result); err != nil {
		t.Fatal("Custody receipt is invalid", err)
	}
	remaining := bytes.TrimSpace(transcript[start+int(decoder.InputOffset()):])
	expected := fmt.Sprintf("{\"operation\":%q,\"phase\":\"command\",\"outcome\":\"completed\"}", "custody."+operation)
	if !bytes.Equal(remaining, []byte(expected)) {
		t.Fatalf("Custody command %s lacks its exact completion diagnostic", operation)
	}
}

func recoveryInstanceCommand(t *testing.T, binary string, arguments ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, arguments...)
	command.WaitDelay = 5 * time.Second
	output := &recoveryCustodyCapture{cancel: cancel}
	var diagnostic recoveryCustodyCapture
	diagnostic.cancel = cancel
	command.Stdout, command.Stderr = output, &diagnostic
	wantDiagnostic := fmt.Sprintf("{\"operation\":%q,\"phase\":\"command\",\"outcome\":\"completed\"}\n", arguments[0]+"."+arguments[1])
	if err := errors.Join(command.Run(), ctx.Err()); err != nil || !bytes.Equal(diagnostic.bytes(), []byte(wantDiagnostic)) {
		t.Fatalf("Instance command %s did not complete cleanly: %v, diagnostic %q", arguments[1], err, diagnostic.bytes())
	}
	return output.bytes()
}

// RecoveryPinnedCommand verifies the installed qualification executable against its independent pin.
func RecoveryPinnedCommand(t *testing.T, name, pinVariable string) string {
	t.Helper()
	const directory = "/usr/lib/ardents/qualification"
	path := filepath.Join(directory, name)
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal("qualification command is unavailable", err)
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		t.Fatal("qualification command identity is unavailable", err)
	}
	identity, ok := stat.Sys().(*syscall.Stat_t)
	if !ok || identity.Uid != 0 || identity.Gid != 0 || !stat.Mode().IsRegular() || stat.Mode().Perm() != 0o555 || stat.Size() <= 0 || stat.Size() > 128<<20 {
		t.Fatal("qualification command is not an immutable installed candidate")
	}
	digest := sha256.New()
	size, err := io.Copy(digest, io.LimitReader(file, stat.Size()+1))
	if err != nil || size != stat.Size() || hex.EncodeToString(digest.Sum(nil)) != os.Getenv(pinVariable) {
		t.Fatal("qualification command differs from its independent pin", err)
	}
	return path
}
