//go:build linux && document_worker_installed

package endpoint

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/publication"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
)

// RestartCredentialLifetime applies only to the two independently approved
// generations in the installed Publisher restart journey.
const RestartCredentialLifetime = 3 * time.Minute

// InitializeInstalledServiceInstance drives the compiled command to prepare and accept a signed Credential.
func InitializeInstalledServiceInstance(t *testing.T, program string, credential *syscall.Credential, base string, network [32]byte) {
	t.Helper()
	initialServiceInstance(t, program, credential, base, network, nil)
}

func initialServiceInstance(t *testing.T, program string, credential *syscall.Credential, base string, network [32]byte, issue func([]byte) []byte) publication.Delegation {
	t.Helper()
	lifetime := time.Hour
	if issue != nil {
		lifetime = RestartCredentialLifetime
		if deadline, ok := t.Deadline(); ok && !time.Now().Add(2*lifetime).Before(deadline) {
			t.Fatal("both Service Credentials must fit the original participant lifetime")
		}
	}
	return installServiceInstance(t, program, credential, base, network, issue, publication.Delegation{}, lifetime)
}

// The Publisher host uses its installed program and account for both ceremonies.
// Only the explicit successor operation may reuse a consumed pair of roots.
func installServiceInstance(t *testing.T, program string, credential *syscall.Credential, base string, network [32]byte,
	issue func([]byte) []byte, previous publication.Delegation, lifetime time.Duration) publication.Delegation {
	t.Helper()
	root, history := filepath.Join(base, "instance"), filepath.Join(base, "publication")
	before := time.Now().UTC().Truncate(time.Second)
	prepare := []string{"publication", "instance-initialize", root}
	responseName := "credential-response"
	if previous.Generation != 0 {
		if issue == nil || previous.Network != network || previous.Generation != 1 {
			t.Fatal("missing original Service Authority or unexpected predecessor")
		}
		before = previous.NotAfter
		if deadline, ok := t.Deadline(); ok && !before.Before(deadline) {
			t.Fatal("predecessor NotAfter exceeds the participant deadline")
		}
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-time.After(time.Until(before)):
		}
		prepare = []string{"publication", "instance-successor", root, history, hex.EncodeToString(previous.Target[:])}
		responseName = "successor-response"
	}
	after := before.Add(lifetime)
	prepare = append(prepare, hex.EncodeToString(network[:]), before.Format(time.RFC3339), after.Format(time.RFC3339))
	raw := RunStartupCommand(t, program, credential, "instance-request-prepared", prepare...)
	var result struct{ Request []byte }
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	request, err := publication.ParseServiceRequest(result.Request)
	if err != nil || request.NetworkID != network || request.NotBefore != before.Unix() || request.NotAfter != after.Unix() || request.InstancePublic == previous.Instance {
		t.Fatal("Service Instance request differs", err)
	}
	var response []byte
	if issue != nil {
		// The host reopens the original request independently of the pair
		// message. The controller fetches only its digest over SSH.
		reopened := RunStartupCommand(t, program, credential, "instance-request-prepared", "publication", "instance-request", root)
		var observed struct{ Request []byte }
		if json.Unmarshal(reopened, &observed) != nil || !bytes.Equal(observed.Request, result.Request) {
			t.Fatal("Instance request changed after reopen")
		}
		WriteStartupFile(t, filepath.Join(base, "bootstrap", fmt.Sprintf("service-%d.sha256", previous.Generation+1)), []byte(fmt.Sprintf("%x", sha256.Sum256(observed.Request))), 0600)
		response = issue(result.Request)
	} else {
		_, authority, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		defer clear(authority)
		response, _ = processfixture.SignedInstanceResponse(authority, network, request.InstancePublic, request.Commitment, 1, request.NotBefore, request.NotAfter)
	}
	verified, err := publication.VerifyServiceResponse(response, request)
	next := verified.Delegation()
	if err != nil || next.Generation != previous.Generation+1 {
		t.Fatal("Service Credential differs", err)
	}
	if previous.Generation != 0 && (next.Target != previous.Target || next.Authority != previous.Authority) {
		t.Fatal("successor changed Service Authority or Target")
	}
	path := filepath.Join(base, "bootstrap", responseName)
	WriteStartupFile(t, path, response, 0644)
	accept := []string{"publication", "instance-accept", root, path}
	if previous.Generation != 0 {
		accept = append(accept, history)
	}
	accepted := RunStartupCommand(t, program, credential, "instance-response-accepted", accept...)
	checkInstanceAcceptance(t, accepted, verified)
	return next
}

func checkInstanceAcceptance(t *testing.T, raw []byte, expected publication.Credential) {
	t.Helper()
	var result struct {
		Outcome    string
		Acceptance struct {
			Generation       uint64
			CredentialDigest [32]byte
		}
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.Outcome != "instance-response-accepted" ||
		result.Acceptance.Generation != expected.Delegation().Generation || result.Acceptance.CredentialDigest != expected.Digest() {
		t.Fatal("Instance acceptance differs from the verified Credential", err)
	}
}
