//go:build linux && forwarding_platform_native

package nodeinstalled_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	nodeplanschema "github.com/dianabuilds/ardents-network/internal/domain/node/plan"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dianabuilds/ardents-network/internal/domain/hosting"
	"github.com/dianabuilds/ardents-network/internal/domain/network/duty"
	"github.com/dianabuilds/ardents-network/internal/domain/network/state"
	"github.com/dianabuilds/ardents-network/internal/domain/release/infrastructure"
	"github.com/dianabuilds/ardents-network/internal/domain/release/infrastructure/launch"
	"github.com/dianabuilds/ardents-network/internal/host/systemd"
	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
	networkfixture "github.com/dianabuilds/ardents-network/tests/epochfixture/network"
	networkinputs "github.com/dianabuilds/ardents-network/tests/networkfixture"
	releasefixture "github.com/dianabuilds/ardents-network/tests/releasefixture"
)

// Installed Forwarding operator acceptance (#604 FJD stage C) against the REAL
// platform systemd manager: the mandatory privileged platform check runs as the
// actual ExecStartPre of ardents-forwarding.service, node forwarding
// --retained-config runs as the shared fixed ardents-node main process, and
// stop/relaunch/forward program change/crash recovery follow the operator
// procedure. The crash leg uses the bounded node forwarding repair-retained
// (stage B) against real failed-unit manager facts, per-unit cgroup and procfs
// quiescence. This is the native installed evidence gate before the transitional
// Forwarding orchestration retires (stage D, ADR-0125).
//
// The first installation runs the fresh --config composition under a transient
// envelope to create the participation and receiving histories; the installed
// unit then opens them retained. Honest limits: one fixture Release authority and
// one operator, not independent participants or whole-host privacy qualification.
// The forward executable is a distinct build of the same checked source.
// Each live phase completes an authenticated Prefix through the installed
// Entry and checks its durable Forward spend.

type forwardingPlatformStand struct {
	ns                string
	binaryBytes       []byte
	base              string
	distribution      string
	releaseRoot       string
	programDir        string
	program           string
	etcDir            string
	rolesBase         string
	stateRoot         string
	participationRoot string
	spendRoot         string
	hostingRoot       string
	clockPath         string
	planPath          string
	launchPath        string
	certPath          string
	keyPath           string
	launch            launch.Declaration
	pin               string
	unit              []byte
	uid               int
	authority         *releasefixture.ReleaseAuthority
	networkPlan       state.AuthorityDeclaration
	workload          installedRouteFixture
	nodeID            [32]byte
	familyID          [32]byte
	sockets           map[[32]byte]func()
}

func TestNativeForwardingPlatformInstalledLifecycle(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("Forwarding installed qualification requires a root driver")
	}
	if _, err := exec.Command("/usr/bin/busctl", "--system", "--no-pager", "call", "org.freedesktop.systemd1", "/org/freedesktop/systemd1", "org.freedesktop.DBus.Properties", "Get", "ss", "org.freedesktop.systemd1.Manager", "Version").Output(); err != nil {
		t.Fatal("real platform systemd manager unavailable:", err)
	}
	stand := provisionForwardingPlatformStand(t, true)

	// First installed launch: the real ExecStartPre check accepts the genuine
	// provisioned delivery against the loaded manager, then the retained runtime
	// claims the original node-duty producer and listens.
	startForwardingPlatformUnit(t)
	invocation := waitForwardingPlatformReady(t, stand, "first launch")
	forwardingPlatformProducerPresent(t, stand, true, "first launch")
	if out, err := runAsInstalledNode(t, stand.program, "node", "forwarding", "repair-retained", stand.planPath); err == nil {
		t.Fatal("repair accepted a live invocation", string(out))
	}
	invocation.stop(t, "first launch")
	forwardingPlatformProducerPresent(t, stand, false, "first completion")
	if out, err := runAsInstalledNode(t, stand.program, "node", "forwarding", "repair-retained", stand.planPath); err == nil {
		t.Fatal("repair accepted a clean root", string(out))
	}

	// Retained relaunch over the same histories.
	startForwardingPlatformUnit(t)
	invocation = waitForwardingPlatformReady(t, stand, "relaunch")
	invocation.stop(t, "relaunch")
	forwardingPlatformProducerPresent(t, stand, false, "relaunch completion")

	// Forward program change: a distinct working executable authenticated against
	// the retained floors through the same mandatory pre-start check.
	forwardBytes := compiledForwardingPlatformCommand(t)
	if err := os.RemoveAll(stand.distribution); err != nil {
		t.Fatal(err)
	}
	releasefixture.InfrastructureDistribution(t, stand.base, forwardBytes, stand.authority, 2, nil, "forwarding", []byte(systemd.InfrastructureTemplate()))
	if err := os.WriteFile(stand.program, forwardBytes, 0555); err != nil {
		t.Fatal(err)
	}
	startForwardingPlatformUnit(t)
	invocation = waitForwardingPlatformReady(t, stand, "forward launch")
	invocation.stop(t, "forward launch")
	// Rollback to the committed predecessor must refuse before serving.
	if err := os.RemoveAll(stand.distribution); err != nil {
		t.Fatal(err)
	}
	releasefixture.InfrastructureDistribution(t, stand.base, stand.binaryBytes, stand.authority, 1, nil, "forwarding", []byte(systemd.InfrastructureTemplate()))
	if err := os.WriteFile(stand.program, stand.binaryBytes, 0555); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "systemctl", "start", "ardents-forwarding.service").CombinedOutput(); err == nil {
		t.Fatal("backward program change accepted", string(out))
	}
	if err := os.RemoveAll(stand.distribution); err != nil {
		t.Fatal(err)
	}
	releasefixture.InfrastructureDistribution(t, stand.base, forwardBytes, stand.authority, 2, nil, "forwarding", []byte(systemd.InfrastructureTemplate()))
	if err := os.WriteFile(stand.program, forwardBytes, 0555); err != nil {
		t.Fatal(err)
	}

	// Crash recovery: a killed invocation supplies no completion evidence; the
	// live node-duty fence stays retained, a plain start refuses, and the bounded
	// repair against real manager facts removes exactly that producer.
	startForwardingPlatformUnit(t)
	crashed := waitForwardingPlatformReady(t, stand, "crash launch")
	forwardingPlatformProducerPresent(t, stand, true, "crash launch")
	if err := exec.Command("systemctl", "kill", "--kill-whom=main", "--signal=SIGKILL", "ardents-forwarding.service").Run(); err != nil {
		t.Fatal("original crash signal", err)
	}
	waitForwardingPlatformFailed(t)
	crashed.requireCrashWithoutTerminal(t)
	forwardingPlatformProducerPresent(t, stand, true, "after crash")
	// A plain start must refuse the retained producer. Type=exec returns once the
	// main process forks, so the runtime's asynchronous refusal is observed as the
	// unit reaching failed state (an adopting runtime would stay active).
	_ = exec.CommandContext(t.Context(), "systemctl", "start", "ardents-forwarding.service").Run()
	waitForwardingPlatformFailed(t)
	forwardingPlatformProducerPresent(t, stand, true, "after refused relaunch")
	denyRepairVersionQuery(t)
	out, err := runAsInstalledNode(t, stand.program, "node", "forwarding", "repair-retained", stand.planPath)
	if err != nil || !bytes.Contains(out, []byte("repaired")) {
		t.Fatal("bounded repair against real manager facts", string(out), err)
	}
	forwardingPlatformProducerPresent(t, stand, false, "after repair")
	startForwardingPlatformUnit(t)
	invocation = waitForwardingPlatformReady(t, stand, "post-repair launch")
	invocation.stop(t, "post-repair launch")

	// Causal pre-effect refusals against the committed delivery.
	original, err := os.ReadFile(stand.program)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Clone(original)
	changed[len(changed)-1] ^= 1
	if err := os.WriteFile(stand.program, changed, 0555); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "systemctl", "start", "ardents-forwarding.service").CombinedOutput(); err == nil {
		t.Fatal("substituted program accepted", string(out))
	}
	if err := os.WriteFile(stand.program, original, 0555); err != nil {
		t.Fatal(err)
	}
	launchRaw, err := os.ReadFile(stand.launchPath)
	if err != nil {
		t.Fatal(err)
	}
	foreign := bytes.Replace(launchRaw, []byte(stand.launch.ConfigSHA256), []byte(strings.Repeat("0", 64)), 1)
	if err := os.WriteFile(stand.launchPath, foreign, 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "systemctl", "start", "ardents-forwarding.service").CombinedOutput(); err == nil {
		t.Fatal("foreign launch pin accepted", string(out))
	}
	if err := os.WriteFile(stand.launchPath, launchRaw, 0644); err != nil {
		t.Fatal(err)
	}
	startForwardingPlatformUnit(t)
	invocation = waitForwardingPlatformReady(t, stand, "restored launch")
	invocation.stop(t, "restored launch")
}

// Each input remains valid and pinned at its exact runtime byte limit. The
// same root-controlled declaration with one oversized input must fail in the
// actual platform unit command before a unit can be rendered.
func TestNativeForwardingPreflightRejectsOversizedInputs(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("Forwarding installed qualification requires a root driver")
	}
	stand := provisionForwardingPlatformStand(t, false)
	enrolled := filepath.Join(stand.distribution, infrastructure.ProgramName)
	if out, err := exec.CommandContext(t.Context(), enrolled, "platform", "unit", stand.launchPath).CombinedOutput(); err != nil {
		t.Fatalf("ordinary pinned inputs refused: %v: %s", err, out)
	}
	for _, input := range []struct {
		name  string
		path  string
		limit int
		plan  bool
	}{
		{"plan", stand.planPath, 16 << 10, true},
		{"certificate", stand.certPath, 8 << 10, false},
		{"key", stand.keyPath, 8 << 10, false},
	} {
		t.Run(input.name, func(t *testing.T) {
			original, err := os.ReadFile(input.path)
			if err != nil || len(original) > input.limit {
				t.Fatalf("invalid input fixture: size=%d err=%v", len(original), err)
			}
			defer func() {
				if err := os.WriteFile(input.path, original, 0); err != nil {
					t.Error(err)
				}
			}()
			decl := stand.launch
			decl.Inputs = make(map[string]string, len(stand.launch.Inputs))
			for name, digest := range stand.launch.Inputs {
				decl.Inputs[name] = digest
			}
			sizes := []int{input.limit, input.limit + 1}
			if input.plan {
				sizes = append(sizes, 20<<10)
			}
			for _, size := range sizes {
				body := append(bytes.Clone(original), bytes.Repeat([]byte(" "), size-len(original))...)
				if err := os.WriteFile(input.path, body, 0); err != nil {
					t.Fatal(err)
				}
				if input.plan {
					decl.ConfigSHA256 = releasefixture.FixtureDigest(body)
				} else {
					decl.Inputs[input.path] = releasefixture.FixtureDigest(body)
				}
				declaration, err := json.Marshal(decl)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(stand.launchPath, append(declaration, '\n'), 0); err != nil {
					t.Fatal(err)
				}
				out, err := exec.CommandContext(t.Context(), enrolled, "platform", "unit", stand.launchPath).CombinedOutput()
				if size == input.limit && err != nil {
					t.Fatalf("%d-byte %s refused: %v: %s", size, input.name, err, out)
				}
				if size > input.limit && err == nil {
					t.Errorf("%d-byte %s accepted", size, input.name)
				}
			}
		})
	}
}

func TestNativeForwardingPreflightChecksNodeKeyAccess(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("Forwarding installed qualification requires a root driver")
	}
	stand := provisionForwardingPlatformStand(t, false)
	enrolled := filepath.Join(stand.distribution, infrastructure.ProgramName)
	checkStart := func(t *testing.T, admit bool) {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "systemctl", "start", "ardents-forwarding.service").CombinedOutput()
		if (err == nil) != admit {
			t.Errorf("pre-start admission=%t, want %t: %v: %s", err == nil, admit, err, out)
		}
		if err == nil && admit {
			original := observeInstalledInvocation(t, "ardents-forwarding.service", "node.forwarding")
			original.waitListening(t, "key access")
			original.stop(t, "key access")
		} else {
			_ = exec.Command("systemctl", "stop", "ardents-forwarding.service").Run()
		}
		_ = exec.Command("systemctl", "reset-failed", "ardents-forwarding.service").Run()
	}
	for _, tc := range []struct {
		name    string
		uid     int
		gid     int
		mode    os.FileMode
		canRead bool
		admit   bool
		offline bool
	}{
		{"service-owned", stand.uid, stand.uid, 0600, true, true, true},
		{"service-unreadable", stand.uid, stand.uid, 0200, false, false, true},
		{"root-only", 0, 0, 0600, false, false, true},
		{"root-bootstrap-read-only", 0, 0, 0400, false, false, true},
		{"root-bootstrap-owner-executable", 0, 0, 0500, false, false, true},
		{"protected-node-group", 0, stand.uid, 0640, true, true, true},
		{"foreign-group", 0, 0, 0640, false, false, false},
		{"writable-node-group", 0, stand.uid, 0660, true, false, false},
		{"world-readable", stand.uid, stand.uid, 0644, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.Chown(stand.keyPath, tc.uid, tc.gid); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(stand.keyPath, tc.mode); err != nil {
				t.Fatal(err)
			}
			_, readErr := runAsInstalledNode(t, "/usr/bin/test", "-r", stand.keyPath)
			if (readErr == nil) != tc.canRead {
				t.Fatalf("service account read=%t, want %t: %v", readErr == nil, tc.canRead, readErr)
			}
			out, err := exec.CommandContext(t.Context(), enrolled, "platform", "unit", stand.launchPath).CombinedOutput()
			if (err == nil) != tc.offline {
				t.Errorf("offline unit admission=%t, want %t: %v: %s", err == nil, tc.offline, err, out)
			}
			checkStart(t, tc.admit)
		})
	}
	// The protected root:Node group key must also be consumed by the actual
	// systemd-launched process, not merely by the privileged preflight.
	if err := os.Chown(stand.keyPath, 0, stand.uid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stand.keyPath, 0640); err != nil {
		t.Fatal(err)
	}
	t.Run("unsearchable parent", func(t *testing.T) {
		if err := os.Chmod(stand.etcDir, 0700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(stand.etcDir, 0755) })
		if _, err := runAsInstalledNode(t, "/usr/bin/test", "-r", stand.keyPath); err == nil {
			t.Fatal("service account crossed a root-only parent")
		}
		checkStart(t, false)
	})
	t.Run("extended parent ACL", func(t *testing.T) {
		// The named service entry permits traversal here. The Node preflight
		// still refuses extended ACLs because another named entry can override
		// mode bits without changing the retained owner or group.
		setNodeFixtureACL(t, stand.etcDir, stand.uid, 7, 5, 5, 5)
		if _, err := runAsInstalledNode(t, "/usr/bin/test", "-r", stand.keyPath); err != nil {
			t.Fatalf("fixture ACL unexpectedly denied the service account: %v", err)
		}
		checkStart(t, false)
	})
	t.Run("extended key ACL", func(t *testing.T) {
		setNodeFixtureACL(t, stand.keyPath, stand.uid, 6, 0, 4, 0)
		if _, err := runAsInstalledNode(t, "/usr/bin/test", "-r", stand.keyPath); err == nil {
			t.Fatal("named ACL denial did not prevent the service account reading the key")
		}
		checkStart(t, false)
	})
	startForwardingPlatformUnit(t)
	original := waitForwardingPlatformReady(t, stand, "protected-key launch")
	original.stop(t, "protected-key launch")
}

func setNodeFixtureACL(t *testing.T, path string, uid int, owner, named, group, other uint16) {
	t.Helper()
	acl := make([]byte, 4+5*8)
	binary.LittleEndian.PutUint32(acl, 2)
	entries := []struct {
		tag, perm uint16
		id        uint32
	}{
		{1, owner, ^uint32(0)}, {2, named, uint32(uid)}, {4, group, ^uint32(0)},
		{16, group, ^uint32(0)}, {32, other, ^uint32(0)},
	}
	for i, entry := range entries {
		offset := 4 + i*8
		binary.LittleEndian.PutUint16(acl[offset:], entry.tag)
		binary.LittleEndian.PutUint16(acl[offset+2:], entry.perm)
		binary.LittleEndian.PutUint32(acl[offset+4:], entry.id)
	}
	if err := syscall.Setxattr(path, "system.posix_acl_access", acl, 0); err != nil {
		t.Fatalf("invalid environment: POSIX ACL fixture unavailable: %v", err)
	}
	t.Cleanup(func() {
		if err := syscall.Removexattr(path, "system.posix_acl_access"); err != nil {
			t.Error(err)
		}
	})
}

// A stopped invocation must be recoverable with only GetUnit and its typed
// GetAll observations. Restrict the disposable service account on the real bus.
func denyRepairVersionQuery(t *testing.T) {
	t.Helper()
	const policy = `<busconfig><policy user="ardents-node"><deny send_interface="org.freedesktop.DBus.Properties" send_member="Get"/></policy></busconfig>`
	config, err := os.CreateTemp("/etc/dbus-1/system.d", "ardents-repair-*.conf")
	if err != nil {
		t.Fatal(err)
	}
	reload := func() {
		t.Helper()
		out, err := exec.Command("busctl", "--system", "call", "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "ReloadConfig").CombinedOutput()
		if err != nil {
			t.Fatalf("reload test bus policy: %s: %v", out, err)
		}
	}
	t.Cleanup(func() {
		if err := os.Remove(config.Name()); err != nil {
			t.Error(err)
		}
		reload()
	})
	_, writeErr := config.WriteString(policy)
	if err := errors.Join(writeErr, config.Chmod(0644), config.Close()); err != nil {
		t.Fatal(err)
	}
	reload()
	out, err := runAsInstalledNode(t, "/usr/bin/busctl", "--system", "get-property", "org.freedesktop.systemd1", "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager", "Version")
	if err == nil || !(bytes.Contains(out, []byte("denied")) || bytes.Contains(out, []byte("Rejected send message"))) {
		t.Fatalf("expected the test account's manager version query to be denied: %s: %v", out, err)
	}
}

func TestNativeForwardingUnmeteredInstallation(t *testing.T) {
	stand := provisionForwardingPlatformStand(t, false)
	startForwardingPlatformUnit(t)
	original := waitForwardingPlatformReady(t, stand, "unmetered relay")
	original.stop(t, "unmetered relay")
	forwardingPlatformProducerPresent(t, stand, false, "unmetered relay completion")
}

func provisionForwardingPlatformStand(t *testing.T, metered bool) *forwardingPlatformStand {
	t.Helper()
	ctx := t.Context()
	binary := buildNodeCommand(t)
	binaryBytes, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	stand := &forwardingPlatformStand{ns: fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano()), binaryBytes: binaryBytes}
	stand.base = filepath.Join("/var/lib/ardents", "forwarding-installed-"+stand.ns)
	stand.distribution = filepath.Join(stand.base, "distribution")
	stand.releaseRoot = filepath.Join(stand.base, "release-trust")
	stand.programDir = filepath.Join("/usr/lib/ardents", "forwarding-installed-"+stand.ns)
	stand.program = filepath.Join(stand.programDir, "ardents-next")
	stand.etcDir = filepath.Join("/etc/ardents", "forwarding-installed-"+stand.ns)
	stand.rolesBase = filepath.Join("/var/lib/ardents/roles/forwarding", "installed-"+stand.ns)
	stand.stateRoot = filepath.Join(stand.rolesBase, "state")
	stand.participationRoot = filepath.Join(stand.rolesBase, "participation")
	stand.spendRoot = filepath.Join(stand.rolesBase, "spend")
	stand.clockPath = filepath.Join(stand.rolesBase, "clock")
	stand.planPath = filepath.Join(stand.etcDir, "forwarding.json")
	stand.launchPath = filepath.Join(stand.etcDir, "launch.json")
	stand.certPath = filepath.Join(stand.etcDir, "node.crt")
	stand.keyPath = filepath.Join(stand.etcDir, "node.key")

	stand.uid = createInstalledNodeAccount(t)
	t.Cleanup(func() { cleanupForwardingPlatformStand(t, stand) })
	for _, dir := range []string{stand.base, stand.releaseRoot, stand.programDir, stand.etcDir, stand.rolesBase} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(stand.releaseRoot, 0700); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{stand.stateRoot, stand.participationRoot, stand.spendRoot} {
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(root, stand.uid, stand.uid); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(stand.clockPath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	clockStop, clockJoined := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(clockJoined)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-clockStop:
				return
			case now := <-ticker.C:
				if err := os.Chtimes(stand.clockPath, now, now); err != nil {
					t.Error("clock observation updater", err)
					return
				}
			}
		}
	}()
	t.Cleanup(func() { close(clockStop); <-clockJoined })

	processfixture.WaitAdmissionHour(t)
	spec, issuerPlan, inventory := networkinputs.PrepareNetworkGenesis(t, t.TempDir())
	stand.sockets = make(map[[32]byte]func())
	certificates := make(map[[32]byte]tls.Certificate)
	carrier := spec.Nodes[1].Carrier
	processfixture.AddRouteFixtureNodes(t, &spec, stand.sockets, certificates, "127.0.0.1", carrier, true, 3, false, false)
	bundle, err := networkfixture.BuildClosed(spec)
	if err != nil {
		t.Fatal(err)
	}
	networkinputs.PrepareIssuer(t, &issuerPlan, inventory, spec, bundle.Nodes[0], sha256.Sum256(bundle.Profile))
	stand.workload = prepareInstalledRouteFixture(t, spec, bundle, issuerPlan, stand.clockPath, stand.sockets, certificates)
	stand.nodeID = stand.workload.selectForwarding(t, binary)

	var key [32]byte
	copy(key[:], spec.Authority.Public().(ed25519.PublicKey))
	stand.networkPlan = state.AuthorityDeclaration{Root: stand.stateRoot, NetworkID: spec.NetworkID, Authorities: [][32]byte{key}, Threshold: 1, ProfileAuthority: key, ClockObservationFile: stand.clockPath}
	config, err := stand.networkPlan.Config()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := state.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.AcceptEpoch(ctx, bundle.Epoch.Raw, bundle.Epoch.Inputs, bundle.Epoch.Materials); err != nil {
		_ = owner.Close()
		t.Fatal(err)
	}
	if _, err := owner.AcceptClosedProfile(bundle.Profile); err != nil {
		_ = owner.Close()
		t.Fatal(err)
	}
	view, viewErr := owner.CurrentRuntime()
	closeErr := owner.Close()
	if viewErr != nil || closeErr != nil {
		t.Fatal("observe seeded forwarding State:", viewErr, closeErr)
	}
	if err := chownInstalledNodeTree(stand.stateRoot, stand.uid); err != nil {
		t.Fatal(err)
	}
	member, err := view.Member(stand.nodeID, view.ObservedAt())
	if err != nil {
		t.Fatal(err)
	}
	stand.familyID = member.FamilyID

	certificate := certificates[stand.nodeID]
	certBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})
	keyDER, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	keyBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	clear(keyDER)
	if err := os.WriteFile(stand.certPath, certBytes, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stand.keyPath, keyBytes, 0600); err != nil {
		t.Fatal(err)
	}
	certDigest := releasefixture.FixtureDigest(certBytes)
	keyDigest := releasefixture.FixtureDigest(keyBytes)
	clear(keyBytes)
	if err := os.Chown(stand.keyPath, stand.uid, stand.uid); err != nil {
		t.Fatal(err)
	}

	plan := map[string]any{"network": stand.networkPlan, "node_id": stand.nodeID, "process_profile": nodeplanschema.ForwardingProfile,
		"participation_root": stand.participationRoot, "spend_root": stand.spendRoot,
		"certificate": stand.certPath, "private_key": stand.keyPath,
		"retirement_wait_ms": 5000}
	writable := []string{stand.stateRoot, stand.participationRoot, stand.spendRoot}
	if metered {
		start := time.Now().UTC().Truncate(time.Hour)
		const sharedHosting = "/var/lib/ardents/roles/hosting"
		if err := hosting.Initialize(sharedHosting, hosting.Policy{Provider: "Forwarding installed test", Start: start, End: start.Add(2 * time.Hour), Unit: "MiB", Quantity: 100, Directions: "tx+rx", Interfaces: []string{"lo"}, LowWatermarkBytes: 1000}); err != nil {
			t.Fatal(err)
		}
		stand.hostingRoot = sharedHosting // Initialize exclusively created this directory.
		if err := chownInstalledNodeTree(stand.hostingRoot, stand.uid); err != nil {
			t.Fatal(err)
		}

		plan["hosting_root"] = stand.hostingRoot
		plan["work"] = hosting.Traffic{Tx: 32 << 20, Rx: 32 << 20}
		plan["termination"] = hosting.Traffic{Tx: 64 << 10, Rx: 64 << 10}
		writable = append(writable, stand.hostingRoot)
	}
	planRaw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stand.planPath, planRaw, 0644); err != nil {
		t.Fatal(err)
	}

	stand.authority = releasefixture.NewReleaseAuthority(t, releasefixture.InfrastructureReference().Add(365*24*time.Hour))
	_, inventoryPin, _ := releasefixture.InfrastructureDistribution(t, stand.base, binaryBytes, stand.authority, 1, nil, "forwarding", []byte(systemd.InfrastructureTemplate()))
	if err := os.WriteFile(stand.program, binaryBytes, 0555); err != nil {
		t.Fatal(err)
	}
	stand.launch = launch.Declaration{
		Role:          "forwarding",
		Distribution:  stand.distribution,
		ReleaseRoot:   stand.releaseRoot,
		Environment:   "h3-test",
		Network:       "new-release-test",
		Program:       stand.program,
		Configuration: stand.planPath,
		ConfigSHA256:  releasefixture.FixtureDigest(planRaw),
		WritableRoots: writable,
		Inputs: map[string]string{
			stand.certPath: certDigest,
			stand.keyPath:  keyDigest,
		},
	}
	launchRaw, err := json.Marshal(stand.launch)
	if err != nil {
		t.Fatal(err)
	}
	launchRaw = append(launchRaw, '\n')
	stand.pin = releasefixture.FixtureDigest(launchRaw)
	if err := os.WriteFile(stand.launchPath, launchRaw, 0644); err != nil {
		t.Fatal(err)
	}
	enrolled := filepath.Join(stand.distribution, infrastructure.ProgramName)
	if out, err := exec.CommandContext(ctx, enrolled, "platform", "initialize-trust", stand.launchPath, inventoryPin).CombinedOutput(); err != nil {
		t.Fatal("explicit installed first pin", string(out), err)
	}
	unitOut, err := exec.CommandContext(ctx, enrolled, "platform", "unit", stand.launchPath).CombinedOutput()
	if err != nil {
		t.Fatal("platform unit render", string(unitOut), err)
	}
	stand.unit = unitOut
	if !bytes.Contains(stand.unit, []byte("ExecStartPre=+:")) || !bytes.Contains(stand.unit, []byte("node forwarding --retained-config "+stand.planPath)) {
		t.Fatal("rendered unit lacks the mandatory precheck or retained runtime", string(stand.unit))
	}
	if err := os.WriteFile("/etc/systemd/system/ardents-forwarding.service", stand.unit, 0644); err != nil {
		t.Fatal(err)
	}
	// Keep an installed, inactive sibling visible throughout startup and crash repair.
	const sibling = "/run/systemd/system/ardents-join.service"
	f, err := os.OpenFile(sibling, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(sibling); err != nil {
			t.Error(err)
		}
	})
	_, writeErr := f.WriteString("[Service]\nType=oneshot\nExecStart=/usr/bin/true\n")
	if err := errors.Join(writeErr, f.Close()); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("systemctl", "daemon-reload").Run(); err != nil {
		t.Fatal("daemon-reload", err)
	}

	for property, want := range map[string]string{"FragmentPath": sibling, "ActiveState": "inactive"} {
		out, err := exec.CommandContext(ctx, "systemctl", "show", "--value", "--property="+property, "ardents-join.service").Output()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatal("sibling service", property, string(out), err)
		}
	}

	// First installation: the fresh --config composition creates the participation
	// and receiving histories under a transient envelope, then joins cleanly. The
	// installed unit subsequently opens those histories retained.
	stand.sockets[stand.nodeID]()
	preinitForwardingHistories(t, stand, stand.planPath)
	return stand
}

// preinitForwardingHistories runs the fresh --config composition under a
// transient envelope to create the participation and receiving histories, then
// joins cleanly. The installed unit subsequently opens those histories retained.
func preinitForwardingHistories(t *testing.T, stand *forwardingPlatformStand, planPath string) {
	t.Helper()
	unit := fmt.Sprintf("ardents-forwarding-preinit-%d-%d.service", os.Getpid(), time.Now().UnixNano())
	cmd := exec.CommandContext(t.Context(), "systemd-run", "--quiet", "--wait", "--pipe", "--collect", "--unit="+unit,
		"--property=CPUQuota=100%", "--property=CPUQuotaPeriodSec=100ms", "--property=MemoryMax=1G", "--property=MemoryHigh=768M", "--property=TasksMax=256", "--property=LimitNOFILE=1024", "--property=RuntimeMaxSec=120s",
		fmt.Sprintf("--property=User=%d", stand.uid), fmt.Sprintf("--property=Group=%d", stand.uid),
		"--setenv=GOMAXPROCS=1", "--setenv=GOMEMLIMIT=512MiB", "--", stand.program, "node", "forwarding", "--config", planPath)
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var event map[string]string
	if err := json.NewDecoder(stdout).Decode(&event); err != nil || event["operation"] != "node.forwarding" || event["phase"] != "listening" {
		_ = exec.Command("systemctl", "stop", unit).Run()
		_ = cmd.Wait()
		t.Fatal("preinit fresh Forwarding startup refused", event, err, diagnostic.String())
	}
	if err := exec.Command("systemctl", "kill", "--kill-whom=main", "--signal=SIGINT", unit).Run(); err != nil {
		t.Fatal("preinit stop signal", err)
	}
	_ = cmd.Wait()
	_ = stdout.Close()
}

// compiledForwardingPlatformCommand builds a distinct working executable of the
// same checked source (canonical flags without -w), a genuine forward artifact.
func compiledForwardingPlatformCommand(t *testing.T) []byte {
	t.Helper()
	dir, err := os.MkdirTemp("", "ardents-forward-platform-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "ardents-next")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=false", "-o", path, "./cmd/ardents-next")
	cmd.Dir = nodeCommandBuild.Repository
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal("forward command build", string(out), err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func startForwardingPlatformUnit(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "systemctl", "start", "ardents-forwarding.service").CombinedOutput(); err != nil {
		t.Fatalf("installed Forwarding start: %v\n%s\njournal:\n%s", err, out, forwardingPlatformJournal(t))
	}
}

func waitForwardingPlatformFailed(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if exec.Command("systemctl", "is-failed", "ardents-forwarding.service").Run() == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("killed unit did not reach failed state", forwardingPlatformJournal(t))
}

func forwardingPlatformJournal(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("journalctl", "-u", "ardents-forwarding.service", "-o", "cat", "-n", "60", "--no-pager").Output()
	if err != nil {
		return "journal unavailable: " + err.Error()
	}
	return string(out)
}

func waitForwardingPlatformReady(t *testing.T, stand *forwardingPlatformStand, phase string) installedInvocation {
	t.Helper()
	original := observeInstalledInvocation(t, "ardents-forwarding.service", "node.forwarding")
	original.waitListening(t, phase)
	stand.workload.verifyForwarding(t, stand.program, stand.spendRoot, stand.nodeID, phase)
	original.requireCurrent(t)
	return original
}

func forwardingPlatformProducerPresent(t *testing.T, stand *forwardingPlatformStand, want bool, phase string) {
	t.Helper()
	conflict, err := duty.ReadConflict(stand.participationRoot, time.Now, stand.nodeID, stand.familyID)
	if err != nil || conflict != want {
		t.Fatal(phase, "node-duty producer presence", conflict, want, err)
	}
}

func cleanupForwardingPlatformStand(t *testing.T, stand *forwardingPlatformStand) {
	t.Helper()
	_ = exec.Command("systemctl", "stop", "ardents-forwarding.service").Run()
	_ = os.Remove("/etc/systemd/system/ardents-forwarding.service")
	_ = exec.Command("systemctl", "daemon-reload").Run()
	_ = exec.Command("userdel", "ardents-node").Run()
	_ = exec.Command("groupdel", "ardents-node").Run()
	_ = os.RemoveAll(stand.etcDir)
	_ = os.RemoveAll(stand.programDir)
	_ = os.RemoveAll(stand.base)
	_ = os.RemoveAll(stand.rolesBase)
	if stand.hostingRoot != "" {
		if err := os.RemoveAll(stand.hostingRoot); err != nil {
			t.Error(err)
		}
	}
}
