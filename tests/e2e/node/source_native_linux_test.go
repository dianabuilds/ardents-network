//go:build linux && node_process_native

package node_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/network/epoch"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source"
	"github.com/dianabuilds/ardents-network/internal/domain/network/source/servingdeclaration"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	networkinputs "github.com/dianabuilds/ardents-network/tests/networkfixture"

	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	sourcefixture "github.com/dianabuilds/ardents-network/tests/e2e/source"
)

func launchNativeSource(t *testing.T, binary, plan string) *processfixture.NativeProcess {
	t.Helper()
	unit := fmt.Sprintf("ardents-source-%d-%d.service", os.Getpid(), time.Now().UnixNano())
	return processfixture.Launch(t, unit, "Source original diagnostic", "original Source stop unavailable",
		"--property=CPUQuota=100%", "--property=CPUQuotaPeriodSec=100ms", "--property=MemoryMax=1G", "--property=MemoryHigh=768M", "--property=TasksMax=256", "--property=LimitNOFILE=1024", "--property=RuntimeMaxSec=120s",
		"--setenv=GOMAXPROCS=1", "--setenv=GOMEMLIMIT=512MiB", "--", binary, "source", "serve", plan)
}

func TestNativeSourceAuthenticatedDistributionAndJoinedRetirement(t *testing.T) {
	nativeSourceWorkload(t, "")
}

func TestNativeSourceKeepsStartupInputs(t *testing.T) {
	for _, name := range []string{"plan", "certificate", "key", "ca"} {
		for _, fault := range []string{"replace", "mutate", "unlink", "access", "ancestor"} {
			t.Run(name+"/"+fault, func(t *testing.T) { nativeSourceWorkload(t, "input:"+name+":"+fault) })
		}
	}
}

func nativeSourceWorkload(t *testing.T, mode string) {
	binary := processfixture.PinnedCommand(t)
	spec, _, _ := networkinputs.PrepareNetworkGenesis(t, t.TempDir())
	bundle, err := networkfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	clock, closeClock := networkinputs.StartObservedClock(t)
	defer closeClock()
	networkPlan := networkinputs.SeedNetworkState(t, spec.NetworkID, [32]byte(spec.Authority[32:]), bundle, clock)
	server, client, unauthorized, root, serverPin, clientPin := sourcefixture.NativeTLS(t)
	cert, key := processfixture.WriteNativeCredential(t, server)
	rootPath := filepath.Join(t.TempDir(), "root.pem")
	if err := os.WriteFile(rootPath, root, 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	plan := servingdeclaration.ServingDeclaration{Network: (*servingdeclaration.ServingNetwork)(&networkPlan), ProcessProfile: servingdeclaration.ProcessProfile,
		ParticipationRoot: filepath.Join(t.TempDir(), "participation"), Address: address, Certificate: cert, PrivateKey: key, ClientRoot: rootPath, ClientPins: [][32]byte{clientPin}}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(t.TempDir(), "source-plan")
	if err := os.WriteFile(planPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	inputPins := make(map[string][32]byte)
	for _, path := range []string{planPath, cert, key, rootPath, clock} {
		bytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		inputPins[path] = sha256.Sum256(bytes)
		clear(bytes)
	}
	t.Logf("original Source configuration sha256=%x inputs=%d", inputPins[planPath], len(inputPins))
	run, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(run, binary, "source", "serve", planPath)
	var diagnostic bytes.Buffer
	command.Stderr = &diagnostic
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	joined := false
	defer func() {
		if !joined {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}()
	var ready map[string]string
	if err := json.NewDecoder(output).Decode(&ready); err != nil || ready["operation"] != "source.serve" || ready["phase"] != "listening" {
		t.Fatal("original Source startup", ready, err)
	}
	public := spec.Authority.Public().(ed25519.PublicKey)
	authorities := map[[32]byte]ed25519.PublicKey{sha256.Sum256(public): public}
	clientConfig := source.Config{Sources: [2]source.Source{
		{Address: address, ServerName: "source-native.test", Identity: [32]byte{71}, Family: "source-one", EndpointHandle: "source-one", RootPEM: root, LeafKeyDigest: serverPin},
		{Address: "127.0.0.1:9", ServerName: "unused.test", Identity: [32]byte{72}, Family: "source-two", EndpointHandle: "source-two", RootPEM: root, LeafKeyDigest: [32]byte{73}},
	}, ClientCertificate: client, VerificationClock: time.Now}
	fetch := func(config source.Config, message source.Message) (source.Message, error) {
		t.Helper()
		client, _, err := source.New(config, authorities)
		if err != nil {
			return source.Message{}, err
		}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		return client.Fetch(ctx, 0, message)
	}
	for _, operation := range []string{"latest", "by-digest"} {
		request := source.Message{Operation: operation, NetworkDigest: source.NetworkDigest(networkPlan.NetworkID)}
		if operation == "by-digest" {
			request.ObjectDigest = bundle.Epoch.Digest
		}
		response, err := fetch(clientConfig, request)
		if err != nil || response.Status != "ok" || response.ObjectDigest != bundle.Epoch.Digest {
			t.Fatal("genuine authenticated exchange", operation, response.Status, err)
		}
		decoded, err := source.DecodeBundle(response.Payload)
		if err != nil || !bytes.Equal(decoded.Epoch, bundle.Epoch.Raw) || len(decoded.Materials) != 1 || !bytes.Equal(decoded.Materials[0], bundle.Epoch.Materials[0]) {
			t.Fatal("canonical signed byte oracle differs", err)
		}
		verified, err := epoch.Verify(epoch.Policy{NetworkID: networkPlan.NetworkID, Authorities: authorities, Threshold: 1, Profile: "ardents-route-v3", Now: time.Now()}, decoded.Epoch, decoded.Inputs, decoded.Materials, true)
		if err != nil || verified.Header.Digest != bundle.Epoch.Digest {
			t.Fatal("independent new Epoch verification", err)
		}
	}
	for _, fault := range []string{"network", "digest", "index", "pin", "hostname", "ca", "client", "client-ca"} {
		t.Run(fault, func(t *testing.T) {
			config := clientConfig
			request := source.Message{Operation: "latest", NetworkDigest: source.NetworkDigest(networkPlan.NetworkID)}
			switch fault {
			case "network":
				request.NetworkDigest[0] ^= 1
			case "digest":
				request.Operation = "by-digest"
				request.ObjectDigest = [32]byte{99}
			case "index":
				request.MaterialIndex = 63
			case "pin":
				config.Sources[0].LeafKeyDigest[0] ^= 1
			case "hostname":
				config.Sources[0].ServerName = "wrong.test"
			case "ca":
				_, _, _, config.Sources[0].RootPEM, _, _ = sourcefixture.NativeTLS(t)
			case "client":
				config.ClientCertificate = unauthorized
			case "client-ca":
				_, config.ClientCertificate, _, _, _, _ = sourcefixture.NativeTLS(t)
			}
			response, err := fetch(config, request)
			if err == nil && response.Status == "ok" {
				t.Fatal("causal refusal missing", fault)
			}
			if (fault == "pin" || fault == "hostname" || fault == "ca") && !errors.Is(err, source.ErrAuthentication) {
				t.Fatal("wrong causal authentication class", err)
			}
		})
	}
	for _, fault := range []string{"malformed", "truncated"} {
		t.Run(fault, func(t *testing.T) {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(root) {
				t.Fatal("fixture CA absent")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			dialer := tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, RootCAs: pool, ServerName: "source-native.test", Certificates: []tls.Certificate{client}}}
			conn, err := dialer.DialContext(ctx, "tcp", address)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
				t.Fatal(err)
			}
			request := make([]byte, 77)
			copy(request, "BROKEN!!")
			if fault == "truncated" {
				request = request[:8]
			}
			if _, err := conn.Write(request); err != nil {
				t.Fatal(err)
			}
			if err := conn.(*tls.Conn).CloseWrite(); err != nil {
				t.Fatal(err)
			}
			var response [45]byte
			if _, err := io.ReadFull(conn, response[:]); err != nil {
				t.Fatal("actual framed refusal unavailable", err)
			}
			if string(response[:8]) != "ARDH3S1\x00" || response[8] != 3 || !bytes.Equal(response[9:], make([]byte, 36)) {
				t.Fatal("malformed request gained signed bytes", response)
			}
		})
	}
	// Healthy exchange after all refusals proves the controls did not merely
	// observe a dead listener or retire the original for peer-local errors.
	if response, err := fetch(clientConfig, source.Message{Operation: "latest", NetworkDigest: source.NetworkDigest(networkPlan.NetworkID)}); err != nil || response.Status != "ok" {
		t.Fatal("original Source lost after peer refusal", response.Status, err)
	}
	var restore func()
	if strings.HasPrefix(mode, "input:") {
		parts := strings.Split(mode, ":")
		path := map[string]string{"plan": planPath, "certificate": cert, "key": key, "ca": rootPath}[parts[1]]
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		switch parts[2] {
		case "replace":
			err = os.Rename(path, path+".original")
			if err == nil {
				err = os.WriteFile(path, original, 0600)
			}
			restore = func() {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".original", path); err != nil {
					t.Fatal(err)
				}
			}
		case "mutate":
			changed := bytes.Clone(original)
			changed[len(changed)-1] ^= 1
			err = os.WriteFile(path, changed, 0600)
			clear(changed)
		case "unlink":
			err = os.Remove(path)
		case "access":
			err = os.Chmod(path, 0400)
		case "ancestor":
			parent := filepath.Dir(path)
			err = os.Rename(parent, parent+".original")
			restore = func() {
				if err := os.Rename(parent+".original", parent); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		if restore == nil {
			restore = func() {
				if err := os.WriteFile(path, original, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
		if response, err := fetch(clientConfig, source.Message{Operation: "latest", NetworkDigest: source.NetworkDigest(networkPlan.NetworkID)}); err != nil || response.Status != "ok" || response.ObjectDigest != bundle.Epoch.Digest {
			t.Fatal("changed startup input interrupted authenticated serving", response.Status, err)
		}
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	err = command.Wait()
	joined = true
	var exited *exec.ExitError
	var terminal struct {
		Phase, Outcome string
	}
	expectedCode, expectedOutcome := 130, "canceled"
	if !errors.As(err, &exited) || exited.ExitCode() != expectedCode || json.Unmarshal(bytes.TrimSpace(diagnostic.Bytes()), &terminal) != nil || terminal.Phase != "joined" || terminal.Outcome != expectedOutcome {
		t.Fatal("original Source joined outcome", err, diagnostic.String())
	}
	if restore != nil {
		restore()
	}
	config, err := networkPlan.Config()
	if err != nil {
		t.Fatal(err)
	}
	// Exclusive genuine reopen checks actual root release, not PID/path absence.
	owner, err := state.Open(config)
	if err != nil {
		t.Fatal("original State lease not released", err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	for path, expected := range inputPins {
		bytes, err := os.ReadFile(path)
		if err != nil || sha256.Sum256(bytes) != expected {
			t.Fatal("original Source configuration bytes changed", err)
		}
		clear(bytes)
	}
}
