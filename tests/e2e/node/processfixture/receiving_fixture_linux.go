package processfixture

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
)

// AddReceivingFixtureNode adds a signed receiving duty on the Carrier and
// reserves its endpoint on that Carrier's protocol until the test releases it.
func AddReceivingFixtureNode(t testing.TB, spec *networkfixture.ClosedSpec, reservations map[[32]byte]func(), certificates map[[32]byte]tls.Certificate, carrier string, index, domain, subrole byte) {
	t.Helper()
	endpoint, release := reserveTopologyAddress(t, "127.0.0.1", carrier == epoch.CarrierClosedTCP)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(key) })
	id := [32]byte{index}
	reservations[id], certificates[id] = release, RoleCertificate(t, key)
	spec.Nodes = append(spec.Nodes, networkfixture.ClosedNode{
		RecordSpec: networkfixture.RecordSpec{NodeID: id, Generation: 9, ValidFrom: spec.NotBefore, ValidUntil: spec.NotAfter,
			Endpoint: endpoint, Carrier: carrier, Capability: 2, Capacity: 1, PrivateKey: key},
		RoleDomain: domain, Subrole: subrole,
	})
}
