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
	const dependency = modulePath + "/internal/encoding/hex32"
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
		{"tests/e2e/service/publication_consumption_linux_test.go", modulePath + "/internal/domain/publication/instance", true},
		{"tests/e2e/service/publication_consumption_linux_test.go", modulePath + "/internal/domain/publication/durable", true},
		{"tests/e2e/service/service_custody_process_linux_test.go", modulePath + "/internal/domain/publication/instance", false},
		{"tests/e2e/service/unregistered_test.go", modulePath + "/internal/domain/publication/durable", false},
		{"tests/e2e/service/admission_custody_process_test.go", modulePath + "/internal/domain/admission", true},
		{"tests/e2e/service/unregistered_test.go", modulePath + "/internal/domain/admission", false},
		{"tests/e2e/service/unregistered_test.go", modulePath + "/internal/application/filetransfer", true},
		{"tests/e2e/service/production.go", modulePath + "/internal/application/filetransfer", false},
		{"tests/e2e/service/nested/unregistered_test.go", modulePath + "/internal/application/filetransfer", true},
		{"tests/e2e/service/nested/unregistered_test.go", modulePath + "/internal/domain/admission", false},
		{"tests/new-scenario/unregistered_test.go", modulePath + "/internal/application/filetransfer", true},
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

func TestUTCTimeGrammarHasExactConsumers(t *testing.T) {
	policy := readImportRegistry(t, repositoryRoot(t))
	const dependency = modulePath + "/internal/encoding/utctime"
	for _, source := range []string{
		"cmd/ardents-next/publication.go",
		"internal/domain/admission/issuance/result_declaration.go",
		"internal/domain/endpoint/source_trust_preparation_linux.go",
		"internal/domain/node/provisioning/networkdraft/declarations.go",
	} {
		if !policy.allows(source, dependency) {
			t.Errorf("UTC grammar refused its existing consumer: %s", source)
		}
		for _, name := range []string{"unregistered.go", "unregistered_test.go", "nested/unregistered.go"} {
			if policy.allows(path.Join(path.Dir(source), name), dependency) {
				t.Errorf("UTC grammar escaped its exact file scope: %s/%s", path.Dir(source), name)
			}
		}
	}
	// Existing JSON permission does not grant the newly separate time grammar.
	const jsonOnly = "internal/domain/admission/receiving/local_command.go"
	if !policy.allows(jsonOnly, modulePath+"/internal/encoding/strictjson") {
		t.Fatal("lost the existing JSON permission")
	}
	if policy.allows(jsonOnly, dependency) {
		t.Fatal("JSON permission also granted the time grammar")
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
		{"path grammar excludes State authority", "internal/host/pathsyntax/absolute_path.go", modulePath + "/internal/domain/network/state"},
		{"host excludes storage policy", "internal/host/durablefile/directory_pruning.go", modulePath + "/internal/storage/generation"},
		{"Route channel excludes generation storage", "internal/domain/route/channel/session.go", modulePath + "/internal/storage/generation"},
		{"generation cannot acquire Route", "internal/storage/generation/watermark.go", modulePath + "/internal/domain/route/selection"},
		{"artifacts excludes command output", "internal/host/artifacts/input_error.go", modulePath + "/internal/host/commandoutput"},
		{"command output excludes artifacts", "internal/host/commandoutput/writer.go", modulePath + "/internal/host/artifacts"},
		{"command output excludes State", "internal/host/commandoutput/writer.go", modulePath + "/internal/domain/network/state"},
		{"Route excludes command output", "internal/domain/route/channel/session.go", modulePath + "/internal/host/commandoutput"},
		{"host excludes key codec", "internal/host/artifacts/input_error.go", modulePath + "/internal/encoding/ed25519key"},
		{"key codec excludes filesystem", "internal/encoding/ed25519key/pkcs8.go", "os"},
		{"key codec excludes host", "internal/encoding/ed25519key/pkcs8.go", modulePath + "/internal/host/artifacts"},
		{"key codec excludes State", "internal/encoding/ed25519key/pkcs8.go", modulePath + "/internal/domain/network/state"},
		{"Route excludes offline key codec", "internal/domain/route/channel/session.go", modulePath + "/internal/encoding/ed25519key"},
		{"host excludes declaration codec", "internal/host/artifacts/input_error.go", modulePath + "/internal/encoding/strictjson"},
		{"declaration codec excludes host", "internal/encoding/strictjson/required_fields.go", modulePath + "/internal/host/artifacts"},
		{"public declaration excludes host", "internal/domain/node/provisioning/networkdraft/declarations.go", modulePath + "/internal/host/artifacts"},
		{"signing declaration excludes host", "internal/domain/node/provisioning/networksigning/declaration_unix.go", modulePath + "/internal/host/artifacts"},
		{"JSON extraction grants no UTC", "internal/domain/node/provisioning/initial_network_keys_linux.go", modulePath + "/internal/encoding/utctime"},
		{"host excludes State authority", "internal/host/durablefile/file.go", modulePath + "/internal/domain/network/state"},
		{"Admission facts have exact projection owners", "internal/domain/admission/permission.go", modulePath + "/internal/domain/network"},
		{"offline key publication cannot observe authorization", "internal/domain/release/infrastructure/signing/release_key_birth_linux.go", modulePath + "/internal/domain/release"},
		{"State journal has one owner", "internal/domain/network/state/command/operation.go", modulePath + "/internal/domain/network/state/journal"},
		{"foreign journal owner", "internal/domain/node/runtime/start.go", modulePath + "/internal/domain/network/state/journal"},
		{"qualification is not a Node dependency", "internal/domain/node/runtime/start.go", modulePath + "/tests/qualification/worker-lifecycle/streamqualification"},
		{"qualification has exact runtime callers", "internal/domain/execution/runtime/unregistered.go", modulePath + "/tests/qualification/worker-lifecycle/streamqualification"},
		{"manager observation has exact callers", "internal/domain/network/state/undeclared_linux.go", modulePath + "/internal/host/systemd/observation"},
		{"offline planning excludes Route", "internal/domain/node/provisioning/runtimeplan/prepare.go", modulePath + "/internal/domain/route/prefix"},
		{"domain excludes SDK", "internal/domain/route/channel/frame_schedule.go", "go.opentelemetry.io/otel/sdk/metric/metricdata"},
		{"domain excludes exporter", "internal/domain/hosting/budget.go", modulePath + "/internal/diagnostics/telemetry"},
		{"declaration grammar excludes unregistered callers", "internal/domain/network/state/undeclared.go", modulePath + "/internal/encoding/utctime"},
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

func TestRequiredFieldJSONHasExactConsumers(t *testing.T) {
	policy := readImportRegistry(t, repositoryRoot(t))
	const dependency = modulePath + "/internal/encoding/strictjson"
	for _, source := range []string{
		"internal/domain/endpoint/source_trust_preparation_linux.go",
		"internal/domain/node/provisioning/initial_network_keys_linux.go",
		"internal/domain/node/provisioning/networkdraft/declarations.go",
		"internal/domain/node/provisioning/networksigning/declaration_unix.go",
		"internal/domain/node/provisioning/sourcegenesis/artifacts_linux.go",
		"internal/domain/release/infrastructure/signing/node_release_plan_linux.go",
		"internal/domain/release/infrastructure/signing/source_release_plan_linux.go",
	} {
		if !policy.allows(source, dependency) {
			t.Errorf("JSON refused its consumer: %s", source)
		}
		for _, name := range []string{"unregistered.go", "unregistered_test.go", "nested/unregistered.go"} {
			if policy.allows(path.Join(path.Dir(source), name), dependency) {
				t.Errorf("JSON escaped exact scope: %s/%s", path.Dir(source), name)
			}
		}
	}
}

func TestEd25519CodecHasRegisteredOfflineConsumers(t *testing.T) {
	policy := readImportRegistry(t, repositoryRoot(t))
	const dependency = modulePath + "/internal/encoding/ed25519key"
	for _, source := range []string{
		"internal/domain/node/provisioning/infrastructure/epoch_signing_linux.go",
		"internal/domain/node/provisioning/infrastructure/node_provision_linux.go",
		"internal/domain/node/provisioning/infrastructure/profile_signing_linux.go",
		"internal/domain/node/provisioning/infrastructure/provisioning_key_linux.go",
		"internal/domain/node/provisioning/initial_network_keys_linux.go",
		"internal/domain/node/provisioning/initial_network_keys_native_linux_test.go",
		"internal/domain/node/provisioning/network_inventory_native_linux_test.go",
		"internal/domain/node/provisioning/network_profile_native_linux_test.go",
		"internal/domain/node/provisioning/network_signing_custody_native_linux_test.go",
		"internal/domain/node/provisioning/networksigning/protected_linux.go",
		"internal/domain/node/provisioning/sourcegenesis/artifacts_linux.go",
		"internal/domain/release/infrastructure/signing/node_release_linux.go",
		"internal/domain/release/infrastructure/signing/source_release_coherence_native_linux_test.go",
		"internal/domain/release/infrastructure/signing/source_release_linux.go",
		"internal/domain/release/infrastructure/signing/source_release_plan_linux_test.go",
		"tests/e2e/node/provisioning_linux.go",
	} {
		if !policy.allows(source, dependency) {
			t.Errorf("key codec refused existing caller %s", source)
		}
		for _, name := range []string{"unregistered.go", "unregistered_test.go", "nested/unregistered.go"} {
			if policy.allows(path.Join(path.Dir(source), name), dependency) {
				t.Errorf("key codec escaped exact file grant: %s/%s", path.Dir(source), name)
			}
		}
	}
	// The registry is the only positive file list: admitting a new file inside
	// this same offline owner needs no duplicate grant in another Go allowlist.
	const source = "internal/domain/node/provisioning/new_codec_consumer.go"
	grantProjectImport(&policy, source, dependency)
	if !policy.allows(source, dependency) {
		t.Fatal("offline registry grant needs a second file allowlist")
	}
}

func TestCommandOutputHasExactConsumers(t *testing.T) {
	policy := readImportRegistry(t, repositoryRoot(t))
	const dependency = modulePath + "/internal/host/commandoutput"
	for _, source := range []string{
		"cmd/ardents-custody/main.go",
		"cmd/ardents-next/command.go",
		"cmd/ardents-next/diagnostic_timeline.go",
		"cmd/ardents-next/document_command.go",
		"cmd/ardents-next/main.go",
		"internal/domain/custody/command/command.go",
		"internal/domain/custody/command/terminal_secret.go",
		"internal/domain/endpoint/command/installed_command_linux.go",
		"internal/domain/network/source/command/command_other.go",
		"internal/domain/network/source/command/inspect_linux.go",
		"internal/domain/network/source/command/prepare_linux.go",
		"internal/domain/network/source/command/serve_linux.go",
		"internal/domain/network/source/serving/report_unix.go",
		"internal/domain/node/command/role_output_unix.go",
		"internal/domain/node/command/role_output_unix_test.go",
		"internal/domain/node/provisioning/infrastructure/epoch_provision_linux.go",
		"internal/domain/node/provisioning/infrastructure/node_provision_linux.go",
		"internal/domain/node/provisioning/infrastructure/profile_signing_linux.go",
		"internal/domain/node/provisioning/infrastructure/token_material_linux.go",
		"internal/domain/node/provisioning/network_report_unix.go",
		"internal/domain/node/provisioning/runtimeplan/command.go",
		"internal/domain/node/provisioning/sourcegenesis/artifacts_linux.go",
		"internal/domain/node/provisioning/sourcegenesis/keys_linux.go",
		"internal/domain/node/provisioning/sourcegenesis/plan_linux.go",
		"internal/domain/node/receive/command_linux.go",
		"internal/domain/release/infrastructure/command_linux.go",
		"internal/domain/release/infrastructure/launch/repair_linux.go",
		"internal/domain/release/infrastructure/signing/node_release_arguments_linux.go",
		"internal/domain/release/infrastructure/signing/node_release_linux.go",
		"internal/domain/release/infrastructure/signing/release_key_receipt_unix.go",
		"internal/domain/release/infrastructure/signing/source_release_linux.go",
	} {
		if !policy.allows(source, dependency) {
			t.Errorf("output refused existing caller %s", source)
		}
		for _, name := range []string{"unregistered.go", "unregistered_test.go", "nested/unregistered.go"} {
			if policy.allows(path.Join(path.Dir(source), name), dependency) {
				t.Errorf("output escaped exact file grant: %s/%s", path.Dir(source), name)
			}
		}
	}
}
