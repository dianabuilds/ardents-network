//go:build linux && document_worker_installed

package endpoint_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const authorizationAccount = "ardents-authorization"

func installedRun(t *testing.T, program string, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), program, args...)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("installed Authorization %s %s: %v: %s", filepath.Base(program), args[0], err, raw)
	}
	return raw
}

func authorizationDirectory(t *testing.T, parent string) string {
	t.Helper()
	if err := os.MkdirAll(parent, 0755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(parent, "journey-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func authorizationPrincipal(t *testing.T) (int, int) {
	t.Helper()
	if os.Getenv("ARDENTS_DISPOSABLE_TEST_GUEST") != "1" || os.Geteuid() != 0 {
		t.Fatal("requires a disposable Ubuntu guest")
	}
	if _, err := user.Lookup(authorizationAccount); err == nil {
		t.Fatal("Authorization principal already present")
	}
	installedRun(t, "useradd", "--system", "--user-group", "--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", "--no-create-home", authorizationAccount)
	t.Cleanup(func() {
		if out, err := exec.Command("userdel", authorizationAccount).CombinedOutput(); err != nil {
			t.Errorf("remove Authorization principal: %v %s", err, out)
		}
	})
	u, err := user.Lookup(authorizationAccount)
	if err != nil {
		t.Fatal(err)
	}
	uid, e1 := strconv.Atoi(u.Uid)
	gid, e2 := strconv.Atoi(u.Gid)
	if e1 != nil || e2 != nil || uid <= 0 || gid <= 0 {
		t.Fatal("invalid Authorization principal")
	}
	return uid, gid
}

// Only newly prepared, closed fixture roots are handed to this principal.
// The complete existing journal and its current checkpoint move together.
func assignAuthorizationRoot(t *testing.T, root string, uid, gid int) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected entry in Authorization fixture root")
		}
		return os.Chown(path, uid, gid)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func authorizationMove(t *testing.T, old, dst string) {
	t.Helper()
	if err := os.Rename(old, dst); err != nil {
		t.Fatal(err)
	}
}

func authorizationDigest(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(data)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func authorizationMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func preinitializeAuthorization(t *testing.T, program, plan string) {
	t.Helper()
	unit := fmt.Sprintf("ardents-authorization-fresh-%d-%d.service", os.Getpid(), time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemd-run", "--quiet", "--wait", "--pipe", "--collect", "--unit="+unit,
		"--property=User="+authorizationAccount, "--property=Group="+authorizationAccount, "--property=RuntimeMaxSec=80s", "--", program, "node", "authorization", "--config", plan)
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
	err = json.NewDecoder(stdout).Decode(&event)
	if err != nil || event["phase"] != "listening" || event["outcome"] != "original-duty" || event["operation"] != "node.authorization" {
		_ = exec.Command("systemctl", "stop", unit).Run()
		_ = cmd.Wait()
		t.Fatalf("fresh Authorization failed: phase=%s outcome=%s first_failure=%s first_owner=%s cleanup_owner=%s decode=%v stderr=%s",
			event["phase"], event["outcome"], event["first_failure"], event["first_owner"], event["cleanup_owner"], err, diagnostic.String())
	}
	if err := exec.CommandContext(ctx, "systemctl", "kill", "--kill-whom=main", "--signal=SIGINT", unit).Run(); err != nil {
		_ = exec.Command("systemctl", "stop", unit).Run()
		_ = cmd.Wait()
		t.Fatal("interrupt fresh Authorization", err)
	}
	if err := cmd.Wait(); err == nil || cmd.ProcessState.ExitCode() != 130 || !authorizationEvent(diagnostic.Bytes(), "joined", "canceled") {
		t.Fatal("fresh Authorization failed to join", err, diagnostic.String())
	}
}

func authorizationEvent(raw []byte, phase, outcome string) bool {
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		var event struct{ Operation, Phase, Outcome string }
		if json.Unmarshal(line, &event) == nil && event.Operation == "node.authorization" && event.Phase == phase && event.Outcome == outcome {
			return true
		}
	}
	return false
}

func startAuthorizationUnit(t *testing.T, program, unit string, uid int) string {
	t.Helper()
	installedRun(t, "systemctl", "start", unit)
	invocation := strings.TrimSpace(string(installedRun(t, "systemctl", "show", "-p", "InvocationID", "--value", unit)))
	if len(invocation) != 32 {
		t.Fatal("missing installed Authorization invocation")
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		journal := installedRun(t, "journalctl", "--no-pager", "-o", "cat", "_SYSTEMD_INVOCATION_ID="+invocation)
		if authorizationEvent(journal, "listening", "original-duty") {
			pid := strings.TrimSpace(string(installedRun(t, "systemctl", "show", "-p", "MainPID", "--value", unit)))
			proc := filepath.Join("/proc", pid)
			actual, err := os.Stat(filepath.Join(proc, "exe"))
			original, e2 := os.Stat(program)
			status, e3 := os.ReadFile(filepath.Join(proc, "status"))
			if err != nil || e2 != nil || e3 != nil || !os.SameFile(actual, original) || !bytes.Contains(status, []byte(fmt.Sprintf("\nUid:\t%d\t%d\t%d\t%d\n", uid, uid, uid, uid))) {
				t.Fatal("installed Authorization executable or UID changed")
			}
			return invocation
		}
		if exec.Command("systemctl", "is-active", "--quiet", unit).Run() != nil {
			t.Fatalf("installed Authorization exited before listening: %s", journal)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("installed Authorization listening deadline")
	return ""
}

func (e *installedEnrollment) serveInstalled(t *testing.T, config, roles, network, budget, cert, key string) {
	t.Helper()
	distribution := os.Getenv("ARDENTS_AUTHORIZATION_DISTRIBUTION")
	pin := os.Getenv("ARDENTS_AUTHORIZATION_INVENTORY_SHA256")
	if !filepath.IsAbs(distribution) || len(pin) != 64 {
		t.Fatal("signed Authorization distribution and accepted inventory digest required")
	}
	enrolled := filepath.Join(distribution, "ardents-node-linux-amd64")
	if authorizationDigest(t, enrolled) != authorizationDigest(t, e.binary) {
		t.Fatal("installed journey uses a different program from the signed Authorization release")
	}
	uid, gid := authorizationPrincipal(t)
	state := filepath.Join(roles, "state")
	participation, spend := filepath.Join(roles, "participation"), filepath.Join(roles, "spend")
	for _, dir := range []string{participation, spend} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	hosting := filepath.Join(roles, "hosting")
	authorizationMove(t, budget, hosting)
	enrollments := filepath.Join(roles, "enrollments")
	authorizationMove(t, filepath.Join(e.root, "enrollments"), enrollments)
	roots := []string{state, participation, spend, hosting, enrollments}
	for _, root := range roots {
		assignAuthorizationRoot(t, root, uid, gid)
	}
	inv := filepath.Join(config, "signer")
	if err := os.Mkdir(inv, 0755); err != nil {
		t.Fatal(err)
	}
	request, seed := filepath.Join(inv, "delegation-request.bin"), filepath.Join(inv, "permission-signer.seed")
	for _, file := range []string{request, seed} {
		authorizationMove(t, filepath.Join(e.root, filepath.Base(file)), file)
	}
	for _, file := range []string{cert, request} {
		authorizationMode(t, file, 0644)
	}
	for _, file := range []string{key, seed} {
		if err := os.Chown(file, 0, gid); err != nil {
			t.Fatal(err)
		}
		authorizationMode(t, file, 0640)
	}
	plan := filepath.Join(config, "authorization.json")
	installedRun(t, e.binary, "node", "prepare-plan", "authorization", "--network", network, "--node-id", fmt.Sprintf("%x", e.node.NodeID), "--participation-root", participation, "--spend-root", spend, "--hosting-root", hosting, "--signer-inventory", inv, "--enrollment-root", enrollments, "--certificate", cert, "--private-key", key, "--work", "2097152:2097152", "--termination", "65536:65536", "--retirement-wait-ms", "5000", "--output", plan)
	authorizationMode(t, plan, 0644)
	trust := authorizationDirectory(t, "/var/lib/ardents")
	authorizationMode(t, trust, 0700)
	program := filepath.Join(authorizationDirectory(t, "/usr/lib/ardents"), "ardents-next")
	installedRun(t, "install", "-m", "0555", enrolled, program)
	inputs := map[string]string{}
	for _, file := range []string{cert, key, request, seed} {
		inputs[file] = authorizationDigest(t, file)
	}
	raw, err := json.Marshal(map[string]any{"role": "authorization", "distribution": distribution, "release_root": trust, "environment": "alpha", "network": "isolated-authorization", "program": program, "configuration": plan, "config_sha256": authorizationDigest(t, plan), "writable_roots": roots, "inputs": inputs})
	if err != nil {
		t.Fatal(err)
	}
	manifest := enrollmentFile(t, config, "launch.json", raw)
	installedRun(t, enrolled, "platform", "initialize-trust", manifest, pin)
	unitBytes := installedRun(t, enrolled, "platform", "unit", manifest)
	unit := "ardents-authorization.service"
	path := filepath.Join("/etc/systemd/system", unit)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("systemctl", "stop", unit).CombinedOutput(); err != nil {
			t.Errorf("stop Authorization: %v %s", err, out)
		}
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
		if err := exec.Command("systemctl", "daemon-reload").Run(); err != nil {
			t.Error(err)
		}
	})
	_, writeErr := file.Write(unitBytes)
	if err := file.Close(); writeErr != nil || err != nil {
		t.Fatal(writeErr, err)
	}
	installedRun(t, "systemctl", "daemon-reload")
	e.release()
	preinitializeAuthorization(t, program, plan)
	checkpoint := filepath.Join(enrollments, "current")
	initial := authorizationDigest(t, checkpoint)
	first := startAuthorizationUnit(t, program, unit, uid)
	e.reopenAfterIssuance = func(t *testing.T) {
		t.Helper()
		installedRun(t, "systemctl", "stop", unit)
		stopped := installedRun(t, "journalctl", "--no-pager", "-o", "cat", "_SYSTEMD_INVOCATION_ID="+first)
		if !authorizationEvent(stopped, "joined", "canceled") || strings.TrimSpace(string(installedRun(t, "systemctl", "show", "-p", "Result", "--value", unit))) != "success" {
			t.Fatal("Authorization did not report a clean joined stop")
		}
		before := authorizationDigest(t, checkpoint)
		if before == initial {
			t.Fatal("Authorization did not advance the enrollment checkpoint")
		}
		second := startAuthorizationUnit(t, program, unit, uid)
		if second == first || authorizationDigest(t, checkpoint) != before {
			t.Fatal("Authorization restart changed its retained enrollment or reused an invocation")
		}
		t.Log("signed Authorization listening under its service UID after restart with the post-issuance enrollment checkpoint")
	}
}
