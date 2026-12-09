package architecture

import "testing"

const managerObservationPackage = "internal/host/systemd/observation"

func managerObservationConsumer(source string) bool {
	switch source {
	case "internal/domain/endpoint/launch/manager_binding_linux.go",
		"internal/domain/endpoint/launch/manager_binding_platform_test.go",
		"internal/host/systemd/unit/contract.go",
		"internal/host/systemd/unit/platform_completion_linux.go",
		"internal/host/worker/manager_linux.go",
		"internal/host/worker/service_linux.go",
		"internal/domain/release/infrastructure/launch/stoppedunit/node.go",
		"internal/domain/release/infrastructure/launch/stoppedunit/policy.go",
		"internal/domain/release/infrastructure/launch/stoppedunit/node_test.go",
		"internal/domain/release/infrastructure/launch/stoppedunit/source.go",
		"internal/domain/release/infrastructure/launch/stoppedunit/source_test.go",
		"internal/host/systemd/bus_linux.go",

		"internal/host/systemd/doc.go",

		"internal/host/systemd/infrastructure_prestart_linux.go",
		"internal/host/systemd/infrastructure_prestart_linux_test.go",

		"internal/host/systemd/node_manager_linux.go",
		"internal/host/systemd/manager_properties_linux.go",
		"internal/host/systemd/platform_linux.go",
		"internal/host/systemd/startup_observation_linux.go",
		"internal/host/systemd/startup_observation_native_linux_test.go",
		"tests/e2e/endpoint/replacement_scopes_linux.go":
		return true
	default:
		return false
	}
}

func TestManagerObservationImportIsolation(t *testing.T) {
	policy := readImportRegistry(t, repositoryRoot(t))
	const observation = modulePath + "/" + managerObservationPackage
	const manager = modulePath + "/internal/host/systemd"
	for _, edge := range []struct {
		source, dependency string
		allow              bool
	}{
		{"internal/host/systemd/unit/contract.go", observation, true},
		{"internal/host/systemd/unit/contract.go", manager, false},
		{"internal/host/worker/service_linux.go", manager, false},
		{"internal/domain/release/infrastructure/launch/source_repair_linux.go", manager, true},
		{"internal/domain/release/infrastructure/launch/node_repair_linux.go", manager, true},
		{"internal/domain/network/state/undeclared_linux.go", observation, false},
		{"internal/host/systemd/manager_properties_linux.go", observation, true},
		{"internal/host/systemd/manager_properties_linux.go", "github.com/godbus/dbus/v5", true},
		{"internal/host/systemd/observation/properties.go", manager, false},
		{"internal/host/systemd/observation/properties.go", "github.com/godbus/dbus/v5", false},
	} {
		if actual := policy.allows(edge.source, edge.dependency); actual != edge.allow {
			t.Errorf("%s imports %s: %t, want %t", edge.source, edge.dependency, actual, edge.allow)
		}
	}
}
