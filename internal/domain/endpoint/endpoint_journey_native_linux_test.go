//go:build linux && endpoint_pair_native

package endpoint_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/application/administration"
	"github.com/dianabuilds/ardents-network/internal/domain/admission"
	"github.com/dianabuilds/ardents-network/internal/domain/publication"
	"github.com/dianabuilds/ardents-network/internal/domain/route/transport"
	endpointfixture "github.com/dianabuilds/ardents-network/tests/e2e/endpoint"
)

// This native qualification proves the two-Endpoint platform-led document journey
// between TWO separately admitted Ubuntu/systemd managers (#391 S2.2), building
// on the S2.1 nspawn launch foundation. The controller keeps one shared fixture
// route network (Forwarding/Descriptor Store/Introduction/JOIN/Responder/Issuer
// receivers on the shared host loopback) and the signing authority; each guest
// independently provisions and platform-led-launches its own dual-role Endpoint
// (no root ACK), authenticates the public signed Network through its own State,
// and obtains separately approved permissions. The publisher guest publishes a
// snapshot through real REGISTER/Store ACK and exposes an accepting Link; the
// reader guest resolves the Descriptor, joins and reads the exact document bytes through
// its actual AAI3 listener. Withdrawal retires the Link; a platform-led restart
// reaches Service readiness again under a new InvocationID with the same
// immutable selection and retained durable floors.
//
// It is component/acceptance evidence with fixture Release/Network authority for
// two independently admitted managers. It is NOT the whole-host two-participant
// privacy qualification. The cross-host controller also checks Descriptor
// refresh. QUIC pre-effect refusal and full containment remain separate. The
// transitional guarded-start/ACK/recovery orchestration is neither exercised nor
// retired (ADR-0125 D6).

// TestNativeEndpointRealHostPublication proves platform-led publication on ONE
// real dual-role Endpoint installed directly on the admitted host manager (no
// container). It is the real-host de-risk for the finite blind-token batch
// deadline that the shared nspawn VPS could not meet: a single manager publishes
// a snapshot through real REGISTER/Store ACK, obtains the canonical accepting
// Link and withdraws, all within the product publication deadlines. The
// cross-Endpoint read is deliberately not exercised here: the receiving fixture
// requires a separate reader participant (pair topology), so the full
// publish/link/read journey belongs to the two-manager qualification. Component
// evidence with fixture authority; not the two-manager privacy qualification.
func TestNativeEndpointRealHostPublication(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("real-host publication qualification requires a root driver")
	}
	carrier := string(transport.ClosedCarrierTCP)
	f, _ := installedServiceNetwork(t, carrier)
	network := endpointfixture.BuildSignedNetwork(t, f.spec)
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	tag := hex.EncodeToString(nonce[:6])
	base := filepath.Join("/var/lib/ardents", "rh-"+tag)
	etcDir := filepath.Join("/etc/ardents", "rh-"+tag)
	// The real host manager retains no fixture state between runs: remove the
	// account, units, fixed resources and roots so a repeat (-count=2) provisions
	// fresh, exactly as the nspawn guests are terminated per run.
	t.Cleanup(func() {
		_ = exec.Command("systemctl", "stop", "ardents-endpoint.service", "ardents-text-reader.socket", "ardents-text-publisher.socket").Run()
		_ = exec.Command("pkill", "-9", "-f", "ardents-linux-amd64").Run()
		_ = exec.Command("pkill", "-9", "-f", "ardents-text").Run()
		for _, path := range []string{
			"/etc/systemd/system/ardents-endpoint.service",
			"/etc/systemd/system/ardents-text-reader@.service",
			"/etc/systemd/system/ardents-text-publisher@.service",
			"/etc/systemd/system/ardents-text-reader.socket",
			"/etc/systemd/system/ardents-text-publisher.socket",
			"/usr/share/polkit-1/rules.d/50-ardents-text.rules",
			"/etc/systemd/system/ardents-reader-lifetime@.service",
			"/etc/systemd/system/ardents-publisher-lifetime@.service",
			"/usr/lib/ardents/worker-lifetime",
			"/usr/lib/sysusers.d/ardents-worker-lifetime.conf",
			"/usr/lib/tmpfiles.d/ardents-text.conf",
			"/etc/ardents/text-worker-artifact.json",
		} {
			_ = os.Remove(path)
		}
		_ = os.RemoveAll("/usr/lib/ardents/text-worker-root")
		_ = os.RemoveAll("/run/ardents-text")
		_ = exec.Command("systemctl", "daemon-reload").Run()
		_ = exec.Command("systemctl", "reset-failed", "ardents-endpoint.service").Run()
		_ = exec.Command("bash", "-c", "systemctl list-units --all 'ardents-text-*' --plain --no-legend | awk '{print $1}' | xargs -r systemctl reset-failed").Run()
		_ = exec.Command("userdel", "-f", "ardents-endpoint").Run()
		_ = exec.Command("groupdel", "ardents-endpoint").Run()
		_ = os.RemoveAll(base)
		_ = os.RemoveAll(etcDir)
	})
	approve := func(approvalBase, role string, request []byte) []byte {
		return installedServiceApproval(t, approvalBase, role, request, f)
	}
	body := []byte("one platform-led request on a real admitted host manager\n")
	exercise := func(p endpointfixture.JourneyParticipant) {
		socket := filepath.Join(p.Base, "administration", "socket")
		path := filepath.Join(t.TempDir(), "snapshot-input")
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), administration.SnapshotTimeout)
		err := administration.PublishLocal(ctx, socket, path)
		cancel()
		if err != nil {
			endpointfixture.DumpJourneyJournal(t)
			t.Fatal("real-host installed Snapshot", err)
		}
		ctx, cancel = context.WithTimeout(t.Context(), 15*time.Second)
		link, err := administration.RequestPublishedLink(ctx, socket)
		cancel()
		if err != nil || link == "" {
			t.Fatal("real-host committed Link", err)
		}
		if _, _, err := publication.ParseTargetLink(link); err != nil {
			t.Fatal("real-host canonical Link", err)
		}
		ctx, cancel = context.WithTimeout(t.Context(), 15*time.Second)
		_, err = administration.Request(ctx, socket, administration.Withdraw)
		cancel()
		if err != nil {
			t.Fatal("real-host withdrawal", err)
		}
		ctx, cancel = context.WithTimeout(t.Context(), 15*time.Second)
		link, err = administration.RequestPublishedLink(ctx, socket)
		cancel()
		if err == nil || link != "" {
			t.Fatal("withdrawn real-host publisher still exposes a Link")
		}
		t.Log("real-host platform-led publish/link/withdraw completed within the finite publication deadlines")
	}
	endpointfixture.RunJourneyParticipant(t, commandBuild.Binary(t), base, etcDir, network, false, approve, nil, exercise)
}

// TestNativeEndpointPlatformLedJourney is the outer controller. It provisions two
// separately admitted managers (S2.1 nspawn foundation), keeps the shared fixture
// route network and signing authority, and coordinates the publish/link/read/
// withdraw/restart journey over the local fixture channel.
func TestNativeEndpointPlatformLedJourney(t *testing.T) {
	runNativeEndpointPlatformLedJourney(t, false, nil, false)
}

func TestNativeInstalledEndpointByteStream(t *testing.T) {
	runNativeEndpointPlatformLedJourney(t, true, nil, false)
}

// Both installed drivers allow the original ten-minute publication to report
// its own outcome, plus setup and joined cleanup outside that product lifetime.
const fullInstalledJourneyParticipantTimeout = 12 * time.Minute

const restartedPublicationBytes = 1 << 20

func transferJourneyEvidence(streams *[2]endpointfixture.JourneyStream, profile installedFileProfile) *installedReceiverEvidence {
	if streams == nil {
		return nil
	}
	// Fixture receivers meter the same loopback interface. Each of six
	// payload legs can contribute to both Tx and Rx. Allow framing and
	// control traffic on top of that aggregate. Two diagnostic TCP reference
	// transfers add at most four loopback-counter bytes per payload byte.
	const mib = 1 << 20
	// The receivers keep one Hosting history across process restarts.
	// A second read is additional work. A replacement Attachment continues
	// the original read and must not count the file twice.
	payload := uint64(streams[0].Bytes + streams[1].Bytes)
	if profile.restartReader {
		payload += uint64(streams[0].Bytes)
	} else if profile.restart {
		payload += restartedPublicationBytes
	}
	return &installedReceiverEvidence{
		recovery:          &installedRecoverySpends{},
		sharedLoopbackMiB: 100 + (20*payload+mib-1)/mib,
	}
}

// Use the same offered traffic on the local manager pair and across hosts.
func continuationDuplex(replyRate int64) [2]endpointfixture.JourneyStream {
	size := int64(admission.ForwardClass.ByteLimit()) + (1 << 20)
	return [2]endpointfixture.JourneyStream{{Bytes: size, Seed: 1}, {Bytes: size, Seed: 2, BytesPerSecond: replyRate}}
}

func continuationFile() [2]endpointfixture.JourneyStream {
	size := int64(admission.ForwardClass.ByteLimit()) + (1 << 20)
	return [2]endpointfixture.JourneyStream{{Bytes: size, Seed: 3}, {}}
}

func TestNativeEndpointLargeTransferInstalledPair(t *testing.T) {
	t.Run("bidirectional", func(t *testing.T) {
		streams := continuationDuplex(512 << 10)
		runNativeEndpointPlatformLedJourney(t, true, &streams, false)
	})
	t.Run("bidirectional-unpaced", func(t *testing.T) {
		streams := continuationDuplex(0)
		runNativeEndpointPlatformLedJourney(t, true, &streams, false)
	})
	t.Run("published-binary-file", func(t *testing.T) {
		streams := continuationFile()
		runNativeEndpointPlatformLedJourney(t, true, &streams, true)
	})
}

func runNativeEndpointPlatformLedJourney(t *testing.T, byteStream bool, streams *[2]endpointfixture.JourneyStream, filePublication bool) {
	if os.Geteuid() != 0 {
		t.Fatal("endpoint platform-led journey qualification requires a root driver")
	}
	for _, tool := range []string{"systemd-nspawn", "machinectl", "debootstrap", "cp", "systemd-run"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("invalid environment: %s unavailable: %v", tool, err)
		}
	}
	if out, err := exec.Command("stat", "-fc", "%T", "/sys/fs/cgroup").Output(); err != nil || strings.TrimSpace(string(out)) != "cgroup2fs" {
		t.Fatalf("invalid environment: host cgroup v2 required: %v: %s", err, out)
	}
	repoRoot := endpointfixture.RepositoryRoot(t)
	goRoot := endpointfixture.GoEnv(t, "GOROOT")
	modCache := endpointfixture.GoEnv(t, "GOMODCACHE")
	buildCache := endpointfixture.GoEnv(t, "GOCACHE")
	base := endpointfixture.EnsurePairBaseRootfs(t)
	carrier := string(transport.ClosedCarrierTCP)
	evidence := transferJourneyEvidence(streams, installedFileProfile{})
	f, _ := installedServiceNetwork(t, carrier, evidence)
	network := endpointfixture.BuildSignedNetwork(t, f.spec)
	guestBinary := journeyCompileParticipant(t, repoRoot)
	// Prebuild the canonical consumer and static worker on the host so the guests
	// do not repeat Go builds under shared-host load; the publication deadlines
	// are finite and must not be weakened to absorb build contention.
	nextBinary, workerBinary, lifetimeBinary := journeyPrebuildBinaries(t, repoRoot)
	participantTimeout := 6 * time.Minute
	if streams != nil {
		participantTimeout = fullInstalledJourneyParticipantTimeout
	}
	runID := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	var guests [2]*endpointfixture.PairGuest
	for i, label := range []string{"pub", "read"} {
		guests[i] = endpointfixture.BootPairGuest(t, base, runID, label, goRoot, repoRoot, modCache, buildCache)
	}
	endpointfixture.VerifyDistinctManagers(t, guests[:])
	if byteStream && streams == nil {
		// Both Ubuntu guests are already booted and independently identified.
		// Exercise a real reader and confined worker without a distribution label.
		if err := os.Remove(filepath.Join(guests[1].Rootfs(), "usr/lib/os-release")); err != nil {
			t.Fatal(err)
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	stopListener := context.AfterFunc(t.Context(), func() { _ = listener.Close() })
	defer stopListener()
	var peers [2]net.Conn
	var commands [2]*exec.Cmd
	var outputs [2]bytes.Buffer
	var joined [2]bool
	t.Cleanup(func() {
		for _, peer := range peers {
			if peer != nil {
				_ = peer.Close()
			}
		}
		for i, command := range commands {
			if command != nil && !joined[i] {
				if err := command.Wait(); err != nil {
					t.Errorf("journey guest cleanup: %v\n%s", err, outputs[i].String())
				}
			}
		}
	})
	exchange := func(index int, command endpointfixture.PairMessage) endpointfixture.PairMessage {
		return endpointfixture.ExchangeJourneyCommand(t, peers[index], index, command)
	}
	// Start and admit one participant at a time so the publication issuance runs
	// with the host's full resources: the finite blind-token batch deadlines are
	// product bounds and must not be weakened to absorb concurrent-guest load.
	var declared [2][3]string
	startAdmit := func(i int, role string) [3]string {
		var nonce [32]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			t.Fatal(err)
		}
		guest := guests[i]
		journeyCopyIntoGuest(t, guestBinary, filepath.Join(guest.Rootfs(), "root", "journey.test"))
		journeyCopyIntoGuest(t, nextBinary, filepath.Join(guest.Rootfs(), "root", "ardents-next"))
		journeyCopyIntoGuest(t, lifetimeBinary, filepath.Join(guest.Rootfs(), "root", "ardents-worker-lifetime"))
		journeyCopyIntoGuest(t, workerBinary, filepath.Join(guest.Rootfs(), "root", "ardents-document-worker"))
		// Keep the mutable root short: the application/administration Unix socket
		// paths below it must fit the kernel sun_path bound (108 bytes).
		guestRoot := filepath.Join("/var/lib/ardents", "journey-"+hex.EncodeToString(nonce[:6]))
		script := fmt.Sprintf("cd %s/tests/e2e/endpointinstalled && /root/journey.test -test.run='^TestNativeEndpointPlatformLedJourneyParticipant$' -test.v -test.timeout=%s", repoRoot, participantTimeout)
		command := exec.Command("systemd-run", "-M", guest.Name(), "--pipe", "--quiet",
			"--setenv=PATH=/usr/local/go/bin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
			"--setenv=GOTOOLCHAIN=local",
			"--setenv=GOMODCACHE="+modCache,
			"--setenv=GOCACHE="+buildCache,
			"--setenv=GOFLAGS=-buildvcs=false",
			"--setenv=ARDENTS_PREBUILT_NEXT=/root/ardents-next",
			"--setenv=ARDENTS_PREBUILT_WORKER_LIFETIME=/root/ardents-worker-lifetime",
			"--setenv=ARDENTS_PREBUILT_DOCUMENT_WORKER=/root/ardents-document-worker",
			"--setenv="+endpointfixture.JourneyRootEnv+"="+guestRoot,
			"--setenv="+endpointfixture.JourneyRoleEnv+"="+role,
			"--setenv="+endpointfixture.JourneyNonceEnv+"="+hex.EncodeToString(nonce[:]),
			"--setenv="+endpointfixture.JourneyAddressEnv+"="+listener.Addr().String(),
			"/bin/bash", "-c", script)
		command.Stdout, command.Stderr = &outputs[i], &outputs[i]
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		commands[i] = command
		if tcp, ok := listener.(*net.TCPListener); ok {
			_ = tcp.SetDeadline(time.Now().Add(90 * time.Second))
		}
		conn, err := listener.Accept()
		if err != nil {
			t.Fatalf("journey participant %s did not connect: %v\n%s", role, err, outputs[i].String())
		}
		peers[i] = conn
		_ = conn.SetDeadline(time.Now().Add(participantTimeout))
		hello := endpointfixture.ReceivePairMessage(t, conn)
		if hello.Operation != "hello" || hello.Role != role || hello.Nonce != hex.EncodeToString(nonce[:]) {
			t.Fatal("foreign journey fixture client")
		}
		endpointfixture.SendPairMessage(t, conn, endpointfixture.PairMessage{Operation: "network", Network: &network, LargeTransfer: streams != nil})
		approvalRoot := filepath.Join(t.TempDir(), role)
		if err := os.MkdirAll(approvalRoot, 0700); err != nil {
			t.Fatal(err)
		}
		admitted := endpointfixture.AdmitJourneyParticipant(t, conn, func(role string, request []byte) []byte {
			return installedServiceApproval(t, approvalRoot, role, request, f)
		})
		declared[i] = admitted.Principals
		return admitted.Original
	}
	body := bytes.Repeat([]byte("one platform-led document across independently admitted managers\n"), 600)
	identities := [2][3]string{}
	identities[0] = startAdmit(0, "publisher")
	publishOperation := "publish"
	if byteStream {
		publishOperation = "stream-publish"
		body = bytes.Repeat([]byte{0, 255, 128, 7}, 8192)
	}
	publish := endpointfixture.PairMessage{Operation: publishOperation, Body: body}
	if streams != nil {
		publish.Body, publish.Stream = nil, &streams[0]
		if filePublication {
			publish.Operation = "file-publish"
		}
	}
	identities[1] = startAdmit(1, "reader")
	if identities[0][1] == identities[1][1] {
		t.Fatal("participants share a manager invocation")
	}
	for j := range declared[0] {
		if declared[0][j] == "" || declared[1][j] == "" || declared[0][j] == declared[1][j] {
			t.Fatal("participants share a declared principal")
		}
	}
	var directBefore [2]float64
	if streams != nil {
		directBefore = measureJourneyTCP(t, peers[0], *streams, "before")
	}
	publication := exchange(0, publish)
	if publication.Link == "" {
		t.Fatal("installed publisher supplied no Link")
	}
	if byteStream {
		if !filePublication && !strings.HasSuffix(publication.Link, "\n") {
			t.Fatal("stream publisher did not supply the CLI Link line")
		}
		sent := bytes.Repeat([]byte{129, 0, 254, 3, 5}, 5000)
		request := endpointfixture.PairMessage{Operation: "stream-connect", Link: publication.Link, Body: sent}
		if streams != nil {
			request.Body, request.Stream = nil, &streams[1]
		}
		var before [2]uint64
		if streams != nil {
			before = sampleTransferRSS(t, exchange, identities)
		}
		started := time.Now()
		read := exchange(1, request)
		if read.Failure != "" && read.Proof != nil {
			logJourneyTiming(t, "interrupted Reader", read.Timing)
			t.Logf("installed Reader failed after receiving %d bytes: %s", read.Proof.Bytes, read.Failure)
		}
		transferDuration := time.Since(started)
		results := []endpointfixture.PairMessage{read}
		if filePublication {
			withdrawn := exchange(0, endpointfixture.PairMessage{Operation: "withdraw"})
			if withdrawn.Original != identities[0] {
				t.Fatal("file was withdrawn by a different invocation")
			}
			if withdrawn.Failure != "" {
				t.Fatalf("installed file withdrawal failed: %s", withdrawn.Failure)
			}
		} else {
			results = append(results, exchange(0, endpointfixture.PairMessage{Operation: "stream-result"}))
		}
		var directAfter [2]float64
		if streams != nil {
			directAfter = measureJourneyTCP(t, peers[0], *streams, "after")
		}
		for i, result := range results {
			logJourneyTiming(t, fmt.Sprintf("Ardents direction %d", i), result.Timing)
			if result.Failure != "" || result.Original != identities[1-i] {
				var received int64
				if result.Proof != nil {
					received = result.Proof.Bytes
				}
				t.Fatalf("installed stream direction %d failed or changed invocation after %d bytes: %s", i, received, result.Failure)
			}
			if streams == nil {
				if !bytes.Equal(result.Body, [][]byte{body, sent}[i]) {
					t.Fatal("installed byte-stream exchange changed bytes")
				}
				continue
			}
			expected := endpointfixture.NewJourneyStreamOutput()
			if _, err := io.Copy(expected, streams[i].Reader()); err != nil {
				t.Fatal(err)
			}
			if result.Proof == nil || *result.Proof != expected.Proof() || len(result.Body) != 0 {
				t.Fatalf("installed stream direction %d differs: observed %+v, expected %+v", i, result.Proof, expected.Proof())
			}
			logJourneyRatio(t, i, result.Timing, directBefore[i], directAfter[i], streams[i].BytesPerSecond)
		}
		if streams != nil && !filePublication && streams[1].BytesPerSecond > 0 && transferDuration <= 60*time.Second {
			t.Fatalf("installed local-pair stream completed within the old Reader window: %s", transferDuration)
		}
		if streams != nil {
			t.Logf("authenticated CLI transfer: reader received %d bytes, sent %d bytes in %s (%.2f MiB/s combined)", streams[0].Bytes, streams[1].Bytes, transferDuration, float64(streams[0].Bytes+streams[1].Bytes)/(1<<20)/transferDuration.Seconds())
			logTransferRSS(t, before, sampleTransferRSS(t, exchange, identities))
		}
		for i := range peers {
			exchange(i, endpointfixture.PairMessage{Operation: "finish"})
			err := commands[i].Wait()
			joined[i] = true
			if err != nil {
				t.Fatalf("byte-stream participant did not join: %v: %s", err, &outputs[i])
			}
		}
		if evidence != nil {
			requireTransferAccounting(t, evidence.recovery, streams[0].Bytes+streams[1].Bytes)
		}
		t.Log("two independently admitted installed Endpoints exchanged byte-equal data in both directions via the public CLI")
		return
	}
	read := exchange(1, endpointfixture.PairMessage{Operation: "read", Link: publication.Link})
	if !bytes.Equal(read.Body, body) {
		t.Fatal("installed reader returned different Application bytes")
	}
	exchange(0, endpointfixture.PairMessage{Operation: "withdraw"})
	for i := range peers {
		restartRoot := filepath.Join(t.TempDir(), "restart-"+[]string{"publisher", "reader"}[i])
		if err := os.MkdirAll(restartRoot, 0700); err != nil {
			t.Fatal(err)
		}
		response := endpointfixture.RestartJourneyParticipant(t, peers[i], func(role string, request []byte) []byte {
			return installedServiceApproval(t, restartRoot, role, request, f)
		})
		if response.Original[1] == identities[i][1] {
			t.Fatal("platform-led restart reused the original invocation")
		}
		_ = peers[i].Close()
		peers[i] = nil
		waitErr := commands[i].Wait()
		joined[i] = true
		t.Log(outputs[i].String())
		if waitErr != nil {
			t.Fatal("journey participant did not join", waitErr)
		}
	}
	t.Log("two independent platform-led admissions, one actual AAI3 document exchange, exact response, owning withdrawal and restart continuity completed")
}

func journeyCopyIntoGuest(t *testing.T, source, destination string) {
	t.Helper()
	raw, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destination, raw, 0555); err != nil {
		t.Fatal(err)
	}
}

func journeyPrebuildBinaries(t *testing.T, repoRoot string) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	build := func(name, source string) string {
		path := filepath.Join(dir, name)
		cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-w", "-o", path, source)
		cmd.Dir = repoRoot
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("prebuild %s: %v: %s", name, err, out)
		}
		return path
	}
	return build("ardents-next", "./cmd/ardents-next"), build("ardents-document-worker", "./internal/application/filetransfer/worker"), build("ardents-worker-lifetime", "./cmd/ardents-worker-lifetime")
}

func journeyCompileParticipant(t *testing.T, repoRoot string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "journey.test")
	cmd := exec.CommandContext(t.Context(), "go", "test", "-c", "-tags=endpoint_pair_native,document_worker_installed",
		"-trimpath", "-buildvcs=false", "-ldflags=-w", "-o", path, "./tests/e2e/endpointinstalled")
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile journey participant: %v: %s", err, out)
	}
	return path
}

const (
	crossHostBindEnv      = "ARDENTS_XH_BIND_HOST"
	crossHostPublisherEnv = "ARDENTS_XH_PUBLISHER_SSH"
	crossHostKeyEnv       = "ARDENTS_XH_SSH_KEY"
)

// TestNativeEndpointCrossHostJourney is the cross-host controller for the
// two-Endpoint platform-led document journey (#391 S2.2). It runs as root on the
// reader/controller host and keeps the shared fixture route network and signing
// authority there: routeFixtureBindHost is lifted from loopback to the
// controller's reachable address BEFORE the fixture network is created, so the
// signed epoch advertises receivers that the remote publisher can dial (the
// Endpoint runtime only opens outbound role connections; no participant listens
// for cross-host traffic). The publisher participant runs on a second real
// admitted host manager over SSH; the reader participant runs locally. Both
// reuse the unchanged platform-led participant and receive only public signed
// Network material and actual permission requests/responses over the fixture
// channel. The controller approves each permission with the fixture authority
// and coordinates publish → accepting Link → byte-equal read → withdraw →
// platform-led restart continuity on both hosts (new InvocationID, retained
// immutable selection, fresh permission re-bootstrap and Service readiness), then
// joins both participants and restores both hosts to their pre-run state. A
// restart erases the volatile holder and retires the prior permission handover;
// the fixture authority re-approves the fresh invocation's request. Restart
// proves readiness continuity, not publication continuity.
//
// Environment: ARDENTS_XH_BIND_HOST (controller address reachable from the
// publisher; must be a local interface address), ARDENTS_XH_PUBLISHER_SSH (SSH
// target such as root@host) and optional ARDENTS_XH_SSH_KEY (private key for
// that target). Missing privileges, tools, residual installed state or an
// unreachable fixture path are invalid environments, never a passing skip.
//
// Component/acceptance evidence with fixture Release/Network authority for two
// independently admitted real host managers; NOT the whole-host two-participant
// privacy qualification. The transitional guarded-start/ACK/recovery
// orchestration is neither exercised nor retired (ADR-0125 D6).
func TestNativeEndpointCrossHostJourney(t *testing.T) {
	runNativeEndpointCrossHostJourney(t, nil, false)
}

func TestNativeInstalledEndpointByteStreamContinuation(t *testing.T) {
	streams := continuationDuplex(512 << 10)
	runNativeEndpointCrossHostJourney(t, &streams, false)
}

func TestNativeInstalledEndpointUnpacedDuplexContinuation(t *testing.T) {
	streams := continuationDuplex(0)
	runNativeEndpointCrossHostJourney(t, &streams, false)
}

// Same simultaneous unpaced two-way 33 MiB payload as the TCP continuation on
// the QUIC Carrier, with the same direct TCP controls before and after.
func TestNativeInstalledEndpointUnpacedDuplexContinuationQUIC(t *testing.T) {
	streams := continuationDuplex(0)
	runCrossHostJourney(t, &streams, false, installedFileProfile{carrier: transport.ClosedCarrierQUIC})
}

func TestNativeInstalledEndpointBinaryFileContinuation(t *testing.T) {
	streams := continuationFile()
	runCrossHostJourney(t, &streams, true, installedFileProfile{carrier: transport.ClosedCarrierTCP})
}

func TestNativeInstalledEndpointBinaryFileContinuationQUIC(t *testing.T) {
	streams := continuationFile()
	runCrossHostJourney(t, &streams, true, installedFileProfile{carrier: transport.ClosedCarrierQUIC})
}

// Uses the same generated bytes, direction, and installed Route as the file
// scenario. The publishing CLI feeds the protected stream directly.
func TestNativeInstalledEndpointUnidirectionalByteStream(t *testing.T) {
	streams := continuationFile()
	runNativeEndpointCrossHostJourney(t, &streams, false)
}

func runNativeEndpointCrossHostJourney(t *testing.T, streams *[2]endpointfixture.JourneyStream, filePublication bool) {
	runCrossHostJourney(t, streams, filePublication, installedFileProfile{carrier: transport.ClosedCarrierTCP})
}

type installedFileProfile struct {
	online        bool
	idle          bool
	restart       bool
	restartReader bool
	outputRate    int64
	carrier       transport.CarrierProfile
	rollover      *installedPermissionRollover
	loss          *installedFileAttachmentLoss
}

func TestNativeInstalledAutomaticAdmissionFile(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			streams := continuationFile()
			runCrossHostJourney(t, &streams, true, installedFileProfile{carrier: carrier, online: true, idle: true})
		})
	}
}

func TestNativeInstalledAutomaticAdmissionReaderRestart(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			streams := continuationFile()
			runCrossHostJourney(t, &streams, true, installedFileProfile{carrier: carrier, online: true, idle: true, restartReader: true})
		})
	}
}

// Reserve both intervals before approving the first request. The participant
// timeout also covers setup and joined cleanup outside the published work.
func restartScheduleFits(first, stateStart, stateEnd, participantEnd time.Time) bool {
	last := first.Add(2 * endpointfixture.RestartCredentialLifetime)
	return !first.Before(stateStart) && !last.After(stateEnd) && !last.Add(time.Minute).After(participantEnd)
}

func TestRestartScheduleRequiresBothIntervalsAndCleanup(t *testing.T) {
	first := time.Unix(1800000000, 0).UTC()
	last := first.Add(2 * endpointfixture.RestartCredentialLifetime)
	deadline := last.Add(time.Minute)
	if !restartScheduleFits(first, first, last, deadline) ||
		restartScheduleFits(first, first.Add(time.Second), last, deadline) ||
		restartScheduleFits(first, first, last.Add(-time.Second), deadline) ||
		restartScheduleFits(first, first, last, deadline.Add(-time.Second)) {
		t.Fatal("invalid restart schedule boundary")
	}
}

func TestNativeInstalledAutomaticAdmissionRestart(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			streams := continuationFile()
			runCrossHostJourney(t, &streams, true, installedFileProfile{carrier: carrier, online: true, restart: true})
		})
	}
}

// The slow consumer exercises a real Permission expiry during the same installed
// file. Unpaced healthy and loss profiles own the throughput measurements.
func TestNativeInstalledAutomaticAdmissionFileExpiry(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			streams := continuationFile()
			streams[0].Bytes = 64 << 20
			runCrossHostJourney(t, &streams, true, installedFileProfile{carrier: carrier, online: true, idle: true, outputRate: 256 << 10})
		})
	}
}

func TestNativeInstalledAutomaticAdmissionFileLoss(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			streams := continuationFile()
			runCrossHostJourney(t, &streams, true, installedFileProfile{carrier: carrier, online: true, idle: true, loss: &installedFileAttachmentLoss{}})
		})
	}
}

func TestNativeInstalledEndpointFileAttachmentLoss(t *testing.T) {
	for _, carrier := range []transport.CarrierProfile{transport.ClosedCarrierTCP, transport.ClosedCarrierQUIC} {
		t.Run(string(carrier), func(t *testing.T) {
			streams := continuationFile()
			runCrossHostJourney(t, &streams, true, installedFileProfile{carrier: carrier, loss: &installedFileAttachmentLoss{}})
		})
	}
}

func runCrossHostJourney(t *testing.T, streams *[2]endpointfixture.JourneyStream, filePublication bool, profile installedFileProfile) {
	rollover := profile.rollover
	if os.Geteuid() != 0 {
		t.Fatal("cross-host journey qualification requires a root driver on the controller host")
	}
	bindHost, publisherSSH := os.Getenv(crossHostBindEnv), os.Getenv(crossHostPublisherEnv)
	if bindHost == "" || publisherSSH == "" {
		t.Fatalf("invalid environment: %s and %s required", crossHostBindEnv, crossHostPublisherEnv)
	}
	if !crossHostLocalAddress(bindHost) {
		t.Fatalf("invalid environment: %s is not a local controller address", bindHost)
	}
	for _, tool := range []string{"ssh", "scp"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("invalid environment: %s unavailable: %v", tool, err)
		}
	}
	crossHostVerifyReachability(t, bindHost, publisherSSH)
	crossHostRequireAbsentEndpoint(t, publisherSSH)

	previousBind := routeFixtureBindHost
	routeFixtureBindHost = bindHost
	t.Cleanup(func() { routeFixtureBindHost = previousBind })

	carrier := string(profile.carrier)
	evidence := transferJourneyEvidence(streams, profile)
	if profile.online {
		evidence.enrollment = &installedEnrollment{idle: profile.idle}
		if profile.outputRate != 0 {
			evidence.recovery.successorAfter = 120 * time.Second
		}
	}
	repoRoot := endpointfixture.RepositoryRoot(t)
	participantBinary, nextBinary, workerBinary, lifetimeBinary := journeyCrossHostBinaries(t, repoRoot)
	if profile.online {
		evidence.enrollment.binary = nextBinary
	}
	const participantTimeout = fullInstalledJourneyParticipantTimeout
	var runNonce [32]byte
	if _, err := rand.Read(runNonce[:]); err != nil {
		t.Fatal(err)
	}
	run := hex.EncodeToString(runNonce[:16])
	readerDir := readerScratch(t, run)
	remoteDir := "/root/xh-" + run
	publisherDir := publisherDirectory{remoteDir, hex.EncodeToString(runNonce[16:])}
	crossHostRun(t, t.Context(), publisherSSH, publisherDir.prepare())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		remove := exec.CommandContext(ctx, "ssh", append(crossHostSSHArgs(), publisherSSH, "bash", "-s")...)
		remove.Stdin = strings.NewReader(publisherDir.remove(60))
		if output, err := remove.CombinedOutput(); err != nil {
			t.Errorf("journey publisher artifact cleanup: %v: %s", err, output)
		}
	})
	controller, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if profile.idle {
		crossHostCopy(t, publisherSSH, controller, remoteDir+"/history.test")
	}
	crossHostCopy(t, publisherSSH, participantBinary, remoteDir+"/journey.test")
	crossHostCopy(t, publisherSSH, nextBinary, remoteDir+"/ardents-next")
	crossHostCopy(t, publisherSSH, lifetimeBinary, remoteDir+"/ardents-worker-lifetime")
	crossHostCopy(t, publisherSSH, workerBinary, remoteDir+"/ardents-document-worker")
	crossHostRun(t, t.Context(), publisherSSH, "chmod 0555 "+remoteDir+"/journey.test "+remoteDir+"/ardents-next "+remoteDir+"/ardents-document-worker "+remoteDir+"/ardents-worker-lifetime\n")
	if rollover != nil {
		rollover.positionGuests(t, publisherSSH)
		evidence.recovery.rolloverBoundary = rollover.boundary
		evidence.recovery.firstJoinRefill = make(chan struct{})
	}
	if profile.loss != nil {
		evidence.fileLoss = profile.loss
		evidence.recovery.firstJoinRefill = make(chan struct{})
	}
	f, store := installedServiceNetwork(t, carrier, evidence)
	network := endpointfixture.BuildSignedNetwork(t, f.spec)
	network.Previous = f.history
	for _, node := range f.spec.Nodes {
		t.Logf("fixture route node %d endpoint %s", node.NodeID[0], node.Endpoint)
	}
	listener, err := net.Listen("tcp", bindHost+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	stopListener := context.AfterFunc(t.Context(), func() { _ = listener.Close() })
	defer stopListener()

	var peers [2]net.Conn
	var commands [2]*exec.Cmd
	var outputs [2]bytes.Buffer
	var joined [2]bool
	var bases, etcDirs, nonces [2]string
	// The participants own their lifetime accounts. Canceling the commands
	// with t.Context would kill them before their deferred cleanup runs.
	participants, cancelParticipants := context.WithTimeout(context.WithoutCancel(t.Context()), participantTimeout)
	t.Cleanup(func() {
		defer cancelParticipants()
		limit := time.AfterFunc(60*time.Second, cancelParticipants)
		defer limit.Stop()
		for _, peer := range peers {
			if peer != nil {
				_ = peer.Close()
			}
		}
		for i := range commands {
			if commands[i] == nil {
				continue
			}
			if !joined[i] {
				if err := commands[i].Wait(); err != nil {
					t.Errorf("journey participant cleanup: %v", err)
				}
				t.Log(outputs[i].String())
			}
		}
		// Restore the hosts only after the original participants have joined.
		for i, command := range commands {
			if command == nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			script := crossHostCleanupScript(bases[i], etcDirs[i])
			var cleanup *exec.Cmd
			if i == 0 {
				script = publisherDir.retire() + script
				cleanup = exec.CommandContext(ctx, "ssh", append(crossHostSSHArgs(), publisherSSH, "bash", "-s")...)
			} else {
				cleanup = exec.CommandContext(ctx, "bash", "-s")
			}
			cleanup.Stdin = strings.NewReader(script)
			if out, err := cleanup.CombinedOutput(); err != nil {
				t.Errorf("journey host cleanup: %v: %s", err, out)
			}
			cancel()
		}
	})

	startParticipant := func(i int, role string, remote bool) {
		var nonce [32]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			t.Fatal(err)
		}
		nonces[i] = hex.EncodeToString(nonce[:])
		// Keep the mutable root short: the application/administration Unix socket
		// paths below it must fit the kernel sun_path bound (108 bytes).
		bases[i] = filepath.Join("/var/lib/ardents", "xh-"+hex.EncodeToString(nonce[:6]))
		etcDirs[i] = filepath.Join("/etc/ardents", "journey-"+nonces[i])
		address := listener.Addr().String()
		if remote {
			script := publisherDir.launch() + fmt.Sprintf("exec env PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"+
				" ARDENTS_PREBUILT_WORKER_LIFETIME=%s/ardents-worker-lifetime ARDENTS_PREBUILT_NEXT=%s/ardents-next ARDENTS_PREBUILT_DOCUMENT_WORKER=%s/ardents-document-worker ARDENTS_JOURNEY_HISTORY_TEST=%s/history.test"+
				" %s=%s %s=%s %s=%s %s=%s"+
				" %s/journey.test -test.run='^TestNativeEndpointPlatformLedJourneyParticipant$' -test.v -test.timeout=%s\n",
				remoteDir, remoteDir, remoteDir, remoteDir,
				endpointfixture.JourneyRootEnv, bases[i], endpointfixture.JourneyRoleEnv, role, endpointfixture.JourneyNonceEnv, nonces[i], endpointfixture.JourneyAddressEnv, address,
				remoteDir, participantTimeout)
			command := exec.CommandContext(participants, "ssh", append(crossHostSSHArgs(), publisherSSH, "bash", "-s")...)
			command.Stdin = strings.NewReader(script)
			command.Stdout, command.Stderr = &outputs[i], &outputs[i]
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			commands[i] = command
			return
		}
		command := exec.CommandContext(participants, participantBinary,
			"-test.run=^TestNativeEndpointPlatformLedJourneyParticipant$", "-test.v", "-test.timeout="+participantTimeout.String())
		command.Env = append(os.Environ(),
			"ARDENTS_PREBUILT_NEXT="+nextBinary,
			"ARDENTS_JOURNEY_HISTORY_TEST="+controller,
			"ARDENTS_PREBUILT_DOCUMENT_WORKER="+workerBinary,
			"ARDENTS_PREBUILT_WORKER_LIFETIME="+lifetimeBinary,
			endpointfixture.JourneyRootEnv+"="+bases[i],
			endpointfixture.JourneyRoleEnv+"="+role,
			endpointfixture.JourneyNonceEnv+"="+nonces[i],
			endpointfixture.JourneyAddressEnv+"="+address)
		setReaderScratch(command, readerDir)
		command.Stdout, command.Stderr = &outputs[i], &outputs[i]
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		commands[i] = command
		t.Logf("journey participant %d (%s) started pid=%d address=%s root=%s", i, role, command.Process.Pid, listener.Addr().String(), bases[i])
	}
	roles := [2]string{"publisher", "reader"}
	// Both participants launch concurrently; accept arrival order is not
	// guaranteed, so bind each connection to its participant by the original
	// fixture nonce and role, then send the public signed Network to both
	// immediately so provisioning and platform-led launch proceed concurrently
	// on the two hosts. Permission approvals are served serially afterwards.
	var service *endpointfixture.JourneyServiceAuthority
	if profile.restart {
		service = endpointfixture.NewJourneyServiceAuthority(t, network.NetworkID)
	}
	bindParticipants := func() {
		for range peers {
			if tcp, ok := listener.(*net.TCPListener); ok {
				_ = tcp.SetDeadline(time.Now().Add(180 * time.Second))
			}
			conn, err := listener.Accept()
			if err != nil {
				alive := [2]string{}
				for i, command := range commands {
					if command != nil && command.Process != nil {
						alive[i] = fmt.Sprintf("pid=%d kill0=%v", command.Process.Pid, syscall.Kill(command.Process.Pid, 0))
					}
				}
				t.Fatalf("journey participants did not connect: %v (%s; %s)", err, alive[0], alive[1])
			}
			if err := conn.SetDeadline(time.Now().Add(participantTimeout)); err != nil {
				_ = conn.Close()
				t.Fatal("bound cross-host journey channel", err)
			}
			hello := endpointfixture.ReceivePairMessage(t, conn)
			matched := -1
			for j := range nonces {
				if hello.Operation == "hello" && hello.Role == roles[j] && hello.Nonce == nonces[j] {
					matched = j
				}
			}
			if matched < 0 || peers[matched] != nil {
				t.Fatal("foreign journey fixture client")
			}
			peers[matched] = conn
			t.Logf("journey channel bound participant %d (%s) from %s", matched, roles[matched], conn.RemoteAddr())
		}
		for i := range peers {
			endpointfixture.SendPairMessage(t, peers[i], endpointfixture.PairMessage{Operation: "network", Network: &network, LargeTransfer: streams != nil, ServiceCredential: service != nil && i == 0})
		}
	}
	issueCredential := func(generation uint64) {
		conn := peers[0]
		request := endpointfixture.ReceivePairMessage(t, conn)
		if request.Operation != "service-credential" || request.Role != "publisher" || len(request.Body) == 0 || len(request.Body) > 1024 {
			t.Fatal("missing Service Credential request")
		}
		if generation == 1 {
			view, err := publication.ParseServiceRequest(request.Body)
			deadline, ok := participants.Deadline()
			if err != nil || !ok || !restartScheduleFits(time.Unix(view.NotBefore, 0), f.spec.NotBefore, f.spec.NotAfter, deadline) {
				t.Fatal("both generations must fit the signed State and original journey deadline")
			}
		}
		digest := crossHostRun(t, participants, publisherSSH, "cat "+filepath.Join(bases[0], "bootstrap", fmt.Sprintf("service-%d.sha256", generation))+"\n")
		response := service.Issue(t, request.Body, string(digest))
		endpointfixture.SendPairMessage(t, conn, endpointfixture.PairMessage{Operation: request.Operation, Role: request.Role, Body: response})
	}
	var declared [2][3]string
	var approvalRoots [2]string
	admit := func(i int) [3]string {
		conn := peers[i]
		if profile.online {
			if service != nil && i == 0 {
				issueCredential(1)
			}
			ready := endpointfixture.ReceivePairMessage(t, conn)
			if ready.Operation != "ready" || len(ready.Original[1]) != 32 || ready.Original[2] != "active" || len(ready.Body) == 0 || len(ready.Body) > 1024 {
				t.Fatal("installed Endpoint did not return its public registration and original readiness")
			}
			evidence.enrollment.registrations[roles[i]] = ready.Body
			declared[i] = ready.Principals
			return ready.Original
		}
		approvalRoot := filepath.Join(t.TempDir(), roles[i])
		if err := os.MkdirAll(approvalRoot, 0700); err != nil {
			t.Fatal(err)
		}
		approvalRoots[i] = approvalRoot
		admitted := endpointfixture.AdmitJourneyParticipant(t, conn, func(role string, request []byte) []byte {
			if rollover != nil {
				if !time.Now().Before(rollover.boundary) {
					t.Fatalf("invalid environment: initial %s admission for %s missed the setup window ending %s", role, roles[i], rollover.boundary.Format(time.RFC3339))
				}
				return rollover.approve(t, approvalRoot, role, request, f)
			}
			return installedServiceApproval(t, approvalRoot, role, request, f)
		})
		declared[i] = admitted.Principals
		return admitted.Original
	}
	exchange := func(index int, command endpointfixture.PairMessage) endpointfixture.PairMessage {
		return endpointfixture.ExchangeJourneyCommand(t, peers[index], index, command)
	}

	// Admit both participants before the exchange: the publisher runs on its own
	// dedicated host manager, so the reader's provisioning on the controller host
	// does not contend with the finite blind-token publication issuance. First
	// prove the original publication, then observe a real automatic refresh and
	// read through the same Link while both original invocations remain live.
	body := []byte("one platform-led request across two real admitted host managers\n")
	identities := [2][3]string{}
	startParticipant(0, "publisher", true)
	startParticipant(1, "reader", false)
	bindParticipants()
	identities[0] = admit(0)
	identities[1] = admit(1)
	if profile.online {
		evidence.enrollment.start(t, f, evidence.sharedLoopbackMiB)
	}
	if identities[0][1] == identities[1][1] {
		t.Fatal("participants share a manager invocation")
	}
	for j := range declared[0] {
		if declared[0][j] == "" || declared[1][j] == "" || declared[0][j] == declared[1][j] {
			t.Fatal("participants share a declared principal")
		}
	}
	if rollover != nil {
		rollover.transfer(t, publisherSSH, peers, bases, identities, approvalRoots, streams[0], f, evidence.recovery, exchange)
		for i := range peers {
			exchange(i, endpointfixture.PairMessage{Operation: "finish"})
			_ = peers[i].Close()
			peers[i] = nil
			waitErr := commands[i].Wait()
			joined[i] = true
			if waitErr != nil {
				t.Fatalf("original rollover participant did not join: %v\n%s", waitErr, outputs[i].String())
			}
		}
		requireTransferAccounting(t, evidence.recovery, streams[0].Bytes)
		return
	}
	if streams != nil {

		before := sampleTransferRSS(t, exchange, identities)
		directBefore := measureJourneyTCP(t, peers[0], *streams, "before")
		publicationCommand := "stream-publish"
		if filePublication {
			publicationCommand = "file-publish"
		}
		published := exchange(0, endpointfixture.PairMessage{Operation: publicationCommand, Stream: &streams[0]})
		if published.Link == "" || published.Original != identities[0] {
			t.Fatal("installed stream publisher supplied no Link for its original invocation")
		}
		if !filePublication && !strings.HasSuffix(published.Link, "\n") {
			t.Fatal("stream publisher did not supply the CLI Link line")
		}
		if service != nil {
			service.CheckLink(t, published.Link, 1)
		}
		started := time.Now()
		performRead := func() endpointfixture.PairMessage {
			return exchange(1, endpointfixture.PairMessage{Operation: "stream-connect", Link: published.Link, Stream: &streams[1], OutputBytesPerSecond: profile.outputRate})
		}
		var read endpointfixture.PairMessage
		costProbe := newT5CostProbe(t, publisherSSH)
		costBefore := costProbe.sample(t.Context())
		if profile.loss == nil {
			read = performRead()
		} else {
			readThroughAttachmentLoss(t, profile.loss, evidence.recovery, func() { read = performRead() })
		}
		costAfter := costProbe.sample(t.Context())
		costProbe.logTransfer(*streams, costBefore, costAfter)
		if read.Failure != "" && read.Proof != nil {
			logJourneyTiming(t, "interrupted Reader", read.Timing)
			t.Logf("installed Reader failed after receiving %d bytes: %s", read.Proof.Bytes, read.Failure)
			if profile.online {
				proof := evidence.recovery
				t.Logf("cold transfer received=%d admitted=%d refilled=%d batches=%d", read.Proof.Bytes,
					proof.joinAccepted.Load(), proof.joinRefilled.Load(), proof.paidSuccessors.Load())
			}
		}
		transferDuration := time.Since(started)
		results := []endpointfixture.PairMessage{read}
		if filePublication && !profile.restartReader {
			withdrawn := exchange(0, endpointfixture.PairMessage{Operation: "withdraw"})
			if withdrawn.Original != identities[0] {
				t.Fatal("file was withdrawn by a different invocation")
			}
			if withdrawn.Failure != "" {
				t.Fatalf("installed file withdrawal failed: %s", withdrawn.Failure)
			}
		} else if !filePublication {
			results = append(results, exchange(0, endpointfixture.PairMessage{Operation: "stream-result"}))
		}
		var directAfter [2]float64
		if streams != nil {
			directAfter = measureJourneyTCP(t, peers[0], *streams, "after")
		}
		for i, result := range results {
			logJourneyTiming(t, fmt.Sprintf("Ardents direction %d", i), result.Timing)
			if result.Failure != "" || result.Original != identities[1-i] {
				t.Fatalf("installed stream direction %d failed or changed invocation: %s", i, result.Failure)
			}
			expected := endpointfixture.NewJourneyStreamOutput()
			if _, err := io.Copy(expected, streams[i].Reader()); err != nil {
				t.Fatal(err)
			}
			if result.Proof == nil || *result.Proof != expected.Proof() || len(result.Body) != 0 {
				t.Fatalf("installed stream direction %d differs: observed %+v, expected %+v", i, result.Proof, expected.Proof())
			}
			if profile.outputRate == 0 {
				logJourneyRatio(t, i, result.Timing, directBefore[i], directAfter[i], streams[i].BytesPerSecond)
			} else {
				t.Logf("installed consumer limit %d B/s; observed useful throughput %.2f MiB/s", profile.outputRate, result.Timing.MiBPerSecond())
			}
		}
		if !filePublication && streams[1].BytesPerSecond > 0 && transferDuration <= 60*time.Second {
			t.Fatalf("installed stream completed within the old Reader window: %s", transferDuration)
		}
		t.Logf("authenticated CLI transfer: reader received %d bytes, sent %d bytes in %s (%.2f MiB/s combined)", streams[0].Bytes, streams[1].Bytes, transferDuration, float64(streams[0].Bytes+streams[1].Bytes)/(1<<20)/transferDuration.Seconds())
		logTransferRSS(t, before, sampleTransferRSS(t, exchange, identities))
		if profile.online {
			evidence.enrollment.reopenAfterIssuance(t)
		}
		if profile.restart || profile.restartReader {
			requireTransferAccounting(t, evidence.recovery, streams[0].Bytes)
			for i, original := range identities {
				if i == 0 && profile.restartReader {
					continue
				}
				restarted := exchange(i, endpointfixture.PairMessage{Operation: "restart-enrolled"})
				if restarted.Original[1] == original[1] || restarted.Original[2] != "active" {
					t.Fatal("installed Endpoint did not start a fresh invocation")
				}
				identities[i] = restarted.Original
			}
		}
		if profile.restartReader {
			// Keep the original Publisher and Link live across the Reader stop.
			again := performRead()
			if again.Original != identities[1] || again.Failure != "" || again.Proof == nil || *again.Proof != *read.Proof || len(again.Body) != 0 {
				t.Fatal("restarted Reader failed original file verification", again.Failure)
			}
			if withdrawn := exchange(0, endpointfixture.PairMessage{Operation: "withdraw"}); withdrawn.Original != identities[0] || withdrawn.Failure != "" {
				t.Fatal("original Publisher did not retire publication", withdrawn.Failure)
			}
		}
		if profile.restart {
			endpointfixture.SendPairMessage(t, peers[0], endpointfixture.PairMessage{Operation: "service-successor"})
			issueCredential(2)
			accepted := endpointfixture.ReceivePairMessage(t, peers[0])
			if accepted.Operation != "service-successor" || accepted.Original != identities[0] || accepted.Failure != "" {
				t.Fatal("restarted Publisher did not accept the successor")
			}
			small := endpointfixture.JourneyStream{Seed: 743, Bytes: restartedPublicationBytes}
			link := exchange(0, endpointfixture.PairMessage{Operation: "file-publish", Stream: &small})
			if link.Original != identities[0] || link.Failure != "" || link.Link == "" || link.Link != published.Link {
				t.Fatal("restarted Publisher failed to publish under the original Target", link.Failure)
			}
			service.CheckLink(t, link.Link, 2)
			empty := endpointfixture.JourneyStream{}
			result := exchange(1, endpointfixture.PairMessage{Operation: "stream-connect", Link: link.Link, Stream: &empty})
			expected := endpointfixture.NewJourneyStreamOutput()
			if _, err := io.Copy(expected, small.Reader()); err != nil {
				t.Fatal(err)
			}
			if result.Original != identities[1] || result.Failure != "" || result.Proof == nil || *result.Proof != expected.Proof() || len(result.Body) != 0 {
				t.Fatal("fresh invocations failed file verification", result.Failure)
			}
			if withdrawn := exchange(0, endpointfixture.PairMessage{Operation: "withdraw"}); withdrawn.Original != identities[0] || withdrawn.Failure != "" {
				t.Fatal("restarted Publisher did not retire publication", withdrawn.Failure)
			}
		}
		for i := range peers {
			exchange(i, endpointfixture.PairMessage{Operation: "finish"})
			_ = peers[i].Close()
			peers[i] = nil
			waitErr := commands[i].Wait()
			joined[i] = true
			t.Log(outputs[i].String())
			if waitErr != nil {
				t.Fatal("installed stream participant did not join", waitErr)
			}
		}
		if profile.online && profile.loss == nil {
			if evidence.recovery.paidSuccessors.Load() == 0 {
				t.Fatal("no Forward issuance under a successor Permission on the live JOIN")
			}
			t.Logf("Forward batches issued with paid successor Permissions on the original JOIN: %d", evidence.recovery.paidSuccessors.Load())
		}
		if profile.restart || profile.restartReader {
			if evidence.recovery.joinAccepted.Load() != 4 {
				t.Fatal("two independent file operations must spend exactly four JOIN rights")
			}
			if err := evidence.recovery.presentations.Check(4); err != nil {
				t.Fatal(err)
			}
			if profile.restartReader && streams[0].Bytes > int64(admission.ForwardClass.ByteLimit()) {
				requireRefilledJoinSides(t, evidence.recovery, 4)
			}
			evidence.recovery.requireJoinBudgetReleased(t, t.Context())
		} else if profile.loss == nil {
			requireTransferAccounting(t, evidence.recovery, streams[0].Bytes+streams[1].Bytes)
		} else {
			if err := evidence.recovery.presentations.Check(4); err != nil {
				t.Fatal("original and replacement JOIN admissions", err)
			}
			evidence.recovery.requireJoinBudgetReleased(t, t.Context())
		}
		t.Logf("two real admitted host managers verified %d published bytes and %d reply bytes", streams[0].Bytes, streams[1].Bytes)
		return
	}
	publishStarted := time.Now()
	published := exchange(0, endpointfixture.PairMessage{Operation: "publish", Body: body})
	if published.Link == "" || published.Original != identities[0] {
		t.Fatal("installed publisher supplied no Link for its original invocation")
	}
	first := endpointfixture.InstalledPairStoredProof(t, store, f.profile.NetworkID, f.profile.Digest, published.Link)
	read := func() {
		result := exchange(1, endpointfixture.PairMessage{Operation: "read", Link: published.Link})
		if !bytes.Equal(result.Body, body) || result.Original != identities[1] {
			t.Fatal("installed reader changed Application bytes or invocation")
		}
	}
	read()
	endpointfixture.InstalledPairAwaitRefresh(t, store, f.profile.NetworkID, f.profile.Digest, published.Link, first, publishStarted)
	replacement := endpointfixture.InstalledPairStoredProof(t, store, f.profile.NetworkID, f.profile.Digest, published.Link)
	// Store commit precedes ACK. Wait through the predecessor overlap, then
	// challenge the old recipient while its signed proof is still valid.
	overlap := time.NewTimer(62 * time.Second)
	defer overlap.Stop()
	select {
	case <-t.Context().Done():
		t.Fatal("cross-host predecessor retirement observation interrupted", t.Context().Err())
	case <-overlap.C:
	}
	if err := first.Current(time.Now()); err != nil {
		t.Fatal("original signed Descriptor expired before predecessor refusal", err)
	}
	installedPublisherSubmitNonce(t, f, first, false)
	if current := endpointfixture.InstalledPairStoredProof(t, store, f.profile.NetworkID, f.profile.Digest, published.Link); current.Digest() != replacement.Digest() {
		t.Fatal("cross-host predecessor retirement changed the accepting replacement")
	}
	read()
	if withdrawn := exchange(0, endpointfixture.PairMessage{Operation: "withdraw"}); withdrawn.Original != identities[0] {
		t.Fatal("refreshed publication was withdrawn by a different invocation")
	}
	t.Log("cross-host Descriptor refresh, signed predecessor refusal and unchanged document verified")
	// Platform-led restart continuity on both real hosts: each participant stops
	// and starts its Endpoint under a new InvocationID with the same immutable
	// selection and retained durable floors. The fresh invocation erased its
	// volatile holder and retired the prior permission handover, so the fixture
	// authority re-approves its fresh request and the participant reaches Service
	// readiness again. The proven publish/read/withdraw exchange precedes restart;
	// restart proves readiness continuity, not publication continuity
	// (endpoint-service-runtime owner). Repeatable (-count=2).
	for i := range peers {
		restartRoot := filepath.Join(t.TempDir(), "restart-"+roles[i])
		if err := os.MkdirAll(restartRoot, 0700); err != nil {
			t.Fatal(err)
		}
		response := endpointfixture.RestartJourneyParticipant(t, peers[i], func(role string, request []byte) []byte {
			return installedServiceApproval(t, restartRoot, role, request, f)
		})
		if response.Original[1] == identities[i][1] {
			t.Fatal("platform-led restart reused the original invocation")
		}
		identities[i] = response.Original
		_ = peers[i].Close()
		peers[i] = nil
		waitErr := commands[i].Wait()
		joined[i] = true
		t.Log(outputs[i].String())
		if waitErr != nil {
			t.Fatal("journey participant did not join", waitErr)
		}
	}
	t.Log("two real admitted host managers: platform-led publish/link, exact cross-host read, owning withdrawal and restart continuity completed")
}

func sampleTransferRSS(t *testing.T, exchange func(int, endpointfixture.PairMessage) endpointfixture.PairMessage, identities [2][3]string) [2]uint64 {
	t.Helper()
	var peaks [2]uint64
	for i := range peaks {
		result := exchange(i, endpointfixture.PairMessage{Operation: "resources"})
		if result.Original != identities[i] || result.PeakRSSKiB == 0 {
			t.Fatal("peak resident memory sample lost the original Endpoint")
		}
		peaks[i] = result.PeakRSSKiB
	}
	return peaks
}

func logTransferRSS(t *testing.T, before, after [2]uint64) {
	t.Helper()
	for i, peak := range after {
		if peak < before[i] {
			t.Fatal("Endpoint peak resident memory regressed")
		}
		t.Logf("Endpoint %d peak RSS KiB before=%d after=%d growth=%d", i, before[i], peak, peak-before[i])
	}
}

// A healthy transfer opens one paired JOIN. Its two original admissions and
// the fresh rights spent on those same channels are separate observations.
func requireTransferAccounting(t *testing.T, proof *installedRecoverySpends, payload int64) {
	t.Helper()
	actual := proof.joinAccepted.Load()
	if actual != 2 {
		t.Fatalf("healthy transfer opened %d JOIN roles, want exactly two", actual)
	}
	if err := proof.presentations.Check(int(actual)); err != nil {
		t.Fatal(err)
	}
	refilled := proof.joinRefilled.Load()
	if payload > int64(admission.ForwardClass.ByteLimit()) {
		requireRefilledJoinSides(t, proof, 2)
	}
	proof.requireJoinBudgetReleased(t, t.Context())
	observation, err := proof.joinBudget.Observe(t.Context())
	if err != nil || observation.UsedBytes == 0 {
		t.Fatalf("JOIN Hosting usage was not retained: %+v, %v", observation, err)
	}
	t.Logf("original JOIN admissions=%d, accepted JOIN refills=%d, JOIN Hosting used bytes=%d, retained reserve bytes=%d",
		actual, refilled, observation.UsedBytes, observation.ReservedBytes)
}

func requireRefilledJoinSides(t *testing.T, proof *installedRecoverySpends, want int) {
	t.Helper()
	sides := 0
	proof.joinRefillSides.Range(func(_, _ any) bool {
		sides++
		return true
	})
	if sides != want {
		t.Fatalf("refilled %d distinct JOIN sides, want %d", sides, want)
	}
}

// crossHostSSHArgs keeps the publisher transport non-interactive: a missing key
// or host trust fails fast as an invalid environment instead of prompting.
func crossHostSSHArgs() []string {
	args := []string{"-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=15"}
	if key := os.Getenv(crossHostKeyEnv); key != "" {
		args = append(args, "-i", key)
	}
	return args
}

func crossHostLocalAddress(host string) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP.String() == host {
			return true
		}
	}
	return false
}

// crossHostRun executes one stdin script on the publisher host. The script
// travels on stdin (bash -s), never in the SSH command line, so fixture cleanup
// patterns cannot match the transporting shell itself.
func crossHostRun(t *testing.T, ctx context.Context, publisherSSH, script string) []byte {
	t.Helper()
	cmd := exec.CommandContext(ctx, "ssh", append(crossHostSSHArgs(), publisherSSH, "bash", "-s")...)
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("publisher host command: %v: %s", err, out)
	}
	return out
}

func crossHostCopy(t *testing.T, publisherSSH, local, remote string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "scp", append(crossHostSSHArgs(), local, publisherSSH+":"+remote)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("scp %s: %v: %s", remote, err, out)
	}
}

// crossHostVerifyReachability proves the exact fixture path the remote
// participant will use: one ephemeral controller listener on the advertised
// address, dialed from the publisher host. The website's fixed ports are never
// touched.
func crossHostVerifyReachability(t *testing.T, bindHost, publisherSSH string) {
	t.Helper()
	listener, err := net.Listen("tcp", bindHost+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan error, 1)
	go func() {
		if tcp, ok := listener.(*net.TCPListener); ok {
			_ = tcp.SetDeadline(time.Now().Add(30 * time.Second))
		}
		conn, err := listener.Accept()
		if err != nil {
			accepted <- err
			return
		}
		defer conn.Close()
		var buf [16]byte
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		n, err := conn.Read(buf[:])
		if err != nil || string(buf[:n]) != "reachable" {
			accepted <- fmt.Errorf("unexpected reachability probe %q: %v", buf[:n], err)
			return
		}
		accepted <- nil
	}()
	script := fmt.Sprintf("timeout 10 bash -c 'exec 3<>/dev/tcp/%s/%s && printf reachable >&3'\n", bindHost, port)
	crossHostRun(t, t.Context(), publisherSSH, script)
	if err := <-accepted; err != nil {
		t.Fatalf("invalid environment: publisher cannot reach the controller fixture path: %v", err)
	}
}

// crossHostRequireAbsentEndpoint refuses residual installed state on either
// host: provisioning preflight requires an absent account and unit, and a
// foreign residual must not be silently overwritten.
func crossHostRequireAbsentEndpoint(t *testing.T, publisherSSH string) {
	t.Helper()
	script := "if getent passwd ardents-endpoint >/dev/null 2>&1 || test -e /etc/systemd/system/ardents-endpoint.service; then echo 'ardents-endpoint residual present on publisher host'; exit 1; fi\n"
	crossHostRun(t, t.Context(), publisherSSH, script)
	if _, err := user.Lookup("ardents-endpoint"); err == nil {
		t.Fatal("invalid environment: ardents-endpoint account residual on the controller host")
	}
	if _, err := os.Lstat("/etc/systemd/system/ardents-endpoint.service"); err == nil {
		t.Fatal("invalid environment: ardents-endpoint unit residual on the controller host")
	}
}

// journeyCrossHostBinaries compiles the participant and prebuilds the canonical
// consumer, document worker and lifetime service as static executables. The build
// runs unchanged on both admitted platform releases without a glibc
// forward-compatibility assumption across hosts.
func journeyCrossHostBinaries(t *testing.T, repoRoot string) (string, string, string, string) {
	t.Helper()
	if staged := os.Getenv("ARDENTS_XH_PREBUILT_DIR"); staged != "" {
		if !filepath.IsAbs(staged) {
			t.Fatal("invalid environment: installed Journey artifact directory must be absolute")
		}
		paths := [4]string{}
		for i, name := range [...]string{"journey.test", "ardents-next", "ardents-document-worker", "ardents-worker-lifetime"} {
			paths[i] = filepath.Join(staged, name)
			want := os.Getenv([...]string{"ARDENTS_XH_PARTICIPANT_SHA256", "ARDENTS_XH_ENDPOINT_SHA256", "ARDENTS_XH_WORKER_SHA256", "ARDENTS_XH_LIFETIME_SHA256"}[i])
			info, err := os.Lstat(paths[i])
			if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 || len(want) != sha256.Size*2 {
				t.Fatal("invalid environment: missing pinned installed Journey artifact", name)
			}
			file, err := os.Open(paths[i])
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.New()
			_, readErr := io.Copy(digest, file)
			if closeErr := file.Close(); readErr != nil || closeErr != nil || hex.EncodeToString(digest.Sum(nil)) != want {
				t.Fatal("invalid environment: installed Journey artifact differs from its pin", name, readErr, closeErr)
			}
			t.Logf("installed Journey %s SHA-256=%s", name, want)
		}
		return paths[0], paths[1], paths[2], paths[3]
	}
	dir := t.TempDir()
	build := func(name, pkg string, args ...string) string {
		path := filepath.Join(dir, name)
		full := append([]string{}, args...)
		full = append(full, "-o", path, pkg)
		cmd := exec.CommandContext(t.Context(), "go", full...)
		cmd.Dir = repoRoot
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("cross-host build %s: %v: %s", name, err, out)
		}
		return path
	}
	participant := build("journey.test", "./tests/e2e/endpointinstalled", "test", "-c", "-tags=endpoint_pair_native,document_worker_installed", "-trimpath", "-buildvcs=false", "-ldflags=-w")
	next, workerPath, lifetime := journeyPrebuildBinaries(t, repoRoot)
	return participant, next, workerPath, lifetime
}

// crossHostCleanupScript mirrors the single-real-host publication cleanup: the
// account, units, fixed resources and roots are namespaced Ardents artifacts
// only. It runs via bash -s so the pkill patterns cannot match the transporting
// shell, and never touches the website's containers or fixed ports. Account and
// group removal use absolute /usr/sbin paths so they do not depend on the
// caller's PATH containing /usr/sbin, with a bounded wait for the killed
// endpoint/worker processes to exit and a bounded removal retry, making the
// joined cleanup reliable across -count repeats.
func crossHostCleanupScript(base, etcDir string) string {
	return `systemctl stop ardents-endpoint.service ardents-text-reader.socket ardents-text-publisher.socket 2>/dev/null
pkill -9 -f ardents-linux-amd64 2>/dev/null
pkill -9 -f ardents-text 2>/dev/null
for i in $(seq 1 20); do if ! pgrep -f ardents-linux-amd64 >/dev/null 2>&1 && ! pgrep -f ardents-text >/dev/null 2>&1; then break; fi; sleep 0.5; done
rm -f /etc/systemd/system/ardents-endpoint.service /etc/systemd/system/ardents-text-reader@.service /etc/systemd/system/ardents-text-publisher@.service /etc/systemd/system/ardents-text-reader.socket /etc/systemd/system/ardents-text-publisher.socket /usr/share/polkit-1/rules.d/50-ardents-text.rules /etc/systemd/system/ardents-reader-lifetime@.service /etc/systemd/system/ardents-publisher-lifetime@.service /usr/lib/ardents/worker-lifetime /usr/lib/sysusers.d/ardents-worker-lifetime.conf /usr/lib/tmpfiles.d/ardents-text.conf /etc/ardents/text-worker-artifact.json
rm -rf /usr/lib/ardents/text-worker-root /run/ardents-text
systemctl daemon-reload
systemctl reset-failed ardents-endpoint.service 2>/dev/null
systemctl list-units --all 'ardents-text-*' --plain --no-legend | awk '{print $1}' | xargs -r systemctl reset-failed
for i in $(seq 1 20); do /usr/sbin/userdel -f ardents-endpoint 2>/dev/null; getent passwd ardents-endpoint >/dev/null 2>&1 || break; sleep 0.5; done
for i in $(seq 1 20); do /usr/sbin/groupdel ardents-endpoint 2>/dev/null; getent group ardents-endpoint >/dev/null 2>&1 || break; sleep 0.5; done
rm -rf ` + base + ` ` + etcDir + `
echo host-cleanup-done
`
}

// The controller runs on the Reader host. The Publisher's existing fixture TCP
// socket crosses the same physical hosts, including in the cross-host profile.
func measureJourneyTCP(t *testing.T, publisher net.Conn, streams [2]endpointfixture.JourneyStream, phase string) (rates [2]float64) {
	t.Helper()
	const op = "measure-tcp"
	endpointfixture.SendPairMessage(t, publisher, endpointfixture.PairMessage{Operation: op, Reference: &streams})
	local, err := endpointfixture.ExchangeJourneyBaseline(t.Context(), publisher, streams[1], streams[0])
	if err != nil {
		t.Fatal(err)
	}
	remote := endpointfixture.ReceivePairMessage(t, publisher)
	if remote.Operation != op || remote.Proof == nil || remote.Timing == nil {
		t.Fatal("incomplete direct TCP exchange")
	}
	proofs := [2]endpointfixture.JourneyStreamProof{local.Proof(), *remote.Proof}
	timings := [2]*endpointfixture.JourneyTiming{&local.Timing, remote.Timing}
	for direction, source := range streams {
		expected := endpointfixture.NewJourneyStreamOutput()
		if _, err := io.Copy(expected, source.Reader()); err != nil || proofs[direction] != expected.Proof() {
			t.Fatal("direct TCP reference changed bytes", err)
		}
		if source.Bytes == 0 {
			continue
		}
		m := timings[direction]
		if m.Windows == 0 || m.Elapsed <= 0 {
			t.Fatal("incomplete direct TCP measurement")
		}
		logJourneyTiming(t, fmt.Sprintf("direct TCP %s direction %d", phase, direction), m)
		rates[direction] = m.MiBPerSecond()
	}
	return rates
}

func logJourneyRatio(t *testing.T, direction int, timing *endpointfixture.JourneyTiming, before, after float64, pace int64) {
	t.Helper()
	if timing == nil || before <= 0 || after <= 0 {
		return
	}
	mean := (before + after) / 2
	drift := max(before, after) / min(before, after)
	status := "stable unpaced reference"
	if pace > 0 {
		status = "input-paced reference"
	}
	if drift > 1.10 {
		status = "unstable reference; diagnostic only"
	}
	t.Logf("direction %d: %s, %.2f%% of paired TCP (%.2f / %.2f MiB/s), baseline drift %.1f%%, input cap %d B/s (0 = unpaced)", direction, status, 100*timing.MiBPerSecond()/mean, timing.MiBPerSecond(), mean, 100*(drift-1), pace)
}

func logJourneyTiming(t *testing.T, label string, m *endpointfixture.JourneyTiming) {
	t.Helper()
	if m == nil || m.Elapsed <= 0 {
		return
	}
	t.Logf("%s: first byte %s, body %s, payload %.2f MiB/s, slowest of %d one-MiB windows %.2f MiB/s, longest delivery gap %s after %d bytes", label, m.FirstByte, m.Elapsed, m.MiBPerSecond(), m.Windows, m.SlowestMiBPerSecond, m.LongestGap, m.LongestGapOffset)
	if m.AfterLast > 0 {
		t.Logf("%s: last payload byte to CLI exit %s", label, m.AfterLast)
	}
}

// The controller and publisher must be disposable guests on separate hosts.
// Each run selects exactly one Carrier and positions both guest clocks itself.
func TestNativeInstalledEndpointPermissionRollover(t *testing.T) {
	carrier := transport.CarrierProfile(os.Getenv("ARDENTS_XH_ROLLOVER_CARRIER"))
	if carrier != transport.ClosedCarrierTCP && carrier != transport.ClosedCarrierQUIC {
		t.Fatal("invalid environment: select the TCP/TLS or QUIC rollover Carrier")
	}
	streams := continuationFile()
	rollover := &installedPermissionRollover{}
	t.Run(string(carrier), func(t *testing.T) {
		runCrossHostJourney(t, &streams, false, installedFileProfile{carrier: carrier, rollover: rollover})
	})
}

type installedPermissionRollover struct {
	boundary time.Time
}

// Cold installation and initial admission on a software-emulated guest must
// finish before the original stream starts in the preceding hour.
const rolloverSetupLead = 7 * time.Minute

// Select a whole UTC hour that leaves the full setup interval in front of it.
func nextRolloverBoundary(now time.Time) time.Time {
	boundary := now.UTC().Truncate(time.Hour).Add(time.Hour)
	if boundary.Sub(now) < rolloverSetupLead {
		boundary = boundary.Add(time.Hour)
	}
	return boundary
}

func TestRolloverBoundaryUsesGuestTime(t *testing.T) {
	midnight := time.Date(2031, time.January, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		at   time.Time
		want time.Time
	}{
		{"previous day", midnight.Add(-time.Hour), midnight},
		{"exact setup interval", midnight.Add(-rolloverSetupLead), midnight},
		{"too late for setup", midnight.Add(-rolloverSetupLead + time.Nanosecond), midnight.Add(time.Hour)},
		{"next day", midnight, midnight.Add(time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := nextRolloverBoundary(tc.at); got != tc.want {
				t.Fatalf("boundary at %v = %v, want %v", tc.at, got, tc.want)
			}
		})
	}
}

func (rollover *installedPermissionRollover) positionGuests(t *testing.T, publisherSSH string) {
	t.Helper()
	if os.Getenv("ARDENTS_DISPOSABLE_TEST_GUEST") != "1" {
		t.Fatal("invalid environment: disposable controller guest required")
	}
	const checkGuest = "test \"$(cat /sys/class/dmi/id/product_name)\" = 'Ardents UTC test guest' && systemd-detect-virt --vm --quiet"
	for _, host := range []string{"", publisherSSH} {
		rollover.run(t, t.Context(), host, checkGuest)
	}
	rollover.boundary = nextRolloverBoundary(time.Now())
	position := rollover.boundary.Add(-rolloverSetupLead).Format(time.RFC3339)
	for _, host := range []string{publisherSSH, ""} {
		rollover.run(t, t.Context(), host, fmt.Sprintf("%s && date -u -s %s -Ins", checkGuest, position))
	}
	t.Logf("controlled guest position %s, rollout boundary %s", position, rollover.boundary.Format(time.RFC3339))
}

func (rollover installedPermissionRollover) approve(t *testing.T, root, role string, request []byte, f *networkAdmissionFixture) []byte {
	t.Helper()
	return endpointfixture.ApproveFixturePermission(t, filepath.Join(root, "allocation-"+role), request, f.profile, f.spec.Authority, time.Now(), true)
}

func (rollover installedPermissionRollover) transfer(t *testing.T, publisher string, peers [2]net.Conn, bases [2]string, identities [2][3]string,
	approvalRoots [2]string, input endpointfixture.JourneyStream, f *networkAdmissionFixture, proof *installedRecoverySpends,
	exchange func(int, endpointfixture.PairMessage) endpointfixture.PairMessage) {
	t.Helper()
	// Start publication as soon as both original participants are admitted.
	// Worker activation and publication can take longer than the Reader lead.
	published := exchange(0, endpointfixture.PairMessage{Operation: "stream-publish", Stream: &input, PermissionRollover: true})
	if published.Link == "" || published.Original != identities[0] {
		t.Fatal("original rollover Publisher did not expose its Link")
	}
	// Position the Reader connection near the boundary. Both paid JOIN sides
	// and the first payload must still precede it.
	start := rollover.boundary.Add(-35 * time.Second)
	if time.Now().Before(start) {
		timer := time.NewTimer(time.Until(start))
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-t.Context().Done():
			t.Fatal("controlled workload start was canceled", t.Context().Err())
		}
	}
	if !time.Now().Before(rollover.boundary) {
		t.Fatal("invalid environment: the original Link was not ready for connection in the first test window")
	}
	empty := endpointfixture.JourneyStream{}
	endpointfixture.SendPairMessage(t, peers[1], endpointfixture.PairMessage{Operation: "stream-connect", Link: published.Link, Stream: &empty, PermissionRollover: true})
	ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
	defer cancel()
	prefixAt := rollover.payloadAt(t, ctx, filepath.Join(bases[1], "rollover-first-payload"))
	if !prefixAt.Before(rollover.boundary) || proof.joinAccepted.Load() != 2 || proof.joinRefilled.Load() != 0 {
		t.Fatal("no original paid JOIN payload before the controlled boundary", prefixAt)
	}
	var originalEnds []time.Time
	proof.joinDeadlines.Range(func(_, value any) bool {
		originalEnds = append(originalEnds, value.(time.Time))
		return true
	})
	if len(originalEnds) != 2 || !originalEnds[0].After(rollover.boundary) || !originalEnds[1].After(rollover.boundary) {
		t.Fatal("the original JOIN did not reserve work across the boundary", originalEnds)
	}
	t.Logf("original JOIN first %d payload bytes UTC=%s, original deadlines=%v", endpointfixture.RolloverProbeBytes, prefixAt.Format(time.RFC3339Nano), originalEnds)
	participants := [...]string{"publisher", "reader"}
	hosts := [...]string{publisher, ""}
	roles := [...]string{"reader", "publisher"}
	var requests [2][2][]byte
	for i, host := range hosts {
		for j, role := range roles {
			t.Logf("awaiting next-window Permission on %s Endpoint for %s allocation", participants[i], role)
			requests[i][j] = rollover.pendingRequest(t, ctx, host, bases[i], role)
		}
	}
	rollover.run(t, ctx, publisher, "touch "+filepath.Join(bases[0], "rollover-reserve"))
	reserveAt := rollover.payloadAt(t, ctx, filepath.Join(bases[1], "rollover-reserve-payload"))
	if reserveAt.Before(rollover.boundary) || proof.joinAccepted.Load() != 2 || proof.joinRefilled.Load() != 0 {
		t.Fatal("existing JOIN reserve did not deliver payload while fresh Permissions were pending", reserveAt)
	}
	t.Logf("original JOIN delivered %d additional payload bytes from existing reserve UTC=%s, with fresh Permissions pending and zero refills",
		endpointfixture.RolloverProbeBytes, reserveAt.Format(time.RFC3339Nano))
	var readerPermission [32]byte
	for i, host := range hosts {
		for j, role := range roles {
			permission := rollover.approveRunning(t, ctx, host, bases[i], identities[i][1], approvalRoots[i], role, requests[i][j], f)
			if i == 1 && role == "reader" {
				readerPermission = permission
			}
		}
	}
	rollover.run(t, ctx, publisher, "touch "+filepath.Join(bases[0], "rollover-resume"))
	reader := endpointfixture.ReceivePairMessage(t, peers[1])
	writer := exchange(0, endpointfixture.PairMessage{Operation: "stream-result"})
	expected := endpointfixture.NewJourneyStreamOutput()
	if _, err := io.Copy(expected, input.Reader()); err != nil {
		t.Fatal(err)
	}
	if reader.Original != identities[1] || writer.Original != identities[0] || reader.Failure != "" || writer.Failure != "" ||
		reader.Proof == nil || *reader.Proof != expected.Proof() || writer.Proof == nil || writer.Proof.Bytes != 0 ||
		proof.invalidWindow.Load() || proof.joinAccepted.Load() != 2 || proof.joinRefilled.Load() < 2 {
		t.Fatalf("original JOIN rollover differs: Reader=%v %s Publisher=%v %s refills=%d invalid=%v",
			reader.Proof, reader.Failure, writer.Proof, writer.Failure, proof.joinRefilled.Load(), proof.invalidWindow.Load())
	}
	var readerBootstrap []rolloverBootstrapBatch
	proof.rolloverBootstrap.Range(func(key, value any) bool {
		if key.([2][32]byte)[0] == readerPermission {
			readerBootstrap = append(readerBootstrap, value.(rolloverBootstrapBatch))
		}
		return true
	})
	if len(readerBootstrap) != 1 || readerBootstrap[0] != (rolloverBootstrapBatch{class: uint8(admission.ControlClass), count: 2}) {
		t.Fatalf("fresh Reader Permission must fund two issuer Control in one Bootstrap batch: %v", readerBootstrap)
	}
	if calls := proof.rolloverEntryBootstraps.Load(); calls != 2 {
		t.Fatalf("fresh Source Bootstrap Entry calls = %d, want two original sides", calls)
	}
	t.Log("original Reader JOIN resumed after one fresh Bootstrap batch of two Control")
	t.Logf("original JOIN payload UTC=%s, original deadlines=%v, Terminal UTC=%s, bytes=%d SHA-256=%x",
		prefixAt.Format(time.RFC3339Nano), originalEnds, time.Now().UTC().Format(time.RFC3339Nano), reader.Proof.Bytes, reader.Proof.SHA256)
}

func rolloverHandoverParent(base, role string) string {
	dir := "permission"
	if role == "publisher" {
		dir = "publisher-permission"
	}
	return filepath.Join(base, dir)
}

func (rollover installedPermissionRollover) pendingRequest(t *testing.T, ctx context.Context, host, base, role string) []byte {
	t.Helper()
	parent := rolloverHandoverParent(base, role)
	var request []byte
	rollover.wait(t, ctx, func() bool {
		raw := rollover.run(t, ctx, host, "if test -f "+parent+"/request && test ! -e "+parent+"/response; then cat "+parent+"/request 2>/dev/null || test ! -e "+parent+"/request; fi")
		decoded, err := admission.DecodePermissionRequest(raw)
		if err == nil && decoded.Permission.NotBefore.Equal(rollover.boundary) {
			request = raw
			return true
		}
		return false
	})
	rollover.wait(t, ctx, func() bool { return !time.Now().Before(rollover.boundary) })
	return request
}

func (rollover installedPermissionRollover) payloadAt(t *testing.T, ctx context.Context, path string) time.Time {
	t.Helper()
	var at time.Time
	rollover.wait(t, ctx, func() bool {
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		if err == nil {
			at, err = time.Parse(time.RFC3339Nano, string(raw))
		}
		if err != nil {
			t.Fatal("read original CLI payload time", err)
		}
		return true
	})
	return at
}

func (rollover installedPermissionRollover) approveRunning(t *testing.T, ctx context.Context, host, base, invocation, journal, role string, request []byte, f *networkAdmissionFixture) [32]byte {
	t.Helper()
	parent := rolloverHandoverParent(base, role)
	response := rollover.approve(t, journal, role, request, f)
	permission, err := admission.DecodePermission(response)
	if err != nil {
		t.Fatal("decode freshly approved Permission", err)
	}
	// Root places only the independently signed response in this fixture's
	// pre-existing private directory. Use one no-replace rename so a reader
	// never observes the response with two hard links.
	script := fmt.Sprintf(`set -eu
cd %s
umask 077
printf '%%s' '%s' | base64 -d > response.rollover-test
chown --reference=request response.rollover-test
sync response.rollover-test
mv --no-copy --no-clobber --no-target-directory -- response.rollover-test response
test ! -e response.rollover-test
sync -f .`, parent, base64.StdEncoding.EncodeToString(response))
	rollover.run(t, ctx, host, script)
	t.Logf("independent %s Permission response published UTC=%s", role, time.Now().UTC().Format(time.RFC3339Nano))
	digest := sha256.Sum256(request)
	wantDigest := hex.EncodeToString(digest[:])
	rollover.wait(t, ctx, func() bool {
		raw := rollover.run(t, ctx, host, "journalctl --no-pager -o cat _SYSTEMD_INVOCATION_ID="+invocation)
		for line := range bytes.SplitSeq(raw, []byte{'\n'}) {
			var event struct {
				Phase  string
				Role   string
				Digest string `json:"request_digest"`
			}
			if json.Unmarshal(line, &event) == nil && event.Phase == "permission-accepted" && event.Role == role && event.Digest == wantDigest {
				return true
			}
		}
		return false
	})
	t.Logf("original Endpoint accepted next-window %s Permission UTC=%s", role, time.Now().UTC().Format(time.RFC3339Nano))
	return permission.PermissionID
}

func (installedPermissionRollover) wait(t *testing.T, ctx context.Context, ready func() bool) {
	t.Helper()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatal("rollover fixture observation exceeded its bound", ctx.Err())
		case <-tick.C:
		}
	}
}

func (installedPermissionRollover) run(t *testing.T, ctx context.Context, host, script string) []byte {
	t.Helper()
	if host != "" {
		return crossHostRun(t, ctx, host, script+"\n")
	}
	command := exec.CommandContext(ctx, "bash", "-s")
	command.Stdin = strings.NewReader(script + "\n")
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("original controlled controller: %v: %s", err, out)
	}
	return out
}

// T5 transfer cost sampling. The installed Endpoint service and the controller
// test unit are read through their own cgroup v2 counters; the virtual link
// between the two disposable guests is selected by the MAC addresses supplied
// by the guest driver. A missing counter is reported as zero and never changes
// a transfer verdict. Boundaries: the Endpoint service delta covers both the
// reader or publisher Endpoint process and every child it started; the
// controller unit delta covers the fixture Route roles and the local journey
// participant in one process tree; link counters count every byte of the
// crossed link once at the named host, so only one host is summed per direction.
type t5CostSample struct {
	endpointCPUMs   uint64
	endpointPeakKiB uint64
	endpointNowKiB  uint64
	unitCPUMs       uint64
	linkRx          uint64
	linkTx          uint64
}

type t5CostProbe struct {
	t         *testing.T
	publisher string
	localMAC  string
	remoteMAC string
}

func newT5CostProbe(t *testing.T, publisherSSH string) t5CostProbe {
	return t5CostProbe{t: t, publisher: publisherSSH, localMAC: os.Getenv("ARDENTS_T5_LINK_MAC"), remoteMAC: os.Getenv("ARDENTS_T5_PUBLISHER_LINK_MAC")}
}

func (p t5CostProbe) sample(ctx context.Context) [2]t5CostSample {
	return [2]t5CostSample{t5LocalCostSample(p.localMAC), p.remoteSample(ctx)}
}

func t5CgroupUsageUsec(dir string) uint64 {
	data, err := os.ReadFile(filepath.Join(dir, "cpu.stat"))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "usage_usec "); ok {
			parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			if err == nil {
				return parsed
			}
		}
	}
	return 0
}

func t5UintFile(path string) uint64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	parsed, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0
	}
	return parsed
}

func t5LocalCostSample(mac string) t5CostSample {
	var sample t5CostSample
	const endpoint = "/sys/fs/cgroup/system.slice/ardents-endpoint.service"
	sample.endpointCPUMs = t5CgroupUsageUsec(endpoint) / 1000
	sample.endpointPeakKiB = t5UintFile(filepath.Join(endpoint, "memory.peak")) / 1024
	sample.endpointNowKiB = t5UintFile(filepath.Join(endpoint, "memory.current")) / 1024
	if data, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if path, ok := strings.CutPrefix(line, "0::"); ok {
				sample.unitCPUMs = t5CgroupUsageUsec(filepath.Join("/sys/fs/cgroup", path)) / 1000
			}
		}
	}
	if mac != "" {
		entries, _ := os.ReadDir("/sys/class/net")
		for _, entry := range entries {
			dir := filepath.Join("/sys/class/net", entry.Name())
			address, err := os.ReadFile(filepath.Join(dir, "address"))
			if err != nil || !strings.EqualFold(strings.TrimSpace(string(address)), mac) {
				continue
			}
			sample.linkRx = t5UintFile(filepath.Join(dir, "statistics", "rx_bytes"))
			sample.linkTx = t5UintFile(filepath.Join(dir, "statistics", "tx_bytes"))
		}
	}
	return sample
}

func (p t5CostProbe) remoteSample(ctx context.Context) t5CostSample {
	script := fmt.Sprintf(`d=/sys/fs/cgroup/system.slice/ardents-endpoint.service
if [ -r "$d/cpu.stat" ]; then awk '$1=="usage_usec"{print "cpu",$2}' "$d/cpu.stat"; fi
if [ -r "$d/memory.peak" ]; then printf 'peak '; cat "$d/memory.peak"; fi
if [ -r "$d/memory.current" ]; then printf 'now '; cat "$d/memory.current"; fi
if [ -n '%s' ]; then for i in /sys/class/net/*; do if [ "$(cat "$i/address" 2>/dev/null)" = '%s' ]; then printf 'net %%s %%s\n' "$(cat "$i/statistics/rx_bytes")" "$(cat "$i/statistics/tx_bytes")"; fi; done; fi
true
`, p.remoteMAC, p.remoteMAC)
	out := crossHostRun(p.t, ctx, p.publisher, script)
	var sample t5CostSample
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 && !(len(fields) == 3 && fields[0] == "net") {
			continue
		}
		value := func(index int) uint64 {
			parsed, _ := strconv.ParseUint(fields[index], 10, 64)
			return parsed
		}
		switch fields[0] {
		case "cpu":
			sample.endpointCPUMs = value(1) / 1000
		case "peak":
			sample.endpointPeakKiB = value(1) / 1024
		case "now":
			sample.endpointNowKiB = value(1) / 1024
		case "net":
			sample.linkRx, sample.linkTx = value(1), value(2)
		}
	}
	return sample
}

func (p t5CostProbe) logTransfer(streams [2]endpointfixture.JourneyStream, before, after [2]t5CostSample) {
	if before == after {
		return
	}
	payloadBytes := streams[0].Bytes + streams[1].Bytes
	if payloadBytes <= 0 {
		return
	}
	payloadMiB := float64(payloadBytes) / (1 << 20)
	for i, name := range [2]string{"reader host", "publisher host"} {
		b, a := before[i], after[i]
		if a.endpointCPUMs < b.endpointCPUMs || a.unitCPUMs < b.unitCPUMs || a.linkRx < b.linkRx || a.linkTx < b.linkTx {
			p.t.Fatalf("T5 cost counters regressed on %s", name)
		}
		endpointCPU := a.endpointCPUMs - b.endpointCPUMs
		unitCPU := a.unitCPUMs - b.unitCPUMs
		rx, tx := a.linkRx-b.linkRx, a.linkTx-b.linkTx
		p.t.Logf("T5 cost %s: endpoint_cpu_ms=%d endpoint_ms_per_mib=%.1f controller_unit_cpu_ms=%d controller_ms_per_mib=%.1f endpoint_cgroup_peak_kib=%d endpoint_cgroup_current_kib=%d link_rx_bytes=%d link_rx_per_payload=%.3f link_tx_bytes=%d link_tx_per_payload=%.3f payload_mib=%.2f",
			name, endpointCPU, float64(endpointCPU)/payloadMiB, unitCPU, float64(unitCPU)/payloadMiB,
			a.endpointPeakKiB, a.endpointNowKiB, rx, float64(rx)/float64(payloadBytes), tx, float64(tx)/float64(payloadBytes), payloadMiB)
	}
}
