//go:build linux && node_process_native

package node

import (
	"errors"
	"os"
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
			testNativeNodeForwarding(t, retirement, func(t testing.TB, role, binary, plan string, _ byte, _ ...string) *processfixture.NativeProcess {
				return processfixture.StartDirectRole(t, role, binary, "--config", plan)
			})
		})
	}
}
