//go:build linux && document_worker_installed

package endpoint_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	endpointfixture "github.com/dianabuilds/ardents-network/tests/e2e/endpoint"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	epochfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	"github.com/dianabuilds/ardents-network/tests/networkfixture"
)

// The fixture provisions only the two public registrations delivered from
// their original installed accounts. Requests and spendable tokens travel over Route.
type installedEnrollment struct {
	idle          bool
	binary        string
	scope         admission.PermissionSignerScope
	root          string
	node          epochfixture.ClosedNode
	release       func()
	registrations map[string][]byte
}

func enrollmentKey(t *testing.T) ([32]byte, ed25519.PrivateKey) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(key) })
	return [32]byte(pub), key
}
func enrollmentFile(t *testing.T, root, name string, raw []byte) string {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func (e *installedEnrollment) configure(t *testing.T, f *networkAdmissionFixture, carrier string) {
	t.Helper()
	e.registrations = make(map[string][]byte, 2)
	offline, cert := e.prepareSigner(t, f.spec.NetworkID, f.spec.Nodes[0].NodeID, f.spec.Nodes[0].Generation)
	schedule, _ := enrollmentKey(t)
	f.spec.Delegated = &epochfixture.DelegatedAdmission{PermissionSigner: e.scope.Signer, ScheduleSigner: schedule, Certificate: cert}
	f.spec.IssuanceAuthority = offline
	f.spec.NotBefore = time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	f.spec.NotAfter = f.spec.NotBefore.Add(time.Hour)
	e.node = f.spec.Nodes[0]
	e.node.NodeID = [32]byte{54}
	e.node.RoleDomain, e.node.Subrole = 2, 7
	_, e.node.PrivateKey = enrollmentKey(t)
	e.node.Endpoint, e.release = processfixture.ReserveCarrierAddress(t, routeFixtureBindHost, carrier)
	f.spec.Nodes = append(f.spec.Nodes, e.node)
	f.seedIdle = e.idle
	for i := range f.spec.Nodes {
		f.spec.Nodes[i].ValidFrom, f.spec.Nodes[i].ValidUntil = f.spec.NotBefore, f.spec.NotAfter
	}
}

func (e *installedEnrollment) prepareSigner(t *testing.T, network, issuer [32]byte, duty uint64) ([32]byte, []byte) {
	t.Helper()
	parent, err := os.MkdirTemp("/root", "ardents-enrollment-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(parent); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	e.root = filepath.Join(parent, "signer")
	prepared := e.runOperator(t, "prepare-permission-signer", fmt.Sprintf("%x", network), fmt.Sprintf("%x", issuer), fmt.Sprint(duty), e.root)
	request, err := os.ReadFile(filepath.Join(e.root, "delegation-request.bin"))
	if err != nil || prepared["request_sha256"] != fmt.Sprintf("%x", sha256.Sum256(request)) {
		t.Fatal("signer request commitment", err)
	}
	e.scope, err = admission.DecodePermissionSignerScope(request)
	if err != nil || e.scope.Network != network || e.scope.Issuer != issuer || e.scope.Duty != duty {
		t.Fatal("prepared signer binding", err)
	}
	offline, cert := endpointfixture.DelegateJourneyPermissionSigner(t, e.scope.Network, request, prepared["request_sha256"])
	if err := e.scope.VerifyDelegation(cert, offline[:]); err != nil {
		t.Fatal(err)
	}
	return offline, cert
}

func TestPermissionSignerPreparationWithOfflineCustody(t *testing.T) {
	e := installedEnrollment{binary: endpointfixture.RecoveryPinnedCommand(t, "ardents-next", "ARDENTS_RECOVERY_INSTANCE_SHA256")}
	e.prepareSigner(t, [32]byte{21}, [32]byte{22}, 23)
}

func (e *installedEnrollment) start(t *testing.T, f *networkAdmissionFixture, sharedLoopbackMiB uint64) {
	t.Helper()
	provisioning := filepath.Dir(e.root)
	reader := enrollmentFile(t, provisioning, "reader-registration.json", e.registrations["reader"])
	publisher := enrollmentFile(t, provisioning, "publisher-registration.json", e.registrations["publisher"])
	pins := e.runOperator(t, "inspect-permission-inputs", filepath.Join(e.root, "delegation-request.bin"), reader, publisher)
	for _, role := range []string{"reader", "publisher"} {
		digest := sha256.Sum256(e.registrations[role])
		if pins[role+"_sha256"] != hex.EncodeToString(digest[:]) {
			t.Fatal("registration differs from original participant", role)
		}
	}
	e.runOperator(t, "enroll-permission-inputs", e.root, reader, pins["reader_sha256"], publisher, pins["publisher_sha256"])
	clock, stop := networkfixture.StartObservedClock(t)
	t.Cleanup(stop)
	signed, err := epochfixture.BuildClosed(f.spec)
	if err != nil {
		t.Fatal(err)
	}
	state := networkfixture.SeedNetworkState(t, f.spec.NetworkID, [32]byte(f.spec.Authority.Public().(ed25519.PublicKey)), signed, clock, f.history...)
	dir := t.TempDir()
	spends := filepath.Join(dir, "spends")
	if err := os.Mkdir(spends, 0700); err != nil {
		t.Fatal(err)
	}
	cert := processfixture.RoleCertificate(t, e.node.PrivateKey)
	key, err := x509.MarshalPKCS8PrivateKey(e.node.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	crtPath := enrollmentFile(t, dir, "role.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyPath := enrollmentFile(t, dir, "role.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	plan := map[string]any{"network": state, "node_id": e.node.NodeID, "certificate": crtPath, "private_key": keyPath, "spend_root": spends, "permission_signer_root": e.root, "hosting_root": processfixture.ProcessBudgetWithCapacity(t, sharedLoopbackMiB), "work": hosting.Traffic{Tx: 2 << 20, Rx: 2 << 20}, "termination": hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	planFile := enrollmentFile(t, dir, "plan.json", raw)
	e.release()
	processfixture.StartRouteReceiver(t, e.binary, planFile)
}

func (e *installedEnrollment) runOperator(t *testing.T, operation string, args ...string) map[string]string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), e.binary, append([]string{"admission", operation}, args...)...)
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal("installed signer preparation", operation, err)
	}
	var report map[string]string
	if err := json.Unmarshal(raw, &report); err != nil || report["operation"] != "admission."+operation {
		t.Fatal("installed signer report", operation, err)
	}
	return report
}
