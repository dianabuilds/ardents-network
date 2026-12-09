package routeprocess_test

import (
	"crypto/ed25519"
	"crypto/sha256"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	networkinputs "github.com/dianabuilds/ardents-network/tests/networkfixture"
)

// TestRouteReceivesSignedQUICWithoutTCPFallback verifies that the receiver of a
// signed QUIC duty listens on UDP only. It reports listening while its UDP
// endpoint is bound, the TCP port of the same endpoint stays free, and stopping
// it releases the endpoint and every reservation. No peer is supplied here; the
// Route scenarios above carry the joined QUIC traffic.
func TestRouteReceivesSignedQUICWithoutTCPFallback(t *testing.T) {
	binary := buildNodeCommand(t)
	processfixture.WaitAdmissionHour(t)
	spec, issuerPlan, inventory := networkinputs.PrepareNetworkGenesis(t, processfixture.TempDir(t))
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	// Both sentinels hold one jointly bindable loopback endpoint until the
	// receiver starts: the Carrier selection may not take one for the other.
	udpReservation, err := net.ListenPacket("udp", tcp.Addr().String())
	if err != nil {
		t.Fatal("invalid environment: TCP/UDP endpoint unavailable", err)
	}
	defer udpReservation.Close()
	spec.Nodes[1].Endpoint = tcp.Addr().String()
	spec.Nodes[1].Carrier = epoch.CarrierClosedQUIC
	bundle, err := networkfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	networkinputs.PrepareIssuer(t, &issuerPlan, inventory, spec, bundle.Nodes[0], sha256.Sum256(bundle.Profile))
	clock, stopClock := networkinputs.StartObservedClock(t)
	defer stopClock()
	var authorityKey [32]byte
	copy(authorityKey[:], spec.Authority.Public().(ed25519.PublicKey))
	seed := func() state.AuthorityDeclaration {
		t.Helper()
		return networkinputs.SeedNetworkState(t, spec.NetworkID, authorityKey, bundle, clock)
	}
	networkPlan := seed()
	config, err := networkPlan.Config()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := state.OpenRetained(config)
	if err != nil {
		t.Fatal(err)
	}
	view, viewErr := owner.CurrentRuntime()
	member, memberErr := view.Member(spec.Nodes[1].NodeID, view.ObservedAt())
	duty, dutyErr := view.RetainDuty(spec.Nodes[1].NodeID, view.ObservedAt())
	closeErr := owner.Close()
	if memberErr != nil || dutyErr != nil || viewErr != nil || closeErr != nil || member.CarrierProfile != epoch.CarrierClosedQUIC {
		t.Fatal("signed QUIC duty", memberErr, dutyErr, viewErr, closeErr, member.CarrierProfile)
	}
	cert, key := processfixture.WriteNativeCredential(t, processfixture.RoleCertificate(t, spec.Nodes[1].PrivateKey))
	spendRoot := processfixture.TempDir(t)
	budgetRoot := processfixture.ProcessBudget(t)
	plan := map[string]any{"network": seed(), "node_id": member.NodeID, "spend_root": spendRoot, "hosting_root": budgetRoot,
		"certificate": cert, "private_key": key, "work": hosting.Traffic{Tx: 16 << 20, Rx: 16 << 20}, "termination": hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}}
	if err := udpReservation.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tcp.Close(); err != nil {
		t.Fatal(err)
	}
	peer := startRouteBootstrapPeer(t, binary, processfixture.WriteConfig(t, plan))
	if socket, err := net.ListenPacket("udp", member.Endpoint); err == nil {
		_ = socket.Close()
		t.Fatal("QUIC receiver left its UDP endpoint unbound")
	}
	probe, err := net.Listen("tcp", member.Endpoint)
	if err != nil {
		t.Fatal("QUIC receiver also took the TCP port", err)
	}
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(spendRoot, "closed-token-spends")); err != nil {
		t.Fatal("QUIC receiver opened no receiving history", err)
	}
	finishRouteJoinPeers(t, []*routeBootstrapPeer{peer}, []string{budgetRoot})
	socket, err := net.ListenPacket("udp", member.Endpoint)
	if err != nil {
		t.Fatal("stopped QUIC receiver retained its UDP endpoint", err)
	}
	if err := socket.Close(); err != nil {
		t.Fatal(err)
	}
	owner, err = state.OpenRetained(config)
	if err != nil {
		t.Fatal(err)
	}
	after, err := owner.CurrentRuntime()
	if err == nil {
		err = after.MatchDuty(duty, after.ObservedAt())
	}
	closeErr = owner.Close()
	if err != nil || closeErr != nil {
		t.Fatal("QUIC receiver changed Network duty", err, closeErr)
	}
}
