//go:build linux && admission_authorization_native

package operator

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func TestPermissionServiceEnrollmentReopen(t *testing.T) {
	const service = "ardents-authorization"
	if os.Getenv("ARDENTS_TEST_WITHDRAW_INVENTORY") != "" {
		args := []string{"withdraw-permission-enrollment", os.Getenv("ARDENTS_TEST_WITHDRAW_INVENTORY"), os.Getenv("ARDENTS_TEST_WITHDRAW_PIN"), os.Getenv("ARDENTS_TEST_WITHDRAW_JOURNAL")}
		var out bytes.Buffer
		if code := RunAdmission(t.Context(), args, &out, io.Discard); code != 0 || !strings.Contains(out.String(), `"outcome":"withdrawn"`) {
			t.Fatalf("dedicated account withdrawal %d %s", code, &out)
		}
		return
	}
	account, err := user.Lookup(service)
	if err != nil || os.Geteuid() != 0 {
		t.Fatal("native profile requires root and a dedicated Authorization account", err)
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil || uid == 0 {
		t.Fatal("invalid service uid")
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil || gid == 0 {
		t.Fatal("invalid service gid")
	}
	if err := os.MkdirAll("/etc/ardents", 0755); err != nil {
		t.Fatal(err)
	}
	base, err := os.MkdirTemp("/etc/ardents", "service-enrollment-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(base); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(base, 0755); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(base, "private")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(stage, "preparation")
	run := func(args ...string) {
		t.Helper()
		var out bytes.Buffer
		if code := RunAdmission(t.Context(), args, &out, io.Discard); code != 0 {
			t.Fatalf("preparation %s: %d %s", args[0], code, &out)
		}
	}
	network, issuer := strings.Repeat("01", 32), strings.Repeat("02", 32)
	run("prepare-permission-signer", network, issuer, "1", private)
	args := []string{"enroll-permission-inputs", private}
	var readerPin string
	for _, role := range []string{"reader", "publisher"} {
		var keys [2]string
		for i := range keys {
			pub, priv, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			clear(priv)
			keys[i] = hex.EncodeToString(pub)
		}
		encoded, _ := json.Marshal(keys)
		raw := []byte(fmt.Sprintf(`{"schema":"ardents-admission-registration-v1","network":"%s","issuer":"%s","duty_generation":1,"role":"%s","public_keys":%s}`+"\n", network, issuer, role, encoded))
		path := filepath.Join(base, role+".json")
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		pin := fmt.Sprintf("%x", sha256.Sum256(raw))
		args = append(args, path, pin)
		if role == "reader" {
			readerPin = pin
		}
	}
	run(args...)
	// Move the only journal, including its exact committed checkpoint.
	inventory := filepath.Join(base, "signer")
	if err := os.Mkdir(inventory, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"permission-signer.seed", "delegation-request.bin"} {
		dest := filepath.Join(inventory, name)
		if err := os.Rename(filepath.Join(private, name), dest); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0644)
		if name == "permission-signer.seed" {
			mode = 0640
			if err := os.Chown(dest, 0, gid); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(dest, mode); err != nil {
			t.Fatal(err)
		}
	}
	journal := filepath.Join(base, "history")
	if err := os.Rename(filepath.Join(private, "enrollments"), journal); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".", "current", "snapshot-0", "lock", "reader-registration.json", "publisher-registration.json"} {
		if err := os.Chown(filepath.Join(journal, name), uid, gid); err != nil {
			t.Fatal(err)
		}
	}
	// A new OS process takes and releases the same exclusive owner on each invocation.
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(base, "check")
	if err := os.WriteFile(child, contents, 0555); err != nil {
		t.Fatal(err)
	}
	invoke := func(as int, group int) error {
		cmd := exec.CommandContext(t.Context(), child, "-test.run", "^TestPermissionServiceEnrollmentReopen$")
		cmd.Dir = base
		cmd.Env = []string{"ARDENTS_TEST_WITHDRAW_INVENTORY=" + inventory, "ARDENTS_TEST_WITHDRAW_JOURNAL=" + journal, "ARDENTS_TEST_WITHDRAW_PIN=" + readerPin}
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(as), Gid: uint32(group), Groups: []uint32{uint32(group)}}}
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return nil
	}
	current := func() []byte {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(journal, "current"))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := current()
	if err := invoke(0, 0); err == nil || !bytes.Equal(before, current()) {
		t.Fatal("wrong principal changed enrollment")
	}
	if err := invoke(uid, gid); err != nil {
		t.Fatal(err)
	}
	after := current()
	if bytes.Equal(before, after) {
		t.Fatal("withdrawal did not advance the checkpoint")
	}
	if err := invoke(uid, gid); err != nil || !bytes.Equal(after, current()) {
		t.Fatal("reopen or idempotence failed", err)
	}
}
