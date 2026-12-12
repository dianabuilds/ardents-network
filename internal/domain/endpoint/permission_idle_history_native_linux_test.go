//go:build linux && admission_authorization_native

package endpoint

import (
	"crypto/sha256"

	"net"

	"path/filepath"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	sourcefixture "github.com/dianabuilds/ardents-network/tests/e2e/source"
	epochfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	"github.com/dianabuilds/ardents-network/tests/networkfixture"
)

func configureIdleSources(t *testing.T, cfg *state.Config, history []epochfixture.ObservedEpoch) {
	t.Helper()
	client, pem, key, pin := sourcefixture.SourceCertificate(t, "idle-client", false)
	clear(key)
	cfg.LocalRoleStateRoot = cfg.Root + "-roles"
	for i, name := range []string{"idle-one.example", "idle-two.example"} {
		server, ca, key, serverPin := sourcefixture.SourceCertificate(t, name, true)
		clear(key)
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := listener.Addr().String()
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
		serving := *cfg
		serving.Source = source.Config{}
		serving.Root = filepath.Join(t.TempDir(), "network")
		serving.LocalRoleStateRoot = serving.Root + "-roles"
		networkfixture.SeedObservedHistory(t, serving, history)
		serving.Source.ServeAddress = address
		serving.Source.ServeCertificate = server
		serving.Source.ServeClientRootPEM = pem
		serving.Source.ServeClientKeyDigests = [][32]byte{pin}
		owner, err := state.OpenRetained(serving)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := owner.Close(); err != nil {
				t.Error(err)
			}
		})
		cfg.Source.Sources[i] = source.Source{Address: address, ServerName: name, Family: name, Identity: sha256.Sum256([]byte(name)), EndpointHandle: name, RootPEM: ca, LeafKeyDigest: serverPin}
	}
	cfg.Source.ClientCertificate = client
	cfg.Source.OrderSeed = sha256.Sum256([]byte("idle-source-order"))
}
