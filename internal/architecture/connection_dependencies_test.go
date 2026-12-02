package architecture

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestNetworkRuntimeProductionClosureExcludesServiceManagement(t *testing.T) {
	command := exec.CommandContext(t.Context(), "go", "list", "-deps",
		"./internal/domain/connection", "./internal/domain/network/source/serving", "./internal/domain/node/runtime")
	command.Dir = repositoryRoot(t)
	command.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("list network runtime dependencies: %v\n%s", err, output)
	}
	for _, dependency := range strings.Fields(string(output)) {
		switch dependency {
		case modulePath + "/internal/host/systemd", modulePath + "/internal/host/cgroup",
			modulePath + "/internal/host/process", modulePath + "/internal/command/launch",
			modulePath + "/internal/domain/release/infrastructure/launch", "github.com/godbus/dbus/v5":
			t.Errorf("network runtime depends on service management through %s", dependency)
		}
	}
}
