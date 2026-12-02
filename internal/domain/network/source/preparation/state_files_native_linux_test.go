//go:build linux && network_signing_native

package preparation

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
)

func TestSourcePreparationNativeStateCommand(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("invalid environment: Linux root required")
	}
	const uid, gid uint32 = 12021, 13022
	root, err := os.MkdirTemp("/tmp", "ardents-source-state-native-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(root, "ardents-next")
	build := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-w", "-o", program, "./cmd/ardents-next")
	build.Dir = "../../../../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build canonical Source command: %v %s", err, out)
	}
	if err := os.Chmod(program, 0555); err != nil {
		t.Fatal(err)
	}
	plan, planPath, bundlePath := sourceInitialFixtureAt(t, root)
	for _, name := range []string{planPath, bundlePath, plan.Network.ClockObservationFile} {
		if err := os.Chmod(name, 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{plan.Network.Root, plan.ParticipationRoot} {
		if err := os.Chown(path, int(uid), int(gid)); err != nil {
			t.Fatal(err)
		}
	}
	run := func(user, gid uint32, groups []uint32) ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), program, "source", "prepare-state", planPath, bundlePath)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: user, Gid: gid, Groups: groups}}
		return cmd.CombinedOutput()
	}
	for _, test := range []struct {
		name        string
		owner       string
		user, group uint32
		extra       []uint32
	}{
		{name: "privileged user", owner: "input", user: 0, group: gid},
		{name: "privileged primary group", owner: "input", user: uid, group: 0},
		{name: "primary group differs from directory", owner: "state", user: uid, group: uid},
		{name: "foreign supplementary group", owner: "input", user: uid, group: gid, extra: []uint32{0}},
	} {
		if out, err := run(test.user, test.group, test.extra); err == nil || !bytes.Contains(out, []byte(`"first_owner":"`+test.owner+`"`)) ||
			bytes.Contains(out, []byte("state-prepared")) || len(sourceHistoryBytes(t, plan.Network.Root)) != 0 ||
			len(sourceHistoryBytes(t, plan.ParticipationRoot)) != 0 {
			t.Fatalf("%s reached Source preparation: %v %s", test.name, err, out)
		}
	}
	const receipt = "{\"operation\":\"source.prepare-state\",\"outcome\":\"state-prepared\"}\n"
	if out, err := run(uid, gid, nil); err != nil || string(out) != receipt {
		t.Fatalf("fixed principal failed preparing Source State: %v %s", err, out)
	}
	stateBefore := sourceHistoryBytes(t, plan.Network.Root)
	participationBefore := sourceHistoryBytes(t, plan.ParticipationRoot)
	if len(stateBefore) == 0 || len(participationBefore) == 0 {
		t.Fatal("preparation receipt without both histories")
	}
	if out, err := run(uid, gid, nil); err == nil || bytes.Contains(out, []byte("state-prepared")) ||
		!reflect.DeepEqual(stateBefore, sourceHistoryBytes(t, plan.Network.Root)) ||
		!reflect.DeepEqual(participationBefore, sourceHistoryBytes(t, plan.ParticipationRoot)) {
		t.Fatalf("repeated preparation changed a retained history: %v %s", err, out)
	}
}
