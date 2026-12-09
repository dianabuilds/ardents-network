package architecture

import (
	"maps"
	"path"
	"strings"
	"testing"
)

func TestProjectImportGrantsComeOnlyFromRegistry(t *testing.T) {
	policy := readImportRegistry(t, repositoryRoot(t))
	const source = "internal/domain/network/closedprofile/declaration.go"
	const dependency = modulePath + "/internal/canonicaldigest"
	if policy.allows(source, dependency) {
		t.Fatal("unregistered edge was admitted")
	}
	grantProjectImport(&policy, source, dependency)
	if !policy.allows(source, dependency) {
		t.Fatal("ordinary registered edge still requires a second Go allowlist")
	}
	delete(policy.packages[path.Dir(source)].allowedImports, strings.TrimPrefix(dependency, modulePath+"/"))
	if policy.allows(source, dependency) {
		t.Fatal("a file permission bypassed its package registration")
	}
}

func TestProjectImportRegistryKeepsExactSourceScopes(t *testing.T) {
	policy := readImportRegistry(t, repositoryRoot(t))
	const source = "internal/application/administration/server.go"
	const dependency = modulePath + "/internal/application/internal/socketfile"
	for _, tc := range []struct {
		source string
		want   bool
	}{
		{source, true},
		{"internal/application/administration/unregistered.go", false},
		{"internal/application/administration/unregistered_test.go", false},
		{"internal/application/administration/nested/server.go", false},
		{"internal/unregistered/authority.go", false},
	} {
		if got := policy.permitsProjectImport(tc.source, dependency); got != tc.want {
			t.Errorf("%s: got %t want %t", tc.source, got, tc.want)
		}
	}
	for _, tc := range []struct {
		source, dependency string
		want               bool
	}{
		{"tests/e2e/service/admission_custody_process_test.go", modulePath + "/internal/domain/admission", true},
		{"tests/e2e/service/unregistered_test.go", modulePath + "/internal/domain/admission", false},
		{"tests/e2e/service/unregistered_test.go", modulePath + "/internal/application/document", true},
		{"tests/e2e/service/production.go", modulePath + "/internal/application/document", false},
		{"tests/e2e/service/nested/unregistered_test.go", modulePath + "/internal/application/document", true},
		{"tests/e2e/service/nested/unregistered_test.go", modulePath + "/internal/domain/admission", false},
		{"tests/new-scenario/unregistered_test.go", modulePath + "/internal/application/document", true},
	} {
		if got := policy.allows(tc.source, tc.dependency); got != tc.want {
			t.Errorf("test-only %s -> %s: got %t want %t", tc.source, tc.dependency, got, tc.want)
		}
	}
	const owner = "internal/domain/network/closedprofile"
	for _, tc := range []struct {
		source string
		want   bool
	}{
		{owner + "/unregistered_test.go", true},
		{owner + "/declaration.go", false},
		{owner + "/nested/unregistered_test.go", false},
	} {
		if got := policy.permitsProjectImport(tc.source, modulePath+"/"+owner); got != tc.want {
			t.Errorf("self import %s: got %t want %t", tc.source, got, tc.want)
		}
	}
}

func TestBoundaryPermissionCannotReplaceRegistration(t *testing.T) {
	policy := readImportRegistry(t, repositoryRoot(t))
	// This existing isolation case permits the boundary, but the factual package
	// registry does not grant it. Both sides of the original gate stay visible.
	const source = "tests/e2e/endpointinstalled/endpoint_platform_native_linux_test.go"
	const dependency = modulePath + "/internal/domain/release/endpoint"
	if !sourceImportBoundaryPermits(source, dependency) {
		t.Fatal("lost the existing isolation case")
	}
	if policy.allows(source, dependency) {
		t.Fatal("isolation exception granted an unregistered package edge")
	}
}

func TestIndependentImportDenialsSurviveRegistryExpansion(t *testing.T) {
	for _, tc := range []struct{ name, source, dependency string }{
		{"retired Route", "internal/successor/route/role.go", modulePath + "/internal/domain/route/channel"},
		{"reverse Route consumer", "internal/endpoint/source.go", modulePath + "/internal/domain/route/channel"},
		{"Route excludes Endpoint authority", "internal/domain/route/channel/lane.go", modulePath + "/internal/domain/endpoint"},
		{"host excludes State authority", "internal/host/durablefile/file.go", modulePath + "/internal/domain/network/state"},
		{"Admission facts have exact projection owners", "internal/domain/admission/permission.go", modulePath + "/internal/domain/network"},
		{"offline key publication cannot observe authorization", "internal/domain/release/infrastructure/signing/release_key_birth_linux.go", modulePath + "/internal/domain/release"},
		{"State journal has one owner", "internal/domain/network/state/command/operation.go", modulePath + "/internal/domain/network/state/journal"},
		{"foreign journal owner", "internal/domain/node/runtime/start.go", modulePath + "/internal/domain/network/state/journal"},
		{"qualification is not a Node dependency", "internal/domain/node/runtime/start.go", modulePath + "/internal/application/streamqualification"},
		{"qualification has exact runtime callers", "internal/domain/execution/runtime/unregistered.go", modulePath + "/internal/application/streamqualification"},
		{"manager observation has exact callers", "internal/domain/network/state/undeclared_linux.go", modulePath + "/internal/host/systemd/observation"},
		{"offline planning excludes Route", "internal/domain/node/provisioning/runtimeplan/prepare.go", modulePath + "/internal/domain/route/prefix"},
		{"domain excludes SDK", "internal/domain/route/channel/frame_schedule.go", "go.opentelemetry.io/otel/sdk/metric/metricdata"},
		{"domain excludes exporter", "internal/domain/hosting/budget.go", modulePath + "/internal/diagnostics/telemetry"},
		{"domain excludes unsafe", "internal/domain/hosting/budget.go", "unsafe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := readImportRegistry(t, repositoryRoot(t))
			if strings.HasPrefix(tc.dependency, modulePath+"/") {
				grantProjectImport(&policy, tc.source, tc.dependency)
				if !policy.permitsProjectImport(tc.source, tc.dependency) {
					t.Fatal("mutation did not grant the edge; denial test has no causal control")
				}
			}
			if policy.allows(tc.source, tc.dependency) && routeMigrationBoundaryPermits(tc.source, tc.dependency) && hostAuthorityBoundaryPermits(tc.source, tc.dependency) {
				t.Fatal("expanded registry bypassed independent prohibition")
			}
		})
	}
}

// Each test gets an independently read registry. Clone the touched package's
// map as well, so an expanded permission cannot leak into another owner.
func grantProjectImport(policy *importRegistry, source, dependency string) {
	owner := path.Dir(source)
	local := strings.TrimPrefix(dependency, modulePath+"/")
	registration := policy.packages[owner]
	registration.name = path.Base(owner)
	registration.allowedImports = maps.Clone(registration.allowedImports)
	if registration.allowedImports == nil {
		registration.allowedImports = map[string]bool{}
	}
	registration.allowedImports[local] = true
	policy.packages[owner] = registration
	if _, ok := policy.packages[local]; !ok {
		policy.packages[local] = packageRegistration{name: path.Base(local), allowedImports: map[string]bool{}}
	}
	policy.files[fileImportEdge{owner, local}] = map[string]bool{path.Base(source): true}
}
