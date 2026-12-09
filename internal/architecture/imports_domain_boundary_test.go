package architecture

import "strings"

func isMigratedDomain(name string) bool {
	for _, root := range []string{
		"internal/domain/admission", "internal/encoding/hex32", "internal/domain/connection", "internal/domain/custody", "internal/host/durablefile", "internal/storage/generation", "internal/domain/endpoint",
		"internal/domain/enrollment", "internal/domain/execution", "internal/domain/hosting", "internal/domain/network", "internal/domain/node",
		"internal/host/pathsyntax", "internal/host/artifacts", "internal/host/worker", "internal/host/cgroup", "internal/host/process", "internal/host/systemd", "internal/domain/publication",
		"internal/domain/reachability", "internal/domain/release", "internal/domain/route",
	} {
		if name == root || strings.HasPrefix(name, root+"/") {
			return true
		}
	}
	return false
}

// These restrictions remain independent of the positive registry. Public
// Admission facts do not grant State authority; the offline infrastructure
// adapter cannot become a live runtime composition through a registry edit.
func domainPackageBoundaryPermits(source, dependency, owner string) bool {
	if owner == "internal/domain/admission" && dependency == modulePath+"/internal/domain/network" {
		return source == "internal/domain/admission/authority.go" || source == "internal/domain/admission/authority_test.go"
	}
	if source == "cmd/ardents-next/infrastructure_linux.go" {
		return dependency == modulePath+"/internal/domain/release/infrastructure" || dependency == modulePath+"/internal/domain/release" || dependency == modulePath+"/internal/host/artifacts"
	}
	return true
}
