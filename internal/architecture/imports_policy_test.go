package architecture

import (
	"path"
	"slices"
	"strings"
)

// File-specific rules can make a decision or leave the edge to later owners.
type importPermission uint8

const (
	importUnspecified importPermission = iota
	importAllowed
	importDenied
)

func explicitImportResult(allowed bool) importPermission {
	if allowed {
		return importAllowed
	}
	return importDenied
}

func sourceImportBoundaryPermits(source, dependency string) bool {
	const streamQualification = "tests/qualification/worker-lifecycle/streamqualification"
	if dependency == modulePath+"/"+streamQualification {
		switch source {
		case "tests/qualification/worker-lifecycle/stream-worker/main.go",
			"tests/qualification/worker-lifecycle/stream-worker/main_test.go",
			"internal/host/worker/stream_activation_installed_linux_test.go",
			"internal/domain/execution/runtime/stream_qualification_installed_linux_test.go",
			"internal/domain/execution/runtime/stream_qualification_linux_test.go",
			"internal/domain/execution/runtime/stream_qualification_input_linux_test.go":
			return true
		}
		return path.Dir(source) == streamQualification && strings.HasSuffix(source, "_test.go")
	}
	const diagnosticRunner = "internal/diagnostics/runner"
	if dependency == modulePath+"/"+diagnosticRunner {
		// The former command was not importable. Keep the one real caller
		// and preserve the existing external self-test registration.
		return source == "cmd/ardents-diagnostics/main.go" ||
			path.Dir(source) == diagnosticRunner && strings.HasSuffix(source, "_test.go")
	}
	const lineGuard = "internal/host/lineguard"
	if path.Dir(source) == lineGuard {
		return allowedStandardImport(dependency)
	}
	if dependency == modulePath+"/"+lineGuard {
		return source == "cmd/ardents-next/hosting.go"
	}
	const commandOutput = "internal/host/commandoutput"
	if path.Dir(source) == commandOutput {
		return allowedStandardImport(dependency) || dependency == "golang.org/x/sys/unix" &&
			(path.Base(source) == "write_unix.go" || path.Base(source) == "process_unix_test.go")
	}
	if dependency == modulePath+"/"+commandOutput {
		// Output is a strictly smaller native capability extracted from artifacts.
		// Keep every pre-existing source/authority restriction as an upper bound;
		// only the new exact file registry grants a positive output dependency.
		return !strings.HasPrefix(source, "internal/host/") &&
			sourceImportBoundaryPermits(source, modulePath+"/internal/host/artifacts")
	}

	const keyCodec = "internal/encoding/ed25519key"
	if path.Dir(source) == keyCodec {
		switch dependency {
		case "bytes", "crypto/ed25519", "crypto/x509", "crypto/x509/pkix", "encoding/asn1", "encoding/hex", "encoding/pem", "errors", "strings", "testing":
			return true
		default:
			return false
		}
	}
	if dependency == modulePath+"/"+keyCodec {
		return strings.HasPrefix(source, "internal/domain/node/provisioning/") ||
			strings.HasPrefix(source, "internal/domain/release/infrastructure/signing/") ||
			source == "tests/e2e/node/provisioning_linux.go"
	}

	if dependency == modulePath+"/internal/encoding/strictjson" || dependency == modulePath+"/internal/encoding/utctime" {
		return declarationEncodingConsumer(source, dependency)
	}
	if dependency == modulePath+"/internal/domain/network/state/journal" {
		return path.Dir(source) == "internal/domain/network/state"
	}

	if permission := reachabilityImport(source, dependency); permission != importUnspecified {
		return permission == importAllowed
	}
	if domainMeasurementImportAllowed(source, dependency) {
		return true
	}
	if source == "tests/networkfixture/provisioning_plans.go" &&
		(dependency == modulePath+"/internal/domain/network/closedprofile" || dependency == modulePath+"/tests/epochfixture/network") {
		return true
	}
	if offlineOperatorFile(source) {
		return offlineOperatorImportAllowed(source, dependency)
	}
	local, localImport := strings.CutPrefix(dependency, modulePath+"/")
	if source == "internal/domain/endpoint/publisher/snapshot_storage_linux.go" && local == "internal/host/artifacts" ||
		source == "internal/domain/endpoint/publisher/snapshot_unix.go" && local == "internal/application/filetransfer" {
		return true
	}
	if source == "internal/application/filetransfer/localread/presentation_stage_linux.go" && dependency == "golang.org/x/sys/unix" {
		return true
	}
	if source == "internal/host/durablefile/lease_windows.go" && dependency == "golang.org/x/sys/windows" {
		return true
	}
	const localSnapshot = "internal/host/snapshot"
	if local == localSnapshot {
		return source == "internal/domain/endpoint/publisher/snapshot_storage_linux.go" || source == "internal/application/administration/local_document_publication.go" ||
			source == "internal/domain/endpoint/publisher/snapshot_unix.go"
	}
	if path.Dir(source) == localSnapshot {
		if source == localSnapshot+"/stage_linux.go" && dependency == "golang.org/x/sys/unix" {
			return true
		}
		if source == localSnapshot+"/read_unix.go" || source == localSnapshot+"/read_unix_test.go" {
			return allowedStandardImport(dependency) || local == "internal/host/durablefile"
		}
		return allowedStandardImport(dependency)
	}
	const localRead = "internal/application/filetransfer/localread"
	if local == localRead {
		return source == "cmd/ardents-next/document_command.go" || path.Dir(source) == localRead && strings.HasSuffix(source, "_test.go")
	}
	if path.Dir(source) == localRead {
		if allowedStandardImport(dependency) {
			return true
		}
		switch path.Base(source) {
		case "read.go":
			return local == "internal/application/filetransfer" || local == "internal/application/endpointstream" || local == "internal/application/endpointstream/client" || local == "internal/application/endpointstream/targetlink"
		case "plain_text_test.go":
			return local == "internal/application/filetransfer"
		case "command_linux_test.go", "command_process_linux_test.go", "presentation_stage_linux_test.go":
			return local == "internal/application/filetransfer" || local == "internal/application/endpointstream"
		case "socket_linux_test.go":
			return local == "internal/application/endpointstream" || local == "internal/application/endpointstream/server"
		case "failure.go", "failure_linux_test.go":
			return local == "internal/application/filetransfer" || local == "internal/application/endpointstream"
		case "command_outcome_linux_test.go", "failure_test.go", "peer_linux_test.go", "output_cleanup_linux_test.go":
			return local == "internal/application/endpointstream"
		}
		return false
	}
	const hostConsole = "internal/host/console"
	if local == hostConsole {
		switch source {
		case "cmd/ardents-next/document_command.go",
			"internal/application/administration/local_link_linux.go",
			"internal/application/endpointstream/client/console_exchange.go":
			return true
		default:
			return false
		}
	}
	const targetLink = "internal/application/endpointstream/targetlink"
	if local == targetLink {
		return source == "internal/application/endpointstream/client/console_exchange.go"
	}
	if local == "internal/application/endpointstream" && path.Dir(source) == targetLink {
		return source == "internal/application/endpointstream/targetlink/input.go" || source == "internal/application/endpointstream/targetlink/input_test.go"
	}
	const endpointClient = "internal/application/endpointstream/client"
	if local == endpointClient {
		switch source {
		case "cmd/ardents-next/stream_command.go",
			"internal/application/filetransfer/reader_connection_aai3_linux_test.go",
			"internal/application/endpointstream/server/cleanup_linux_test.go",
			"internal/application/endpointstream/server/lifecycle_linux_test.go",
			"internal/application/endpointstream/server/binary_conformance_linux_test.go",
			"internal/application/endpointstream/server/transport_linux_test.go",
			"tests/e2e/endpointinstalled/journey_participant_native_linux_test.go":
			return true
		default:
			return false
		}
	}
	if local == "internal/application/endpointstream" && path.Dir(source) == endpointClient {
		switch source {
		case "internal/application/endpointstream/client/closure_test.go",
			"internal/application/endpointstream/client/receive.go",
			"internal/application/endpointstream/client/setup_cancellation_test.go",
			"internal/application/endpointstream/client/stream.go",
			"internal/application/endpointstream/client/peer_test.go",
			"internal/application/endpointstream/client/receive_benchmark_test.go",
			"internal/application/endpointstream/client/dial.go",
			"internal/application/endpointstream/client/console_exchange.go",
			"internal/application/endpointstream/client/response_eof_linux_test.go",
			"internal/application/endpointstream/client/exchange.go",
			"internal/application/endpointstream/client/exchange_test.go":
			return true
		default:
			return false
		}
	}
	const endpointServer = "internal/application/endpointstream/server"
	if local == endpointServer {
		switch source {
		case "internal/application/administration/byte_stream_linux.go",
			"internal/application/filetransfer/reader_connection_aai3_linux_test.go",
			"internal/application/endpointstream/server/lifecycle_linux_test.go",
			"internal/application/endpointstream/server/binary_conformance_linux_test.go",
			"internal/application/endpointstream/server/transport_linux_test.go",
			"internal/domain/endpoint/document_command_installed_linux_test.go",
			"internal/domain/endpoint/participant_linux.go":
			return true
		default:
			return false
		}
	}
	if local == "internal/application/endpointstream" {
		switch source {
		case "internal/application/endpointstream/server/listener_linux.go",
			"internal/application/endpointstream/server/admission_linux.go",
			"internal/application/endpointstream/server/stream_linux.go",
			"internal/application/endpointstream/server/cleanup_linux_test.go",
			"internal/application/endpointstream/server/admission_linux_test.go",
			"internal/application/endpointstream/server/lifecycle_linux_test.go",
			"internal/application/endpointstream/server/binary_conformance_linux_test.go",
			"internal/application/endpointstream/server/transport_linux_test.go":
			return true
		}
		if path.Dir(source) == endpointServer {
			return false
		}
	}
	const socketFile = "internal/application/internal/socketfile"
	if local == socketFile {
		switch source {
		case "internal/application/administration/server.go",
			"internal/application/administration/server_retirement_test.go",
			"internal/application/endpointstream/server/listener_linux.go":
			return true
		default:
			return false
		}
	}
	if path.Dir(source) == socketFile {
		return allowedStandardImport(dependency)
	}
	const logStore = "internal/diagnostics/logstore"
	if local == logStore {
		return source == "internal/diagnostics/runner/monitor.go" || source == "internal/diagnostics/runner/monitor_test.go"
	}
	if path.Dir(source) == logStore {
		return allowedStandardImport(dependency)
	}
	if local == managerObservationPackage {
		return managerObservationConsumer(source)
	}
	if path.Dir(source) == managerObservationPackage {
		switch dependency {
		case "bytes", "encoding/json", "errors", "io", "reflect", "strings", "testing", "unicode/utf8":
			return true
		default:
			return false
		}
	}
	if source == "internal/domain/connection/instance_certificate.go" {
		return allowedStandardImport(dependency)
	}
	if local == "internal/domain/connection/internal/instancetls" {
		return false
	}
	if local == "internal/domain/connection/recordio" {
		switch source {
		case "internal/domain/connection/reader_authentication.go", "internal/domain/connection/reader_authentication_test.go",
			"internal/domain/connection/publisher_authentication.go", "internal/domain/connection/stream_records.go",
			"internal/domain/connection/reader_replacement.go", "internal/domain/connection/publisher_replacement.go",
			"internal/domain/connection/stream_retirement_test.go", "internal/domain/connection/stream_read_ahead_test.go":
			return true
		default:
			return false
		}
	}
	if path.Dir(source) == "internal/domain/connection/recordio" {
		return allowedStandardImport(dependency) || local == "internal/domain/connection/wire"
	}
	const recipient = "internal/domain/connection/recipient"
	if local == recipient {
		switch source {
		case "internal/domain/connection/recipient_binding.go", "internal/domain/connection/authenticated_attachment_test.go":
			return true
		default:
			return false
		}
	}
	if path.Dir(source) == recipient {
		return allowedStandardImport(dependency) || local == "internal/domain/connection/wire" || local == "internal/domain/publication"
	}
	if local == "internal/domain/connection/transfer" {
		switch source {
		case "tests/e2e/routeprocess/route_join_linux_test.go":
			return true
		case "internal/domain/connection/endpoint_memory.go", "internal/domain/connection/endpoint_memory_test.go",
			"internal/domain/connection/limited_memory.go", "internal/domain/connection/limited_memory_test.go",
			"internal/domain/connection/limited_stream.go", "internal/domain/connection/limited_stream_test.go",
			"internal/domain/connection/limited_recovery.go", "internal/domain/connection/limited_recovery_test.go",
			"internal/domain/connection/limited_codec.go",
			"internal/domain/connection/limited_actor_test.go", "internal/domain/connection/limited_replacement_wire_test.go",
			"internal/domain/connection/replay_budget.go",
			"internal/domain/connection/stream.go", "internal/domain/connection/stream_retirement.go",
			"internal/domain/connection/stream_io.go", "internal/domain/connection/stream_records.go",
			"internal/domain/connection/stream_read_ahead.go", "internal/domain/connection/stream_read_ahead_test.go",
			"internal/domain/connection/attachment_records_test.go", "internal/domain/connection/stream_retirement_test.go",
			"internal/domain/connection/attachment_lifecycle_test.go", "internal/domain/connection/attachment_confirmation_test.go",
			"internal/domain/connection/attachment_retirement_test.go",
			"internal/domain/connection/reader_replacement.go", "internal/domain/connection/publisher_replacement.go",
			"internal/domain/connection/stream_replacement.go", "internal/domain/connection/publisher_replacement_test.go",
			"internal/domain/connection/stream_edition_limits.go",
			"internal/domain/connection/limited_steps.go", "internal/domain/connection/stream_limits.go":
			return true
		default:
			return false
		}
	}
	if local == "internal/domain/admission/console" {
		switch source {
		case "cmd/ardents-next/admission_console.go",
			"internal/domain/endpoint/session/local_conversation.go",
			"internal/domain/endpoint/funding/receiver_conversation.go":
			return true
		default:
			return false
		}
	}
	if path.Dir(source) == "internal/domain/admission/console" && localImport {
		return false
	}
	if retiredPackageImport(source, local, localImport) {
		return false
	}
	if local == "internal/domain/endpoint" && (source == "internal/domain/endpoint/installed_service_linux_test.go" || source == "internal/domain/endpoint/endpoint_journey_native_linux_test.go") {
		return false
	}
	if result := installedQualificationImport(source, dependency, local, localImport); result != importUnspecified {
		return result == importAllowed
	}
	if result := offlineAuthorityImport(source, dependency, local, localImport); result != importUnspecified {
		return result == importAllowed
	}
	if result := networkFixtureImport(source, dependency, local, localImport); result != importUnspecified {
		return result == importAllowed
	}
	if result := nodeAndSourceCommandImport(source, dependency, local, localImport); result != importUnspecified {
		return result == importAllowed
	}
	if result := processScenarioImport(source, dependency, local, localImport); result != importUnspecified {
		return result == importAllowed
	}
	// The Endpoint command retains the installed and offline effect dispatch.
	if strings.HasPrefix(source, "cmd/ardents-next/") && localImport && local == "internal/domain/endpoint" {
		return false
	}
	if local == "internal/domain/endpoint/command" {
		return source == "cmd/ardents-next/command.go"
	}
	switch source {
	case "tests/diagnostics/heapdump/heapdump_role_map_capture_test.go":
		if dependency == modulePath+"/internal/domain/admission" {
			return true
		}
		fallthrough
	case "tests/diagnostics/heapdump/heapdump_parser_test.go", "tests/diagnostics/heapdump/heapdump_capture_test.go":
		return allowedStandardImport(dependency)
	}

	if source == "tests/e2e/endpoint/recovery_custody_terminal_linux.go" && (dependency == "github.com/aymanbagabas/go-pty" || dependency == "golang.org/x/sys/unix") {
		return true
	}
	if source == "scripts/sign-qualification-release.go" {
		switch dependency {
		case modulePath + "/internal/domain/enrollment", modulePath + "/internal/domain/release",
			"github.com/sigstore/sigstore/pkg/signature", "github.com/theupdateframework/go-tuf/v2/metadata", "golang.org/x/sys/unix":
			return true
		}
		return allowedStandardImport(dependency)
	}
	if source == "cmd/ardents-worker-lifetime/command.go" && localImport {
		return local == "internal/host/worker"
	}
	if source == "cmd/ardents-next/enrollment.go" && localImport {
		return local == "internal/domain/enrollment"
	}

	inZone := isMigratedDomain(source) || strings.HasPrefix(source, "cmd/ardents-next/")
	zoneDependency := localImport && isMigratedDomain(local)

	if source == "tests/e2e/endpoint/replacement_scopes_linux.go" && (local == "internal/host/cgroup" || local == "internal/host/systemd") {
		return true
	}
	if source == "tests/e2e/endpoint/launch_replacement_linux.go" && dependency == modulePath+"/internal/host/systemd" {
		return true
	}

	// Network's physical/application adapters consume domain policy through
	// exact files. Directory nesting does not grant policy or Admission access.
	if strings.HasPrefix(source, "internal/domain/network/") {
		sourceAdapter := source
		if sourceAdapter == "internal/domain/network/closedprofile/profile.go" && dependency == modulePath+"/internal/domain/admission/issuerprofile" {
			return true
		}
		if sourceAdapter == "internal/domain/network/duty/participation_policy.go" && dependency == modulePath+"/internal/domain/network" {
			return true
		}
		if dependency == modulePath+"/internal/domain/network" {
			switch sourceAdapter {
			case "internal/domain/network/state/closed_profile_role_join_test.go", "internal/domain/network/state/closed_runtime_view_test.go":
				return inZone
			case "internal/domain/network/state/source_acquisition.go":
				return true
			case "internal/domain/network/epoch/candidate_evaluation.go", "internal/domain/network/epoch/assignment.go":
				return true
			case "internal/domain/network/state/command/operation.go", "internal/domain/network/state/epoch_history.go", "internal/domain/network/state/membership.go", "internal/domain/network/state/closed_member.go", "internal/domain/network/state/closed_runtime_view.go", "internal/domain/network/state/runtime_observation.go", "internal/domain/network/state/runtime_witness.go", "internal/domain/network/state/clock_observation.go", "internal/domain/network/state/closed_profile_view.go", "internal/domain/network/state/closed_duty_binding.go", "internal/domain/network/state/closed_profile_accept.go":
				return true
			}
		}
	}
	if source == "internal/domain/custody/canonical_envelope.go" && dependency == "golang.org/x/crypto/argon2" {
		return true
	}
	if (source == "internal/domain/custody/vault_access_windows.go" || source == "internal/domain/custody/vault_lock_windows.go" || source == "internal/domain/custody/vault_lock_windows_test.go" || source == "internal/domain/custody/durability_windows.go" || source == "internal/domain/custody/delivery/private_permission_windows.go" || source == "internal/domain/custody/delivery/private_permission_windows_test.go" || source == "internal/domain/custody/command/private_permission_windows_test.go") && dependency == "golang.org/x/sys/windows" {
		return true
	}
	// Exact owner edges for the command responsibility transfer.
	if localImport {
		switch source {
		case "tests/e2e/endpointinstalled/release_signing_native_linux_test.go":
			return local == "internal/domain/release"
		case "tests/e2e/endpointcli/endpoint_construction_linux_test.go":
			return local == "internal/domain/network/state" || local == "tests/e2e/source" || local == "tests/epochfixture/network"
		case "tests/e2e/endpointcli/endpoint_history_linux_test.go":
			return local == "internal/domain/network/source" || local == "tests/e2e/node/processfixture" || local == "tests/epochfixture/network"
		case "cmd/ardents-next/document_command.go":
			if local == "internal/application/administration" {
				return true
			}
		case "cmd/ardents-next/command.go":
			if local == "internal/command/launch" {
				return true
			}
		case "cmd/ardents-next/infrastructure_operator.go":
			if local == "internal/domain/release/infrastructure" {
				return true
			}
		case "internal/domain/admission/issuer/current_authority.go", "internal/domain/admission/receiving/current_authority.go":
			if local == "internal/domain/network" {
				return true
			}
		case "internal/domain/release/infrastructure/command_linux.go":
			if local == "internal/host/artifacts" {
				return true
			}
		case "internal/command/launch/native_linux.go":
			if local == "internal/domain/endpoint/launch" || local == "internal/host/artifacts" || local == "internal/domain/release" || local == "internal/domain/release/infrastructure/launch" {
				return true
			}
		case "internal/domain/endpoint/launch/platform_pin_linux_test.go":
			if local == "internal/host/artifacts" {
				return true
			}
		case "internal/domain/node/runtime/start.go":
			if local == "internal/domain/network/state" || local == "internal/domain/admission/issuer" {
				return true
			}
		case "internal/domain/node/receive/authority_linux.go":
			if local == "internal/domain/admission/issuer" {
				return true
			}
		case "internal/domain/node/receive/command_linux.go":
			if local == "internal/domain/admission/issuer" || local == "internal/domain/admission/quota" || local == "internal/domain/network/state" || local == "internal/host/artifacts" || local == "internal/domain/route/channel" || local == "internal/domain/route/introduction" {
				return true
			}
		case "internal/domain/network/state/command/declaration.go":
			return local == "internal/host/artifacts" || local == "internal/domain/network/state"
		case "internal/domain/network/state/command/operation.go", "internal/domain/network/state/command/cancellation_test.go":
			if local == "internal/domain/network/state" {
				return true
			}
		case "internal/domain/network/state/command/command.go":
			return local == "internal/host/artifacts" || local == "internal/domain/network"
		case "internal/domain/endpoint/session/prefix_cancellation_unix_test.go":
			if local == "internal/domain/network" {
				return true
			}
		case "internal/domain/endpoint/session/local_holder.go":
			if local == "internal/domain/network" || local == "internal/domain/network/state" {
				return true
			}
		case "internal/domain/endpoint/session/local_configuration.go", "internal/domain/endpoint/session/local_conversation.go", "internal/domain/endpoint/session/execution_holder.go", "internal/domain/endpoint/session/execution_refusal_other_test.go":
			if local == "internal/domain/network/state" {
				return true
			}
		case "internal/domain/endpoint/funding/current_issuer.go":
			if local == "internal/domain/admission/issuer" || local == "internal/domain/admission/quota" {
				return true
			}
		case "internal/domain/endpoint/funding/local_receiver.go", "internal/domain/endpoint/funding/receiver_conversation.go":
			if local == "internal/domain/admission/receiving" {
				return true
			}
		case "internal/domain/endpoint/funding/admission_authority.go":
			if local == "internal/domain/admission/issuer" || local == "internal/domain/admission/receiving" || local == "internal/host/artifacts" {
				return true
			}
		case "internal/domain/admission/issuer/profile_declaration.go":
			if local == "internal/encoding/hex32" {
				return true
			}
		}
	}
	if source == "internal/domain/endpoint/command/preparation_command_linux.go" && dependency == modulePath+"/internal/domain/network/source" {
		return false
	}
	if !inZone {
		if source == "tests/e2e/service/publication_consumption_linux_test.go" && (dependency == modulePath+"/internal/domain/publication/durable" || dependency == modulePath+"/internal/domain/publication/instance") {
			return true
		}
		if (source == "tests/e2e/service/service_custody_process_linux_test.go" || source == "tests/e2e/service/headless_instance_acquisition_process_test.go") && dependency == modulePath+"/internal/domain/publication" {
			return true
		}
		if dependency == modulePath+"/internal/domain/custody" {
			switch source {
			case "internal/domain/endpoint/permission_test.go", "internal/domain/endpoint/issuance_test.go", "internal/domain/endpoint/permission_files_linux_test.go", "internal/domain/endpoint/network_fixture_window_test.go":
				return true
			}
		}
		if (source == "tests/e2e/service/admission_custody_process_test.go" || source == "internal/domain/endpoint/permission_request_fixture_test.go" || source == "internal/domain/admission/stock/permission_request_fixture_test.go" || source == "internal/domain/admission/stock/permission_view_test.go") && dependency == modulePath+"/internal/domain/admission" {
			return true
		}
		return !zoneDependency
	}

	if dependency == modulePath+"/internal/domain/release/infrastructure/launch/stoppedunit" {
		return source == "internal/domain/release/infrastructure/launch/source_repair_linux.go" ||
			source == "internal/domain/release/infrastructure/launch/node_repair_linux.go"
	}

	if dependency == modulePath+"/internal/domain/network/state/command" {
		return source == "cmd/ardents-next/network.go"
	}

	owner := path.Dir(source)
	if zoneDependency {
		return domainPackageBoundaryPermits(source, dependency, owner)
	}
	if (source == "internal/domain/endpoint/reader/operation_unix.go" || source == "internal/domain/endpoint/reader/byte_stream_unix.go") && dependency == modulePath+"/internal/application/filetransfer" {
		return true
	}

	if (source == "internal/domain/endpoint/reader/open_admission_unix_test.go" || source == "internal/domain/endpoint/reader/reader_unix.go" || source == "internal/domain/endpoint/reader/operation_unix.go" || source == "internal/domain/endpoint/reader/byte_stream_unix.go" || source == "internal/domain/endpoint/participant_linux.go") && dependency == modulePath+"/internal/application/endpointstream" {
		return true
	}
	if source == "cmd/ardents-next/diagnostic_timeline.go" && local == "internal/diagnostics/timeline" {
		return true
	}
	if (source == "internal/domain/endpoint/participant_linux.go" || source == "cmd/ardents-next/endpoint_administration_client.go" || source == "internal/domain/endpoint/installed_service_linux_test.go" || source == "internal/domain/endpoint/endpoint_replacement_worker_native_linux_test.go") && dependency == modulePath+"/internal/application/administration" {
		return true
	}
	if strings.HasPrefix(dependency, modulePath+"/internal/application/") {
		switch source {
		case "tests/e2e/endpoint/document_publisher_linux_test.go", "tests/e2e/endpoint/document_published_link_linux_test.go":
			return dependency == modulePath+"/internal/application/administration"
		case "tests/e2e/endpoint/document_reader_peer_linux_test.go", "tests/e2e/endpoint/document_reader_socket_linux_test.go", "tests/e2e/endpoint/stream_exchange_linux_test.go":
			return dependency == modulePath+"/internal/application/endpointstream"
		case "tests/e2e/endpoint/document_reader_process_linux_test.go", "tests/e2e/endpoint/document_reader_linux_test.go":
			return dependency == modulePath+"/internal/application/endpointstream" || dependency == modulePath+"/internal/application/filetransfer"
		case "cmd/ardents-next/stream_command.go":
			return dependency == modulePath+"/internal/application/endpointstream/client"
		case "cmd/ardents-next/document_command.go":
			return dependency == modulePath+"/internal/host/console"
		}
	}
	if source == "internal/domain/endpoint/endpoint_journey_native_linux_test.go" || source == "internal/domain/endpoint/document_command_installed_linux_test.go" || source == "internal/domain/endpoint/s_endpoint_installed_linux_test.go" {
		switch dependency {
		case modulePath + "/internal/application/administration", modulePath + "/internal/application/endpointstream", modulePath + "/internal/application/filetransfer":
			return true
		}
	}
	// The cold/warm latency participant (#650) runs as the installed Endpoint
	// MainPID and measures the ordinary Reader composition directly: it opens the
	// public Connection request and reads the validated text response exactly as
	// the installed reader adapter does. It owns no Application server.
	if source == "internal/domain/endpoint/latency_native_linux_test.go" {
		switch dependency {
		case modulePath + "/internal/application/endpointstream", modulePath + "/internal/application/filetransfer":
			return true
		}
	}
	if source == "internal/domain/execution/runtime/document_init_linux.go" && dependency == modulePath+"/internal/application/filetransfer" {
		return true
	}
	if (source == "internal/domain/execution/runtime/document_publisher_linux.go" || source == "internal/domain/execution/runtime/document_publisher_linux_test.go") && dependency == modulePath+"/internal/application/filetransfer" {
		return true
	}
	if (source == "internal/domain/execution/runtime/byte_stream.go" || source == "internal/domain/execution/runtime/byte_stream_linux.go") && dependency == modulePath+"/internal/application/filetransfer" {
		return true
	}
	if (source == "internal/domain/execution/runtime/stream_contract.go" || source == "internal/domain/execution/runtime/stream_contract_test.go") && dependency == modulePath+"/internal/application/endpointstream" {
		return true
	}
	if source == "internal/domain/execution/runtime/document_reader_linux.go" && dependency == modulePath+"/internal/application/filetransfer" {
		return true
	}
	if (source == "internal/domain/execution/runtime/document_reader_linux.go" || source == "internal/domain/execution/runtime/document_reader_handoff.go") && dependency == modulePath+"/internal/application/endpointstream" {
		return true
	}
	if (source == "internal/domain/execution/runtime/document_publisher_linux.go" || source == "internal/domain/execution/runtime/document_publisher_handoff.go" || source == "internal/domain/execution/runtime/hostile_snapshot_installed_linux_test.go") && dependency == modulePath+"/internal/application/endpointstream" {
		return true
	}
	if (source == "internal/domain/connection/endpoint_memory.go" || source == "internal/domain/connection/endpoint_memory_test.go" ||
		source == "internal/domain/connection/stream.go" || source == "internal/domain/connection/stream_retirement.go" || source == "internal/domain/connection/stream_handoff_test.go" || source == "internal/domain/connection/stream_retirement_test.go" || source == "internal/domain/connection/stream_read_ahead_test.go" ||
		source == "internal/domain/connection/stream_limits.go" || source == "internal/domain/connection/stream_edition_limits.go") && dependency == modulePath+"/internal/application/endpointstream" {
		return true
	}
	if (source == "internal/domain/endpoint/connection_response_loss_linux_test.go" || source == "internal/domain/endpoint/connection_authority_linux_test.go") && dependency == modulePath+"/internal/application/endpointstream" {
		return true
	}

	if (owner == "internal/domain/admission/issuance" || owner == "internal/domain/admission/token") && dependency == "github.com/cloudflare/circl/blindsign/blindrsa" {
		return true
	}
	// The Route QUIC adapter is the one maintained importer of the dependency
	// source of ADR-0136. TestQuicGoImportsAreRegistered holds the same edge.
	if owner == "internal/domain/route/transport/quic" && (dependency == quicGoModule || strings.HasPrefix(dependency, quicGoModule+"/qlog")) {
		return true
	}
	if (source == "internal/host/systemd/manager_reference_linux.go" || source == "internal/host/systemd/node_manager_linux.go" || source == "internal/host/systemd/endpoint_reference_linux.go" || source == "internal/host/systemd/startup_observation_linux.go" || source == "internal/host/systemd/manager_properties_linux.go" || source == "internal/host/systemd/source_reference_native_linux_test.go") && dependency == "github.com/godbus/dbus/v5" {
		return true
	}
	if (owner == "internal/domain/admission/spending" || owner == "internal/domain/network/duty" || owner == "internal/domain/network/state/durable") && dependency == "golang.org/x/sys/windows" {
		return true
	}
	if (source == "internal/host/durablefile/owner_root_windows.go" || source == "internal/host/durablefile/owner_root_windows_test.go" || source == "internal/host/durablefile/root_creation_windows.go" || source == "internal/host/durablefile/owner_file_windows.go" || source == "internal/domain/route/selection/root_permissions_windows_test.go") && dependency == "golang.org/x/sys/windows" {
		return true
	}
	// The Unix-family inspection port admits the reviewed x/sys/unix
	// directory-relative open and atomic rename only at its mechanism boundary
	// (#850; rename #853).
	if (source == "internal/host/durablefile/relative_open_unix.go" || source == "internal/host/durablefile/relative_rename_unix.go") && dependency == "golang.org/x/sys/unix" {
		return true
	}
	// The macOS hosting measure port admits the reviewed x/sys/unix IFMIB
	// interface-data sysctl read and kern.boottime boot identity only at its
	// mechanism boundary (#872). The routing-socket if_data64 byte counters wrap
	// at 2^32 and are deliberately not used; the IFMIB totals preserve per-boot
	// per-interface continuity.
	if source == "internal/domain/hosting/counters/read_darwin.go" && dependency == "golang.org/x/sys/unix" {
		return true
	}
	// The macOS peer-credential refusal evidence test admits the reviewed
	// x/sys/unix connect-time LOCAL_PEERCRED observation only at that boundary
	// (#852); the production macOS port refuses and imports no native mechanism.
	if source == "internal/host/worker/peercred_darwin_test.go" && dependency == "golang.org/x/sys/unix" {
		return true
	}
	if source == "internal/domain/reachability/store/lease_windows.go" && dependency == "golang.org/x/sys/windows" {
		return true
	}
	if source == "internal/domain/publication/durable/lease_windows.go" && dependency == "golang.org/x/sys/windows" {
		return true
	}
	if (source == "internal/domain/release/history_native_windows.go" || source == "internal/domain/release/history_security_windows_test.go") && dependency == "golang.org/x/sys/windows" {
		return true
	}
	if owner == "internal/domain/release" && dependency == "github.com/theupdateframework/go-tuf/v2/metadata" {
		switch source {
		case "internal/domain/release/metadata_authentication.go", "internal/domain/release/target_identity.go", "internal/domain/release/safety_policy.go", "internal/domain/release/floor_encoding.go":
			return true
		}
	}
	if source == "internal/domain/release/metadata_authentication.go" && dependency == "github.com/theupdateframework/go-tuf/v2/metadata/trustedmetadata" {
		return true
	}
	if strings.HasSuffix(source, "_test.go") {
		if source == "internal/domain/release/generation_authorization_test.go" && dependency == "github.com/theupdateframework/go-tuf/v2/metadata" {
			return true
		}
		if source == "internal/domain/release/rotation_test.go" && (dependency == "github.com/sigstore/sigstore/pkg/signature" || dependency == "github.com/theupdateframework/go-tuf/v2/metadata") {
			return true
		}
		if source == "internal/domain/release/infrastructure/forwarding_artifact_linux_test.go" && dependency == "github.com/theupdateframework/go-tuf/v2/metadata" {
			return true
		}
		if (owner == "internal/domain/network/epoch" || owner == "internal/domain/network/state" || source == "internal/domain/network/source/preparation/state_files_linux_test.go" || source == "internal/domain/network/state/command/cancellation_test.go" || owner == "cmd/ardents-next" || source == "internal/domain/endpoint/history_preparation_linux_test.go" || source == "internal/domain/endpoint/plan_construction_linux_test.go") && dependency == modulePath+"/tests/epochfixture/network" {
			return true
		}
		if owner == "internal/domain/network/epoch" && dependency == modulePath+"/tests/epochfixture/assignment" {
			return true
		}
	}

	if source == "internal/domain/endpoint/reader/result.go" && (dependency == modulePath+"/internal/application/endpointstream" || dependency == modulePath+"/internal/application/filetransfer") {
		return true
	}
	if (source == "internal/domain/endpoint/publisher/publisher_unix.go" || source == "internal/domain/endpoint/publisher/opening_unix.go" || source == "internal/domain/endpoint/publisher/byte_stream_unix.go") && dependency == modulePath+"/internal/application/filetransfer" {
		return true
	}
	if source == "internal/domain/endpoint/publisher/byte_stream_unix.go" && dependency == modulePath+"/internal/application/endpointstream" {
		return true
	}
	if source == "internal/domain/endpoint/publisher/contract.go" && dependency == modulePath+"/internal/application/filetransfer" {
		return true
	}
	if dependency == modulePath+"/internal/diagnostics/runtimeevent" {
		switch source {
		case "cmd/ardents-next/command.go", "cmd/ardents-next/hosting.go",
			"internal/diagnostics/telemetry/observation.go", "internal/diagnostics/telemetry/observation_test.go",
			"internal/diagnostics/telemetry/delivery.go", "internal/diagnostics/telemetry/delivery_test.go", "internal/diagnostics/telemetry/vocabulary_test.go",
			"internal/domain/admission/operator/admission.go", "internal/domain/admission/operator/issuance.go",
			"internal/domain/custody/command/command.go", "internal/domain/endpoint/command/installed_command_linux.go",
			"internal/domain/endpoint/command/installed_command_other.go", "internal/domain/endpoint/command/preparation_command_linux.go",
			"internal/domain/endpoint/command/progress_report_linux_test.go",
			"internal/diagnostics/timeline/project.go", "internal/diagnostics/runner/capture.go",
			"internal/diagnostics/runner/report.go", "internal/diagnostics/runner/view.go",
			"internal/diagnostics/runner/monitor.go", "internal/diagnostics/runner/monitor_panel.go":
			return true
		}
	}
	if dependency == modulePath+"/internal/diagnostics/telemetry" {
		switch source {
		case "cmd/ardents-next/hosting.go", "internal/domain/admission/operator/admission.go", "internal/domain/admission/operator/issuance.go",
			"internal/domain/admission/operator/input_report.go":
			return true
		}
	}

	if source == "internal/diagnostics/telemetry/vocabulary_test.go" {
		switch dependency {
		case "go.opentelemetry.io/proto/otlp/collector/trace/v1", "go.opentelemetry.io/proto/otlp/collector/metrics/v1", "google.golang.org/protobuf/proto":
			return true
		}
	}
	if source == "internal/diagnostics/telemetry/observation.go" {
		if slices.Contains([]string{
			"go.opentelemetry.io/otel/attribute",
			"go.opentelemetry.io/otel/metric",
			"go.opentelemetry.io/otel/trace",
			"go.opentelemetry.io/otel/sdk/metric",
			"go.opentelemetry.io/otel/sdk/metric/exemplar",
			"go.opentelemetry.io/otel/sdk/metric/metricdata",
			"go.opentelemetry.io/otel/sdk/resource",
			"go.opentelemetry.io/otel/sdk/trace",
			"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp",
			"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp",
		}, dependency) {
			return true
		}
	}
	return allowedStandardImport(dependency)
}

// Go reserves first import-path elements without a dot for standard-library
// paths. Unknown paths still fail compilation. cgo, unsafe and noncanonical
// paths require a different policy.
func allowedStandardImport(dependency string) bool {
	first, _, _ := strings.Cut(dependency, "/")
	return dependency != "C" && dependency != "unsafe" && dependency != "" && !strings.Contains(first, ".") && path.Clean(dependency) == dependency && !strings.HasPrefix(dependency, "/")
}
