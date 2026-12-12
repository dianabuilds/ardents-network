//go:build linux || darwin

package runtime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/admission/receiving"
	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network"
	"github.com/dianabuilds/ardents-network/internal/domain/route/ardp"
	"github.com/dianabuilds/ardents-network/internal/domain/route/receiver"
	"github.com/dianabuilds/ardents-network/internal/domain/route/role"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	roletls "github.com/dianabuilds/ardents-network/internal/domain/route/transport/tls"
	epochfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	"github.com/dianabuilds/ardents-network/tests/networkfixture"
)

type refusingReservationRole struct {
	*forwarding
	observe func() (network.RuntimeView, error)
}

func (r refusingReservationRole) current() (network.RuntimeView, error) {
	return r.observe()
}

// The handler isolates the post-Reserve recheck shared by the paid roles and
// Issuer bootstrap. It never grants Admission. The TLS channel, Hosting,
// Receiver.Close and Node completion all run their actual implementations.
func TestRefusedReservationReturnReachesNodeCompletion(t *testing.T) {
	for _, test := range []struct {
		name, cleanup, outcome string
		remaining              uint64
	}{
		{"returned", "", "canceled", 0},
		{"return-failed", "route", "failed", (32 << 20) + 64},
	} {
		t.Run(test.name, func(t *testing.T) {
			failure := test.remaining != 0
			signed, authority, certificate := reservationReceiverIdentity(t)
			root := filepath.Join(t.TempDir(), "provider")
			iface := "lo"
			if goruntime.GOOS == "darwin" {
				iface = "lo0"
			}
			err := hosting.Initialize(root, hosting.Policy{
				Provider: "fixture", Start: signed.Spec.NotBefore, End: signed.Spec.NotAfter,
				Unit: "MiB", Quantity: 512, Directions: "tx+rx", Interfaces: []string{iface}, LowWatermarkBytes: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := &forwarding{nodeLifetime: newNodeLifetime(ctx, authority, "Node", "", "", root)}
			refusal := errors.New("request refused after reservation")

			if err := f.openHosting(); err != nil {
				t.Fatal(err)
			}
			defer f.budget.Close()
			request := make(chan error, 1)
			pending := filepath.Join(root, "budget.pending")
			f.hooks = refusingReservationRole{f, func() (network.RuntimeView, error) {
				snapshot, err := f.budget.Observe(ctx)
				if err != nil {
					return network.RuntimeView{}, err
				}
				switch snapshot.ReservedBytes {
				case 0:
					return signed.State.CurrentRuntime()
				case (32 << 20) + 64:
					if failure {
						if err := os.WriteFile(pending, []byte("unfinished"), 0600); err != nil {
							return network.RuntimeView{}, err
						}
					}
					return network.RuntimeView{}, refusal
				default:
					return network.RuntimeView{}, errors.New("unexpected reserve at role recheck")
				}
			}}
			f.role, err = receiver.Listen(f.ctx, receiver.ReceiverConfig{
				Authority: authority, Certificate: certificate,
				Admit: func(ctx context.Context, c receiver.Channel, _ []byte) (receiving.Grant, error) {
					_, err := f.reserveForAdmission(ctx, admission.ForwardClass, c, hosting.Traffic{Tx: 32 << 20}, hosting.Traffic{Tx: 64})
					request <- err
					return receiving.Grant{}, err
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer f.role.Close()
			sendReservationRequest(t, ctx, authority)
			select {
			case err := <-request:
				if !errors.Is(err, refusal) || errors.Is(err, hosting.ErrUncertain) != failure {
					t.Fatalf("request: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("post-reservation recheck not reached")
			}
			cancel()
			f.stop()
			f.finish()
			physical := f.role.Close()
			result := f.closeResult()
			if errors.Is(physical, refusal) || errors.Is(result, refusal) || !errors.Is(result, context.Canceled) {
				t.Fatalf("Receiver=%v, Node=%v", physical, result)
			}
			first, cleanup := f.joinedFailureOwners()
			if errors.Is(result, hosting.ErrUncertain) != failure || errors.Is(physical, hosting.ErrUncertain) != failure || !failure && physical != nil {
				t.Fatalf("return failure=%t, Receiver=%v, Node=%v", failure, physical, result)
			}
			if first != "caller" || cleanup != test.cleanup || f.joinedOutcome() != test.outcome {
				t.Fatalf("first=%q cleanup=%q outcome=%q Receiver=%v Node=%v", first, cleanup, f.joinedOutcome(), physical, result)
			}
			if failure {
				// Remove only the injected marker to inspect the committed balance.
				if err := os.Remove(pending); err != nil {
					t.Fatal(err)
				}
			}
			reopened, err := hosting.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			state, err := reopened.Observe(t.Context())
			if err != nil || state.ReservedBytes != test.remaining {
				t.Fatalf("reopened reserve=%d, expected=%d: %v", state.ReservedBytes, test.remaining, err)
			}
		})
	}
}

func reservationReceiverIdentity(t *testing.T) (*networkfixture.SignedAdmission, role.Authority, tls.Certificate) {
	t.Helper()
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	signed := networkfixture.OpenSignedAdmission(t, func(spec *epochfixture.ClosedSpec) { spec.Nodes[1].Endpoint = socket.Addr().String() })
	member := signed.Spec.Nodes[1]
	view, err := signed.State.CurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	duty, err := view.RetainDuty(member.NodeID, view.ObservedAt())
	if err != nil {
		t.Fatal(err)
	}
	authority := role.Authority{Current: signed.State.CurrentRuntime, Duty: duty, Profile: view.ProfileBinding()}
	key := member.PrivateKey
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: signed.Spec.NotBefore, NotAfter: signed.Spec.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}

	return signed, authority, tls.Certificate{Certificate: [][]byte{cert}, PrivateKey: key}
}

func sendReservationRequest(t *testing.T, ctx context.Context, authority role.Authority) {
	t.Helper()
	end := time.Now().UTC().Truncate(time.Second).Add(10 * time.Second)
	h, err := authority.FreshHello(end, ardp.PurposeForwarding, false)
	if err != nil {
		t.Fatal(err)
	}
	m, err := authority.Member()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := roletls.OpenEndpoint(ctx, transport.ClosedRoleCarrierRequest{CarrierProfile: transport.ClosedCarrierTCP, Endpoint: m.Endpoint, ExpectedServer: m.PublicKey, Deadline: end})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(end); err != nil {
		t.Fatal(err)
	}
	hello, err := ardp.EncodeHello(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := ardp.WriteFrame(conn, ardp.Frame{Kind: ardp.KindHello, Body: hello}); err != nil {
		t.Fatal(err)
	}
	if err := ardp.WriteFrame(conn, ardp.ForwardingCredit(0)); err != nil {
		t.Fatal(err)
	}
	if credit, err := ardp.ReadFrame(conn); err != nil || credit.Kind != ardp.KindForwardingCredit {
		t.Fatal("receive capacity", credit.Kind, err)
	}
	body := make([]byte, 355)
	body[0] = byte(admission.ForwardClass)
	if err := ardp.WriteFrame(conn, ardp.Frame{Kind: ardp.KindAdmit, Body: body}); err != nil {
		t.Fatal(err)
	}
}

// Receiving must retain the delegated signer and short-cohort binding, even
// though the hourly holder projection deliberately refuses the same profile.
func TestReceivingOpensDelegatedProfile(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spec, _, _ := networkfixture.PrepareNetworkGenesis(t, dir)
	key := func() ([32]byte, ed25519.PrivateKey) {
		pub, secret, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { clear(secret) })
		return [32]byte(pub), secret
	}
	authorizer := spec.Nodes[0]
	authorizer.NodeID, authorizer.Subrole, authorizer.Endpoint = [32]byte{54}, 7, "127.0.0.1:4403"
	_, authorizer.PrivateKey = key()
	spec.Nodes = append(spec.Nodes, authorizer)
	offline, secret := key()
	signer, _ := key()
	schedule, _ := key()
	scope := admission.PermissionSignerScope{Network: spec.NetworkID, Issuer: spec.Nodes[0].NodeID, Duty: spec.Nodes[0].Generation, Signer: signer}
	cert, err := admission.DelegatePermissionSigner(scope, secret)
	if err != nil {
		t.Fatal(err)
	}
	spec.Delegated = &epochfixture.DelegatedAdmission{PermissionSigner: signer, ScheduleSigner: schedule, Certificate: cert}
	spec.IssuanceAuthority = offline
	spec.NotBefore = time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	spec.NotAfter = spec.NotBefore.Add(30 * time.Minute)
	spec.Keys = spec.Keys[:3]
	for i := range spec.Keys {
		spec.Keys[i].WindowStart = spec.NotBefore
	}
	for i := range spec.Nodes {
		spec.Nodes[i].ValidFrom, spec.Nodes[i].ValidUntil = spec.NotBefore, spec.NotAfter
	}
	bundle, err := epochfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	owner := networkfixture.OpenIndependentState(t, spec, bundle.Epoch.Digest)
	view, err := owner.CurrentRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if admission.FactsFromNetworkProfile(view.Profile()) != (admission.AuthorityFacts{}) {
		t.Fatal("hourly allocation admitted the delegated signer")
	}
	l := nodeLifetime{hooks: refusingReservationRole{observe: owner.CurrentRuntime}}
	for _, node := range spec.Nodes {
		m, err := view.Member(node.NodeID, view.ObservedAt())
		if err != nil {
			t.Fatal(err)
		}
		binding := receivingBinding(view, m)
		l.spendRoot = t.TempDir()
		for _, retained := range []bool{false, true} {
			if err := l.openReceiving(retained, binding); err != nil {
				t.Fatal(err)
			}
			if err := l.receiving.Close(); err != nil {
				t.Fatal(err)
			}
			l.receiving = nil
		}
		binding.DutyGeneration++
		if _, err := l.observeReceiving(binding); err == nil {
			t.Fatal("receiving accepted a substituted duty")
		}
	}
}
