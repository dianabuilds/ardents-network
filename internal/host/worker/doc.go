// Package worker observes fixed root-installed worker artifacts, systemd
// activations and credentialed attachments, and joins one pinned original
// cgroup. These mechanisms grant no local or Network authority. The Execution
// launch consumer owns serialization, readiness and exact Job handoffs.
//
// The common launch (activate.go) observes the parent service, pins the
// artifact, verifies and dials the socket, rechecks its identity and awaits the
// new invocation. The Linux adapter supplies systemd, credential and cgroup
// observations. The shared non-Linux manager returns the same unavailable
// result before any native effect (manager_refusal.go).
//
// Instance equality includes the private Linux inventory and cleanup scope.
// Cleanup pins the original events descriptor and the authenticated lifetime
// connection before readiness. Only the
// installed tests can open separate scope evidence handles. See the platform
// guarantee matrix in docs/technical/application-confinement.md.
//
// The attachment's AF_UNIX/SCM_RIGHTS transport is Unix-family (Linux and macOS,
// attachment_unix.go). The per-frame peer-credential authentication that binds
// the worker identity is a capability port at that boundary: Linux authenticates
// every frame through SO_PEERCRED/SO_PASSCRED/SCM_CREDENTIALS (peercred_linux.go),
// while macOS exposes only connect-time LOCAL_PEERCRED and therefore refuses with
// an explicit typed unavailable outcome (peercred_darwin.go); non-Unix platforms
// refuse the attachment outright.
//
// Responsibility clusters and their tests:
//   - portable activation orchestration and installed Stream qualification:
//     activate.go, activation.go, artifact_linux.go
//     (stream_activation_installed_linux_test.go; linux native profile
//     "linux && amd64 && stream_worker_installed")
//   - Unix-family attachment transport and per-frame peer credentials:
//     attachment_unix.go, peercred_linux.go, attachment_refusal_other.go
//     (attachment_unix_test.go; unix, attachment_linux_test.go; linux)
//   - macOS connect-time-only credential boundary: peercred_darwin.go
//     (peercred_darwin_test.go; darwin)
//   - cgroup cleanup ownership and removal proof: cleanup_linux.go,
//     cleanup_scope_linux.go and cleanup_manager_linux.go
//     (cleanup_linux_test.go, cleanup_query_linux_test.go,
//     cleanup_stop_linux_test.go; linux)
//   - instance and inventory observation: instance.go, instance_linux.go,
//     inventory_linux.go (instance_linux_test.go; linux)
//   - systemd manager transport and executable observation: manager_linux.go,
//     original_command_linux.go (manager_linux_test.go; linux)
//   - unit binding and slice property facts: properties_linux.go
//     (properties_linux_test.go; linux)
//   - endpoint service facts and platform admission: service_linux.go
//     (service_linux_test.go; linux)
package worker
