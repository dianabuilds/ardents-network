//go:build linux

package command

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source/serving"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source/servingdeclaration"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	sourcefixture "github.com/dianabuilds/ardents-network/tests/e2e/source"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	networkinputs "github.com/dianabuilds/ardents-network/tests/networkfixture"
)

// Independent authorities remain test fixtures. State genuinely authenticates
// the signed material and owns its real durable root, Source and exposure.
func sourceStateCustodyFixture(t *testing.T) (string, servingdeclaration.ServingDeclaration) {
	t.Helper()
	spec, _, _ := networkinputs.PrepareNetworkGenesis(t, t.TempDir())
	bundle, err := networkfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	inputs := make([]string, 0, 4)
	for _, name := range []string{"plan", "certificate", "key", "ca"} {
		directory := filepath.Join(parent, name)
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		inputs = append(inputs, filepath.Join(directory, "input"))
	}
	clock, stopClock := networkinputs.StartObservedClock(t)
	t.Cleanup(stopClock)
	var pin [32]byte
	copy(pin[:], spec.Authority.Public().(ed25519.PublicKey))
	plan := servingdeclaration.ServingDeclaration{
		Network: &servingdeclaration.ServingNetwork{
			Root: filepath.Join(parent, "state"), NetworkID: spec.NetworkID,
			Authorities: [][32]byte{pin}, Threshold: 1, ProfileAuthority: pin, ClockObservationFile: clock,
		},
		ProcessProfile: "ardents-source-process-v1", ParticipationRoot: filepath.Join(parent, "participation"),
		Certificate: inputs[1], PrivateKey: inputs[2], ClientRoot: inputs[3],
	}
	config, err := (*state.AuthorityDeclaration)(plan.Network).Config()
	if err != nil {
		t.Fatal(err)
	}
	seed, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	_, accepted := seed.AcceptEpoch(t.Context(), bundle.Epoch.Raw, bundle.Epoch.Inputs, bundle.Epoch.Materials)
	if err := errors.Join(accepted, seed.Close()); err != nil {
		t.Fatal(err)
	}
	server, _, _, root, _, clientPin := sourcefixture.NativeTLS(t)
	plan.ClientPins = [][32]byte{clientPin}
	der, err := x509.MarshalPKCS8PrivateKey(server.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(der)
	for name, raw := range map[string][]byte{plan.Certificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate[0]}), plan.PrivateKey: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), plan.ClientRoot: root} {
		if err := os.WriteFile(name, raw, 0600); err != nil {
			t.Fatal(err)
		}
		clear(raw)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	plan.Address = listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inputs[0], raw, 0600); err != nil {
		t.Fatal(err)
	}
	return inputs[0], plan
}

// The running owner uses detached startup inputs. A new startup must read
// the files again and reject the missing credential.
func TestSourceUsesStartupConfigUntilRestart(t *testing.T) {
	path, plan := sourceStateCustodyFixture(t)
	config, err := serving.ReadConfig(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(plan.PrivateKey); err != nil {
		t.Fatal(err)
	}
	if len(config.Source.ServeClientRootPEM) == 0 {
		t.Fatal("missing original client authority")
	}
	owner, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err := owner.Current(); err != nil {
		t.Fatal("original Source lost its loaded configuration", err)
	}
	if _, err := serving.ReadConfig(t.Context(), path); err == nil {
		t.Fatal("restart accepted a missing private key")
	}
}

type sourceStateCloseReceipt struct {
	sourceLifetime
	joined chan error
}

func (s sourceStateCloseReceipt) Close() error {
	err := s.sourceLifetime.Close()
	s.joined <- err
	return err
}

func TestSourceCancelInterruptsRealStateWhileReadinessReportIsHeld(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		t.Run(map[bool]string{false: "joined", true: "completion-unavailable"}[unavailable], func(t *testing.T) {
			sourceHeldOriginalObservation(t, unavailable)
		})
	}
}

func sourceHeldOriginalObservation(t *testing.T, unavailable bool) {
	t.Helper()
	path, _ := sourceStateCustodyFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	config, err := serving.ReadConfig(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	admission, deny := context.WithCancel(ctx)
	defer deny()
	config.PermitWork = admission.Err
	owner, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	receipt := sourceStateCloseReceipt{owner, make(chan error, 1)}
	entered, release := make(chan struct{}), make(chan struct{})
	joined := make(chan error, 1)
	notice := sourceNotice{make(chan struct{})}
	go func() {
		joined <- serving.Supervise(ctx, receipt, deny, func(ctx context.Context, event serving.Event) error {
			if event.Phase == "listening" {
				close(entered)
				<-release
				return ctx.Err()
			}
			return Events(io.Discard, notice)(ctx, event)
		})
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	<-entered
	cancel()
	select {
	case err := <-receipt.joined:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("original cancellation waited for readiness output before State interruption")
	}
	if unavailable {
		<-notice.observed
		select {
		case <-joined:
			t.Fatal("unavailable notice returned original custody before held use joined")
		default:
		}
	}
	close(release)
	err = <-joined
	if unavailable {
		var terminal *serving.Terminal
		if !errors.As(err, &terminal) || terminal.FirstOwner != "completion" {
			t.Fatal("failed unavailable notice became success after actual use joined", err)
		}
	} else if err != nil {
		t.Fatal("ordinary joined cancellation became a new operational failure", err)
	}
}

func TestSourceFailedReadyOutputJoinsRealStateAndServingGuards(t *testing.T) {
	spec, _, _ := networkinputs.PrepareNetworkGenesis(t, t.TempDir())
	bundle, err := networkfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	clock, stopClock := networkinputs.StartObservedClock(t)
	defer stopClock()
	var key [32]byte
	copy(key[:], spec.Authority.Public().(ed25519.PublicKey))
	plan := state.AuthorityDeclaration{Root: filepath.Join(t.TempDir(), "state"), NetworkID: spec.NetworkID, Authorities: [][32]byte{key}, Threshold: 1, ProfileAuthority: key, ClockObservationFile: clock}
	config, err := plan.Config()
	if err != nil {
		t.Fatal(err)
	}
	seed, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	_, acceptErr := seed.AcceptEpoch(t.Context(), bundle.Epoch.Raw, bundle.Epoch.Inputs, bundle.Epoch.Materials)
	if err := errors.Join(acceptErr, seed.Close()); err != nil {
		t.Fatal(err)
	}
	server, _, _, root, _, pin := sourcefixture.NativeTLS(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	config.LocalRoleStateRoot = filepath.Join(t.TempDir(), "participation")
	admissionCtx, deny := context.WithCancel(t.Context())
	defer deny()
	config.PermitWork = admissionCtx.Err
	config.Source = source.Config{ServeAddress: address, ServeCertificate: server, ServeClientRootPEM: root, ServeClientKeyDigests: [][32]byte{pin}}
	owner, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := owner.Close(); err != nil {
			t.Error(err)
		}
	})
	snapshot, err := owner.Current()
	if err != nil {
		t.Fatal(err)
	}
	family := sha256.Sum256([]byte(snapshot.SourceFamily))
	assertConflict := func(want bool) {
		t.Helper()
		got, err := duty.ReadConflict(config.LocalRoleStateRoot, time.Now, snapshot.SourceNodeID, family)
		if err != nil || got != want {
			t.Fatal("original Source conflict differs", got, want, err)
		}
	}
	assertConflict(true)
	outputFailure := errors.New("failed actual command readiness output")
	if err := serving.Supervise(t.Context(), owner, deny, Events(failedSourceOutput{outputFailure}, io.Discard)); !errors.Is(err, outputFailure) {
		t.Fatal("output failure lost", err)
	}
	assertConflict(false)
	config.Source = source.Config{}
	config.PermitWork = nil
	reopened, err := state.Open(config)
	if err != nil {
		t.Fatal("original State root not physically released", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSourceCanceledCallerRefusesBeforePlanAccess(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code := Run(ctx, []string{"serve", filepath.Join(t.TempDir(), "absent-plan")}, io.Discard, io.Discard); code != 2 {
		t.Fatal(code)
	}
}
