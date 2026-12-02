package architecture

// Descriptor's current permissions are limited to its retained Release
// admission, the signed offline fixtures, and the read-only native manager.
func descriptorRetainedImportAllowed(source, dependency string) bool {
	switch source {
	case "internal/domain/release/infrastructure/signing/descriptor_release_native_linux_test.go":
		return dependency == modulePath+"/internal/domain/release/infrastructure" || dependency == "github.com/theupdateframework/go-tuf/v2/metadata"
	case "internal/domain/release/infrastructure/signing/descriptor_forward_release_native_linux_test.go":
		return dependency == modulePath+"/internal/domain/release/infrastructure"
	default:
		return false
	}
}
