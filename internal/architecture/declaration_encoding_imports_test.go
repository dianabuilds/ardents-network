package architecture

func declarationEncodingConsumer(source, dependency string) bool {
	switch source {
	case "internal/domain/node/provisioning/initial_network_keys_linux.go",
		"internal/domain/node/provisioning/sourcegenesis/artifacts_linux.go",
		"internal/domain/release/infrastructure/signing/node_release_plan_linux.go",
		"internal/domain/release/infrastructure/signing/source_release_plan_linux.go":
		return dependency == modulePath+"/internal/encoding/strictjson"
	}

	switch source {
	case "cmd/ardents-next/admission_console.go",
		"cmd/ardents-next/hosting_config.go",
		"cmd/ardents-next/publication.go",
		"internal/domain/admission/issuance/result_declaration.go",
		"internal/domain/admission/issuer/profile_declaration.go",
		"internal/domain/admission/receiving/local_command.go",
		"internal/domain/endpoint/command/preparation_files_linux.go",
		"internal/domain/endpoint/funding/admission_authority.go",
		"internal/domain/endpoint/launch/platform_delivery_linux.go",
		"internal/domain/endpoint/launch/platform_staging_linux.go",
		"internal/domain/endpoint/session/local_command.go",
		"internal/domain/endpoint/source_trust_preparation_linux.go",
		"internal/domain/network/state/command/declaration.go",
		"internal/domain/node/provisioning/networkdraft/declarations.go",
		"internal/domain/node/provisioning/networksigning/declaration_unix.go",
		"internal/domain/node/receive/command_linux.go",
		"internal/domain/release/infrastructure/launch/declaration.go",
		"internal/domain/release/infrastructure/launch/verify_linux.go":
		return true
	default:
		return false
	}
}
