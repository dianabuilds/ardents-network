//go:build linux && document_worker_installed

package endpoint_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/authorization"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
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
	var err error
	e.root, err = os.MkdirTemp("/root", "ardents-enrollment-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(e.root); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(e.root, 0700); err != nil {
		t.Fatal(err)
	}
	offline, key := enrollmentKey(t)
	signer, signingKey := enrollmentKey(t)
	schedule, _ := enrollmentKey(t)
	e.scope = admission.PermissionSignerScope{Network: f.spec.NetworkID, Issuer: f.spec.Nodes[0].NodeID, Duty: f.spec.Nodes[0].Generation, Signer: signer}
	request, err := e.scope.Encode()
	if err != nil {
		t.Fatal(err)
	}
	enrollmentFile(t, e.root, "delegation-request.bin", request)
	seed := signingKey.Seed()
	enrollmentFile(t, e.root, "permission-signer.seed", seed)
	clear(seed)
	cert, err := admission.DelegatePermissionSigner(e.scope, key)
	if err != nil {
		t.Fatal(err)
	}
	f.spec.Delegated = &epochfixture.DelegatedAdmission{PermissionSigner: signer, ScheduleSigner: schedule, Certificate: cert}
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

func (e *installedEnrollment) start(t *testing.T, f *networkAdmissionFixture, sharedLoopbackMiB uint64) {
	t.Helper()
	enroll := filepath.Join(e.root, "enrollments")
	if err := os.Mkdir(enroll, 0700); err != nil {
		t.Fatal(err)
	}
	first, guard, err := authorization.InitialHistory(e.scope, e.registrations["reader"], e.registrations["publisher"])
	if err != nil {
		t.Fatal(err)
	}
	for role, raw := range e.registrations {
		enrollmentFile(t, enroll, role+"-registration.json", raw)
	}
	enrollmentFile(t, enroll, "snapshot-0", first)
	enrollmentFile(t, enroll, "current", guard)
	enrollmentFile(t, enroll, "lock", []byte("lock"))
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
