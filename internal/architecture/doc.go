// Package architecture contains executable checks for the repository's Go
// architecture. The tests fail before structural drift can enter the project.
//
// Repository layout and package shape belong to repository_layout_test.go;
// repository_source_test.go locates and reads the checked source tree.
// command_platform_boundary_test.go keeps native selection out of command
// adapters, and dependency_registration_test.go checks the dependency register.
//
// imports_registry_test.go reads package-map package and file registrations.
// imports_registry_checks_test.go checks registration integrity and independent
// prohibitions. imports_grants_test.go requires a registry grant for every
// maintained project-package edge and registers test-only scopes. imports_scan_test.go scans every selected Go
// source, including tests and all platform/build variants. imports_policy_test.go
// and the focused owner checks apply source permissions and independent refusals;
// imports_domain_boundary_test.go keeps the domain boundary independent of
// registry grants.
// imports_policy_cases_test.go exercises the combined grant and boundary decisions;
// imports_registry_policy_test.go proves that only the registry grants project
// edges and that erroneous grants cannot bypass independent prohibitions.
// retired_imports_test.go separately denies predecessor directories and files.
//
// Route migration retains its independent checks in
// route_migration_isolation_test.go. Platform file selection is checked in
// platform_selection_test.go and route_platform_selection_test.go.
//
// build_workflow_test.go checks the full gate and its wiring;
// build_selection_*_test.go exercises affected-check selection.
// development_commands_test.go verifies checkout and domain discovery.
// execution_profiles_test.go and execution_profile_targets_test.go check profile
// membership and executable selectors. Specialized profile checks stay with
// their named responsibilities. Test entrypoint names remain stable for Make,
// CI and independently runnable checks, including the TestSuccessor names.
package architecture
