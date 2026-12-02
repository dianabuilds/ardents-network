//go:build linux && node_process_native

package node

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/dianabuilds/ardents-network/tests/e2e/node/processfixture"
)

// Run in the Linux network test container. Both the system bus and the
// manager's private socket must be absent throughout this isolated profile.
func TestDirectForwardingCommands(t *testing.T) {
	for _, socket := range []string{"/run/dbus/system_bus_socket", "/run/systemd/private"} {
		if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("direct profile requires absent %s: %v", socket, err)
		}
	}
	for _, retirement := range []string{"cancel", "undercoverage"} {
		t.Run("forwarding-"+retirement, func(t *testing.T) {
			testNativeNodeForwarding(t, retirement, startDirectRole)
		})
	}
}

func startDirectRole(t testing.TB, role, binary, plan string, _ byte) *processfixture.NativeProcess {
	t.Helper()
	p := &processfixture.NativeProcess{Command: exec.CommandContext(t.Context(), binary, "node", role, "--config", plan)}
	p.Command.Stderr = &p.Diagnostic
	out, err := p.Command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !p.Joined {
			_ = p.Command.Process.Kill()
			_ = p.Wait()
		}
	})
	p.PID = p.Command.Process.Pid
	var event map[string]string
	if err := json.NewDecoder(out).Decode(&event); err != nil || event["operation"] != "node."+role || event["phase"] != "listening" {
		t.Fatal("direct role startup", event, err, p.Diagnostic.String())
	}
	return p
}
